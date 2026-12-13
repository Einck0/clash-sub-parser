package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/application/proxychain"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/application/revision"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/probe/dnsruntime"
	proberisk "clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/resolver"
)

type applicationServices struct {
	settingsRepo      domain.SettingsRepository
	dnsRepo           domain.DNSSettingsRepository
	subRepo           domain.SubscriptionRepository
	nodeRepo          domain.NodeRepository
	nodeSourceRepo    domain.NodeSourceRepository
	fetchRepo         domain.SubscriptionFetchRepository
	auditRepo         domain.AuditRepository
	probeRunRepo      domain.ProbeRunRepository
	probeObsRepo      domain.ProbeObservationRepository
	policyRepo        domain.PolicyRepository
	revisionRepo      domain.RevisionRepository
	pubRepo           domain.PublicationRepository
	riskPolicyRepo    domain.RiskPolicyRevisionRepository
	riskBindingRepo   domain.RiskPolicyGroupBindingRepository
	riskObsRepo       domain.IPRiskObservationRepository
	probeScheduleRepo domain.ProbeScheduleRepository
	nodeFilterRepo    domain.NodeFilterRepository
	pubPayloadRefRepo domain.PublicationPayloadRefRepository
	subLinkRepo       domain.SubscriptionLinkRepository
	factsLoader       domain.ConsistentFactsLoader
	chainRepo         domain.ProxyChainRepository

	fetchClient           *fetch.Client
	subscriptionScheduler *subscription.Scheduler
	subService            *subscription.Service
	invService            *inventory.Service
	probeDNSManager       *dnsruntime.Manager
	probeDNSSnapshot      dnsruntime.SnapshotConfig
	probeScheduler        *queue.Scheduler
	probeRunner           probe.Runner
	probeService          *probe.Service
	periodicCoordinator   *probe.PeriodicCoordinator
	policyService         *policy.Service
	revisionService       *revision.Service
	ipriskService         *iprisk.Service
	pubService            *publication.Service
	chainService          *proxychain.Service
}

type appServiceOptions struct {
	fetchProxy           string
	newProbeRunner       func(db *sql.DB, nodeRepo domain.NodeRepository, obsRepo domain.ProbeObservationRepository, scheduler *queue.Scheduler, runRepo domain.ProbeRunRepository, opts ...probe.DefaultRunnerOption) probe.Runner
	probeRunnerOpts      []probe.DefaultRunnerOption
	probeNodeConcurrency int
	startSubscriptions   bool
	startCoordinator     bool
	fetchClientOverride  *fetch.Client
}

func makeApplicationServices(ctx context.Context, db *sql.DB, opts appServiceOptions) (*applicationServices, error) {
	settingsRepo := sqlite.NewSettingsRepository(db)
	subRepo := sqlite.NewSubscriptionRepository(db)
	nodeRepo := sqlite.NewNodeRepository(db)
	nodeSourceRepo := sqlite.NewNodeSourceRepository(db)
	fetchRepo := sqlite.NewSubscriptionFetchRepository(db)
	auditRepo := sqlite.NewAuditRepository(db)
	probeRunRepo := sqlite.NewProbeRunRepository(db)
	probeObsRepo := sqlite.NewProbeObservationRepository(db)
	policyRepo := sqlite.NewPolicyRepository(db)
	revisionRepo := sqlite.NewRevisionRepository(db)
	pubRepo := sqlite.NewPublicationRepository(db)
	riskPolicyRepo := sqlite.NewRiskPolicyRevisionRepository(db)
	riskBindingRepo := sqlite.NewRiskPolicyGroupBindingRepository(db)
	riskObsRepo := sqlite.NewIPRiskObservationRepository(db)
	probeScheduleRepo := sqlite.NewProbeScheduleRepository(db)
	nodeFilterRepo := sqlite.NewNodeFilterRepository(db)
	pubPayloadRefRepo := sqlite.NewPublicationPayloadRefRepository(db)
	subLinkRepo := sqlite.NewSubscriptionLinkRepository(db)
	factsLoader := sqlite.NewConsistentFactsLoader(db)
	dnsRepo := sqlite.NewDNSSettingsRepository(db)
	chainRepo := sqlite.NewProxyChainRepository(db)

	var fetchClient *fetch.Client
	if opts.fetchClientOverride != nil {
		fetchClient = opts.fetchClientOverride
	} else {
		fetchPolicy := fetch.DefaultPolicy()
		if opts.fetchProxy != "" {
			if err := fetchPolicy.AddAllowedProxy(opts.fetchProxy); err != nil {
				fmt.Fprintln(os.Stderr, "warning: invalid CSP_FETCH_PROXY:", fetch.RedactError(err))
			}
		}
		fetchClient = fetch.NewClientWithPolicy(fetchPolicy)
	}

	subService := subscription.NewService(subRepo, auditRepo)
	invOpts := []inventory.Option{
		inventory.WithProbeObservationRepository(probeObsRepo),
		inventory.WithDefaultFetchProxy(opts.fetchProxy),
		inventory.WithFetchSettingsRepository(settingsRepo),
	}
	invService := inventory.NewService(db, subRepo, fetchRepo, nodeRepo, nodeSourceRepo, fetchClient, invOpts...)
	subService.SetReconciler(invService)

	// These are process-owned deployment controls; never derive exceptions
	// from saved DNS YAML. Invalid deployment input fails startup safely.
	allowedDNS, err := dnsruntime.ParseAllowedDNS(os.Getenv("CSP_PROBE_DNS_ALLOWED_ENDPOINTS"))
	if err != nil {
		return nil, err
	}
	disablePublic := false
	if raw := os.Getenv("CSP_PROBE_DNS_DISABLE_PUBLIC_FALLBACK"); raw != "" {
		var parseErr error
		disablePublic, parseErr = strconv.ParseBool(raw)
		if parseErr != nil {
			return nil, fmt.Errorf("invalid probe DNS public fallback deployment setting")
		}
	}
	dnsSnapshot := dnsruntime.SnapshotConfig{DisablePublicFallback: disablePublic, Egress: dnsruntime.EgressPolicy{AllowedDNS: allowedDNS}}
	nodeCapacity := opts.probeNodeConcurrency
	if nodeCapacity == 0 {
		nodeCapacity = queue.DefaultConcurrency
	}
	dnsManager := dnsruntime.NewManager(dnsruntime.LaunchOptions{NodeCapacity: nodeCapacity})

	probeScheduler, err := queue.NewScheduler(queue.Config{
		Concurrency: nodeCapacity,
		Context:     ctx,
	})
	if err != nil {
		return nil, fmt.Errorf("probe scheduler initialization failed: %w", err)
	}
	servicesReady := false
	defer func() {
		if !servicesReady {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = probeScheduler.Drain(cleanupCtx)
			_ = dnsManager.Close(cleanupCtx)
		}
	}()
	invService.SetNodePoolStateProvider(probeScheduler)

	var runnerOpts []probe.DefaultRunnerOption
	runnerOpts = append(runnerOpts,
		probe.WithIPRiskObservationRepository(riskObsRepo),
		probe.WithIPRiskProviderSettingsRepository(sqlite.NewIPRiskProviderSettingsRepository(db)),
		// Default risk detection uses the public page and no account credentials.
		probe.WithIPRiskRuntime(proberisk.NewPublicRegistry(), nil, sqlite.NewIPRiskRequestBudget(db)),
		probe.WithSettingsRepository(settingsRepo),
		probe.WithDNSRuntime(dnsManager, dnsSnapshot.Loader(dnsRepo)),
	)
	if s, err := settingsRepo.Get(ctx); err == nil && s.ProbeTimeoutSeconds > 0 {
		runnerOpts = append(runnerOpts, probe.WithTaskTimeout(time.Duration(s.ProbeTimeoutSeconds)*time.Second))
	}
	if len(opts.probeRunnerOpts) > 0 {
		runnerOpts = append(runnerOpts, opts.probeRunnerOpts...)
	}

	var probeRunner probe.Runner
	if opts.newProbeRunner != nil {
		probeRunner = opts.newProbeRunner(db, nodeRepo, probeObsRepo, probeScheduler, probeRunRepo, runnerOpts...)
	} else {
		probeRunner = probe.NewDefaultRunner(nodeRepo, probeObsRepo, probeScheduler, probeRunRepo, runnerOpts...)
	}

	probeService := probe.NewService(
		probeRunRepo,
		probe.WithRunner(probeRunner),
		probe.WithNodeRepository(nodeRepo),
		probe.WithObservationRepository(probeObsRepo),
		probe.WithScheduler(probeScheduler),
		probe.WithScheduleRepository(probeScheduleRepo),
		probe.WithAudit(auditRepo),
	)

	periodicCoordinator := probe.NewPeriodicCoordinator(
		probeScheduleRepo,
		nodeRepo,
		probeRunRepo,
		probeRunner,
		probe.WithCoordinatorOwner("csp-instance-"+domain.MustNewUUIDv7()),
		probe.WithCoordinatorObservations(probeObsRepo),
		probe.WithCoordinatorSubscriptions(subRepo),
		probe.WithCoordinatorNodeSources(nodeSourceRepo),
		probe.WithCoordinatorSourceHistory(sqlite.NewNodeSourceHistoryRepository(db)),
	)
	probeService.SetCoordinator(periodicCoordinator)

	policyService := policy.NewService(policyRepo, revisionRepo, nodeRepo, auditRepo, nodeFilterRepo)
	revisionService := revision.NewService(revisionRepo, auditRepo, revision.WithPolicyRepository(policyRepo))
	if _, err := policyService.EnsureActiveRevision(ctx, policy.WithDefaultRulesSeed()); err != nil {
		return nil, fmt.Errorf("failed to ensure initial active configuration revision: %w", err)
	}

	ipriskService := iprisk.NewService(
		riskObsRepo,
		riskPolicyRepo,
		iprisk.WithBindingRepository(riskBindingRepo),
		iprisk.WithGroupRepository(policyRepo),
		iprisk.WithNodeRepository(nodeRepo),
		iprisk.WithAuditRepository(auditRepo),
	)

	pubOpts := []publication.Option{
		publication.WithPolicyRepository(policyRepo),
		publication.WithRevisionRepository(revisionRepo),
		publication.WithNodeRepository(nodeRepo),
		publication.WithNodeFilterRepository(nodeFilterRepo),
		publication.WithNodeSourceRepository(nodeSourceRepo),
		publication.WithProbeObservationRepository(probeObsRepo),
		publication.WithIPRiskService(ipriskService),
		publication.WithRiskPolicyRepository(riskPolicyRepo),
		publication.WithRiskBindingRepository(riskBindingRepo),
		publication.WithRiskObservationRepository(riskObsRepo),
		publication.WithPayloadRefRepository(pubPayloadRefRepo),
		publication.WithSubscriptionLinkRepository(subLinkRepo),
		publication.WithConsistentFactsLoader(factsLoader),
		publication.WithDNSSettingsRepository(dnsRepo),
		publication.WithProxyChainRepository(chainRepo),
		publication.WithChainSubscriptionRepository(subRepo),
	}
	pubService := publication.NewService(
		pubRepo,
		auditRepo,
		pubOpts...,
	)

	chainService := proxychain.NewService(
		chainRepo,
		nodeRepo,
		policyRepo,
		subRepo,
		proxychain.WithAuditRepository(auditRepo),
	)
	chainService.SetInputProvider(func(ctx context.Context) (*resolver.ResolveInput, error) {
		return pubService.AssembleResolveInput(ctx, "")
	})

	if opts.startCoordinator {
		if _, err := probeService.ExpireStaleRuns(ctx); err != nil {
			return nil, fmt.Errorf("recover expired probe runs: %w", err)
		}
		if err := periodicCoordinator.Recover(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "serve: probe periodic recovery warning: %v\n", err)
		}
		periodicCoordinator.Start(ctx)
	}

	subscriptionScheduler := subscription.NewScheduler(subRepo, subService, nil)
	if opts.startSubscriptions {
		subscriptionScheduler.Start(ctx)
	}

	servicesReady = true
	return &applicationServices{
		subscriptionScheduler: subscriptionScheduler,
		settingsRepo:          settingsRepo,
		dnsRepo:               dnsRepo,
		subRepo:               subRepo,
		nodeRepo:              nodeRepo,
		nodeSourceRepo:        nodeSourceRepo,
		fetchRepo:             fetchRepo,
		auditRepo:             auditRepo,
		probeRunRepo:          probeRunRepo,
		probeObsRepo:          probeObsRepo,
		policyRepo:            policyRepo,
		revisionRepo:          revisionRepo,
		pubRepo:               pubRepo,
		riskPolicyRepo:        riskPolicyRepo,
		riskBindingRepo:       riskBindingRepo,
		riskObsRepo:           riskObsRepo,
		probeScheduleRepo:     probeScheduleRepo,
		nodeFilterRepo:        nodeFilterRepo,
		pubPayloadRefRepo:     pubPayloadRefRepo,
		subLinkRepo:           subLinkRepo,
		factsLoader:           factsLoader,
		fetchClient:           fetchClient,
		subService:            subService,
		invService:            invService,
		probeDNSManager:       dnsManager,
		probeDNSSnapshot:      dnsSnapshot,
		probeScheduler:        probeScheduler,
		probeRunner:           probeRunner,
		probeService:          probeService,
		periodicCoordinator:   periodicCoordinator,
		policyService:         policyService,
		revisionService:       revisionService,
		ipriskService:         ipriskService,
		pubService:            pubService,
		chainService:          chainService,
		chainRepo:             chainRepo,
	}, nil
}
