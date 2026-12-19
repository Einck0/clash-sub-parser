package inventory_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/application/revision"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
	"gopkg.in/yaml.v3"
)

func TestParseProbeKinds(t *testing.T) {
	t.Run("default empty kinds", func(t *testing.T) {
		kinds, err := inventory.ParseProbeKinds("")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(kinds) != 6 {
			t.Fatalf("expected 6 default kinds, got %d", len(kinds))
		}
	})

	t.Run("aliases and deduplication", func(t *testing.T) {
		kinds, err := inventory.ParseProbeKinds("alive,baseline,media,streaming,ai,speed,ip_risk,geo")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(kinds) != 6 {
			t.Fatalf("expected 6 deduplicated kinds, got %d", len(kinds))
		}
		expectedMap := map[domain.ProbeKind]bool{
			domain.ProbeKindBaseline:  true,
			domain.ProbeKindStreaming: true,
			domain.ProbeKindAI:        true,
			domain.ProbeKindSpeed:     true,
			domain.ProbeKindIPRisk:    true,
			domain.ProbeKindGeo:       true,
		}
		for _, k := range kinds {
			if !expectedMap[k] {
				t.Errorf("unexpected kind: %s", k)
			}
		}
	})

	t.Run("invalid kind rejected", func(t *testing.T) {
		_, err := inventory.ParseProbeKinds("alive,invalid_dimension")
		if err == nil {
			t.Fatalf("expected error for invalid kind, got nil")
		}
		if !strings.Contains(err.Error(), "unsupported probe kind") {
			t.Errorf("expected descriptive error, got %v", err)
		}
	})
}

func setupTestMaintenanceOrchestrator(t *testing.T, db *sql.DB, dialer probe.NodeDialer, fetcher fetch.Fetcher, extraRunnerOpts ...probe.DefaultRunnerOption) (*inventory.MaintenanceOrchestrator, *inventory.Service, *probe.Service, *publication.Service) {
	t.Helper()
	ctx := context.Background()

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

	subService := subscription.NewService(subRepo, auditRepo)
	invOpts := []inventory.Option{
		inventory.WithProbeObservationRepository(probeObsRepo),
	}
	invService := inventory.NewService(db, subRepo, fetchRepo, nodeRepo, nodeSourceRepo, fetcher, invOpts...)
	subService.SetReconciler(invService)

	sched, err := queue.NewScheduler(queue.Config{
		Concurrency: queue.DefaultConcurrency,
		Context:     ctx,
	})
	if err != nil {
		t.Fatalf("failed to init scheduler: %v", err)
	}
	t.Cleanup(func() {
		_ = sched.Close()
	})
	invService.SetNodePoolStateProvider(sched)

	var runnerOpts []probe.DefaultRunnerOption
	runnerOpts = append(runnerOpts, probe.WithIPRiskObservationRepository(riskObsRepo))
	if dialer != nil {
		runnerOpts = append(runnerOpts, probe.WithNodeDialer(dialer))
	}
	if len(extraRunnerOpts) > 0 {
		runnerOpts = append(runnerOpts, extraRunnerOpts...)
	}
	probeRunner := probe.NewDefaultRunner(nodeRepo, probeObsRepo, sched, probeRunRepo, runnerOpts...)

	probeService := probe.NewService(
		probeRunRepo,
		probe.WithRunner(probeRunner),
		probe.WithNodeRepository(nodeRepo),
		probe.WithObservationRepository(probeObsRepo),
		probe.WithScheduler(sched),
		probe.WithScheduleRepository(probeScheduleRepo),
		probe.WithAudit(auditRepo),
	)

	policyService := policy.NewService(policyRepo, revisionRepo, nodeRepo, auditRepo, nodeFilterRepo)
	_ = revision.NewService(revisionRepo, auditRepo, revision.WithPolicyRepository(policyRepo))
	if _, err := policyService.EnsureActiveRevision(ctx); err != nil {
		t.Fatalf("ensure active revision: %v", err)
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
		// Use the same SQLite facts provider as the real maintenance CLI;
		// repositories alone are not a preview snapshot or a fallback loader.
		publication.WithConsistentFactsLoader(sqlite.NewConsistentFactsLoader(db)),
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
	}
	pubService := publication.NewService(
		pubRepo,
		auditRepo,
		pubOpts...,
	)

	orchestrator := inventory.NewMaintenanceOrchestrator(
		db,
		subRepo,
		nodeRepo,
		probeObsRepo,
		probeRunRepo,
		invService,
		probeRunner,
		probeService,
		pubService,
		auditRepo,
	)

	return orchestrator, invService, probeService, pubService
}

func TestMaintenanceOrchestrator_Refresh_Hermetic(t *testing.T) {
	ctx := context.Background()
	db := setupIsolatedWorkflowDB(t)
	defer db.Close()

	subRepo := sqlite.NewSubscriptionRepository(db)
	enabledIDs, _ := seedSubscriptionsWorkflow(t, subRepo)

	fetcher := newMockWorkflowFetcher()
	// Source 1 (7li): Success with 2 nodes
	sub1, _ := subRepo.GetByID(ctx, enabledIDs[0])
	fetcher.setResponse(sub1.SourceURLSecretRef, &fetch.Response{
		StatusCode:    200,
		Body:          []byte("proxies:\n  - name: Node1\n    type: ss\n    server: 1.1.1.1\n    port: 8388\n    cipher: aes-128-gcm\n    password: p1\n  - name: Node2\n    type: ss\n    server: 1.1.1.2\n    port: 8388\n    cipher: aes-128-gcm\n    password: p2\n"),
		ContentDigest: "digest-sub1",
	})

	// Source 2 (魔戒): Partial with 1 valid node and 1 rejected node
	sub2, _ := subRepo.GetByID(ctx, enabledIDs[1])
	fetcher.setResponse(sub2.SourceURLSecretRef, &fetch.Response{
		StatusCode:    200,
		Body:          []byte("proxies:\n  - name: Node3\n    type: ss\n    server: 1.1.1.3\n    port: 8388\n    cipher: aes-128-gcm\n    password: p3\n  - name: InvalidNode\n    type: ss\n    server: 1.1.1.4\n    port: 9999999\n    cipher: aes-128-gcm\n    password: p\n"),
		ContentDigest: "digest-sub2",
	})

	// Source 3 (Dogegg): Empty (0 nodes) -> should fail without fake success
	sub3, _ := subRepo.GetByID(ctx, enabledIDs[2])
	fetcher.setResponse(sub3.SourceURLSecretRef, &fetch.Response{
		StatusCode:    200,
		Body:          []byte("proxies: []\n"),
		ContentDigest: "digest-sub3",
	})

	// Source 4 (einck-qzz): Network error (500)
	sub4, _ := subRepo.GetByID(ctx, enabledIDs[3])
	fetcher.setError(sub4.SourceURLSecretRef, fmt.Errorf("HTTP 500: Internal Server Error"))

	reportDir := filepath.Join(t.TempDir(), "reports")
	orchestrator, _, _, _ := setupTestMaintenanceOrchestrator(t, db, nil, fetcher)

	cfg := inventory.MaintenanceConfig{
		TargetDBPath: ":memory:",
		Operation:    inventory.OperationRefresh,
		ReportDir:    reportDir,
	}

	report, err := orchestrator.Run(ctx, cfg)
	if err != nil {
		t.Fatalf("orchestrator.Run refresh: %v", err)
	}

	if report.Status != "PARTIAL" {
		t.Errorf("expected PARTIAL status due to 2 failed sources, got %s", report.Status)
	}

	if report.Refresh == nil {
		t.Fatalf("expected RefreshSummary in report")
	}

	if report.Refresh.EnabledSources != 4 {
		t.Errorf("expected 4 enabled sources, got %d", report.Refresh.EnabledSources)
	}
	if report.Refresh.SuccessfulSources != 2 {
		t.Errorf("expected 2 successful sources (1 success, 1 partial), got %d", report.Refresh.SuccessfulSources)
	}
	if report.Refresh.FailedSources != 2 {
		t.Errorf("expected 2 failed sources (empty and 500 err), got %d", report.Refresh.FailedSources)
	}
	if report.Refresh.TotalNodesValid != 3 {
		t.Errorf("expected 3 total valid nodes, got %d", report.Refresh.TotalNodesValid)
	}
	if report.Refresh.TotalNodesRejected != 1 || report.Refresh.TotalNodesFiltered != 0 || report.Refresh.TotalNotices != 0 || report.Refresh.TotalConflicts != 0 {
		t.Errorf("count categories mixed: rejected=%d filtered=%d notices=%d conflicts=%d", report.Refresh.TotalNodesRejected, report.Refresh.TotalNodesFiltered, report.Refresh.TotalNotices, report.Refresh.TotalConflicts)
	}
	statuses := make(map[string]string)
	for _, source := range report.Refresh.Sources {
		statuses[source.SubscriptionID] = source.Status
		if source.SubscriptionID == sub2.ID && (source.NodesRejected != 1 || source.NoticesCount != 0 || source.ConflictsCount != 0) {
			t.Errorf("parser rejection was misreported as notice/conflict: %+v", source)
		}
	}
	for i, want := range []string{"success", "partial", "failed", "failed"} {
		if statuses[enabledIDs[i]] != want {
			t.Errorf("source %d status = %q, want %q", i, statuses[enabledIDs[i]], want)
		}
	}

	// Verify report file existence and permissions
	if fi, err := os.Stat(reportDir); err != nil || fi.Mode().Perm() != 0700 {
		t.Errorf("expected report dir perm 0700, got %v (err: %v)", fi.Mode().Perm(), err)
	}
	if fi, err := os.Stat(report.ReportFilePath); err != nil || fi.Mode().Perm() != 0600 {
		t.Errorf("expected report file perm 0600, got %v (err: %v)", fi.Mode().Perm(), err)
	}

	// Verify report file does not leak secret tokens
	reportBytes, err := os.ReadFile(report.ReportFilePath)
	if err != nil {
		t.Fatalf("read report file: %v", err)
	}
	reportStr := string(reportBytes)
	if strings.Contains(reportStr, "tok1") || strings.Contains(reportStr, "tok2") {
		t.Errorf("report file leaked raw token parameters")
	}
}

func TestMaintenanceRefreshRecordsFailureWithoutApplyingFilteredEmptySet(t *testing.T) {
	for _, tc := range []struct {
		name       string
		extra      string
		wantParsed int
	}{
		{"success", "", 1},
		{"partial", "  - invalid\n", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db := setupIsolatedWorkflowDB(t)
			defer db.Close()
			subs := sqlite.NewSubscriptionRepository(db)
			id := domain.MustNewUUIDv7()
			url := "https://maintenance-filter.invalid/feed"
			sub := createTestSub(t, subs, id, "Filtered", url, true)
			sub.Config.FilterRules = []domain.FilterRule{{Type: "include", Pattern: "not-matched"}}
			if err := subs.Update(ctx, sub); err != nil {
				t.Fatal(err)
			}
			fetcher := newMockWorkflowFetcher()
			fetcher.setResponse(url, &fetch.Response{
				StatusCode:    200,
				Body:          []byte("proxies:\n  - {name: Valid, type: ss, server: 192.0.2.33, port: 8388, cipher: aes-128-gcm, password: test}\n" + tc.extra),
				ContentDigest: "filtered",
			})
			orchestrator, _, _, _ := setupTestMaintenanceOrchestrator(t, db, nil, fetcher)
			report, err := orchestrator.Run(ctx, inventory.MaintenanceConfig{
				TargetDBPath: ":memory:", Operation: inventory.OperationRefresh, ReportDir: t.TempDir(),
			})
			if err != nil {
				t.Fatal(err)
			}
			if report.Refresh == nil || len(report.Refresh.Sources) != 1 {
				t.Fatalf("unexpected refresh summary: %+v", report.Refresh)
			}
			source := report.Refresh.Sources[0]
			var appliedFetch, attemptedFetch, storedOutcome string
			if err := db.QueryRowContext(ctx, `SELECT COALESCE(applied_fetch_id,''), last_attempt_fetch_id, last_attempt_status
				FROM subscription_current_state WHERE subscription_id = ?`, id).Scan(&appliedFetch, &attemptedFetch, &storedOutcome); err != nil {
				t.Fatal(err)
			}
			if appliedFetch != "" || attemptedFetch == "" || storedOutcome != string(domain.FetchOutcomeFailed) {
				t.Fatalf("unexpected applied state: applied=%q attempted=%q outcome=%q", appliedFetch, attemptedFetch, storedOutcome)
			}
			if source.Status != storedOutcome || source.NodesParsed != tc.wantParsed || source.NodesValid != 0 || !strings.Contains(source.SafeError, "filtered_all") {
				t.Fatalf("report disagrees with applied outcome: %+v; stored=%q", source, storedOutcome)
			}
			if source.NodesFiltered != 1 || source.NodesRejected != tc.wantParsed-1 || source.NoticesCount != 0 || source.ConflictsCount != 0 ||
				report.Refresh.TotalNodesFiltered != 1 || report.Refresh.TotalNodesRejected != tc.wantParsed-1 || report.Refresh.TotalNotices != 0 || report.Refresh.TotalConflicts != 0 {
				t.Fatalf("failed candidate counts conflated: %+v", report.Refresh)
			}
			if report.Status != "PARTIAL" || report.Refresh.SuccessfulSources != 0 || report.Refresh.FailedSources != 1 {
				t.Fatalf("unexpected aggregate status: %+v", report)
			}
		})
	}
}

type roundTripperFunc func(req *http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func mockHermeticHTTPClient(statusCode int, body string) *http.Client {
	return &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: statusCode,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		}),
	}
}

func TestMaintenanceOrchestrator_ProbeAndGating_Hermetic(t *testing.T) {
	ctx := context.Background()
	db := setupIsolatedWorkflowDB(t)
	defer db.Close()

	subRepo := sqlite.NewSubscriptionRepository(db)
	now := domain.NowUTC()
	subID := domain.MustNewUUIDv7()
	subURL := "https://example.com/sub.yaml"
	if err := subRepo.Create(ctx, &domain.Subscription{
		ID:                 subID,
		Name:               "TestSub",
		SourceURLSecretRef: subURL,
		Enabled:            true,
		RefreshPolicy: domain.RefreshPolicy{
			IntervalSeconds: 86400,
			TimeoutSeconds:  30,
		},
		Revision:  "rev1",
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create sub: %v", err)
	}

	fetcher := newMockWorkflowFetcher()
	yamlContent := `proxies:
  - name: HealthyNode
    type: ss
    server: 198.51.100.1
    port: 8388
    cipher: aes-128-gcm
    password: p1
  - name: FailingNode
    type: ss
    server: 198.51.100.2
    port: 8388
    cipher: aes-128-gcm
    password: p2
`
	fetcher.setResponse(subURL, &fetch.Response{
		StatusCode:    200,
		Body:          []byte(yamlContent),
		ContentDigest: "digest-nodes",
	})

	// Mock dialer: server 198.51.100.1 succeeds, 198.51.100.2 fails
	mockDialer := func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
		if node.Server == "198.51.100.1" {
			client := mockHermeticHTTPClient(http.StatusNoContent, "")
			return client, func() error { return nil }, nil
		}
		return nil, nil, context.DeadlineExceeded
	}

	orchestrator, invService, _, _ := setupTestMaintenanceOrchestrator(t, db, mockDialer, fetcher,
		probe.WithRunBudget(probe.RunBudget{
			MaxTasks:         1000,
			MaxResponseBytes: 1024 * 1024,
			TaskTimeout:      5 * time.Second,
		}),
	)

	// Reconcile subscription to seed nodes canonically
	if _, err := invService.ReconcileSubscription(ctx, subID); err != nil {
		t.Fatalf("reconcile seed subscription: %v", err)
	}

	reconciledNodes, _, _ := invService.ListNodes(ctx, domain.NodeFilter{ActiveOnly: true})
	for _, n := range reconciledNodes {
		t.Logf("Reconciled node: id=%s name=%s server=%s port=%d", n.LogicalID, n.DisplayName, n.Server, n.Port)
	}

	reportDir := filepath.Join(t.TempDir(), "reports")
	cfg := inventory.MaintenanceConfig{
		TargetDBPath: ":memory:",
		Operation:    inventory.OperationProbe,
		ReportDir:    reportDir,
		Kinds:        []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindStreaming},
		AliveTimeout: 5 * time.Second,
	}

	report, err := orchestrator.Run(ctx, cfg)
	if err != nil {
		t.Fatalf("orchestrator.Run probe: %v", err)
	}

	if report.Probe != nil && report.Probe.Summary != "" {
		t.Logf("Probe summary: %s", report.Probe.Summary)
	}
	var countInDB int
	_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM probe_observations;").Scan(&countInDB)
	t.Logf("Count of probe_observations in DB: %d", countInDB)

	if report.Probe == nil {
		t.Fatalf("expected ProbeSummary in report")
	}

	if report.Probe.TotalNodesTargeted != 2 {
		t.Errorf("expected 2 nodes targeted, got %d", report.Probe.TotalNodesTargeted)
	}
	if report.Probe.AvailableNodes != 1 {
		t.Logf("report.Probe summary: %s", report.Probe.Summary)
		for i, r := range report.Probe.Rows {
			t.Logf("row %d: %+v", i, r)
		}
		t.Errorf("expected 1 available node (HealthyNode), got %d", report.Probe.AvailableNodes)
	}

	// Verify gating row coverage:
	// HealthyNode: baseline available, streaming completed/attempted
	// FailingNode: baseline failed/unavailable, streaming skipped with alive_gating_dependency_failed
	var foundSkippedDependency bool
	for _, row := range report.Probe.Rows {
		if row.Kind == string(domain.ProbeKindStreaming) && row.Status == "dependency_skipped" && row.SkipReason == "alive_gating_dependency_failed" {
			if row.ExecutionState != "skipped" || row.ExecutionReason != "dependency_skipped" || row.ItemID == "" || row.ConnectionRevision == nil || row.Attempt != nil || row.ObservedAt != "" {
				t.Fatalf("dependency row is not captured nonexecution fact: %+v", row)
			}
			foundSkippedDependency = true
		}
	}
	if !foundSkippedDependency {
		t.Errorf("expected failing node streaming task to be skipped due to alive gating dependency failure; rows: %+v", report.Probe.Rows)
	}

	// A maintenance single-kind request owns the same expanded plan as other
	// entry points. Reporting must include the freshly executed prerequisites.
	cfg.Kinds = []domain.ProbeKind{domain.ProbeKindStreaming}
	single, err := orchestrator.Run(ctx, cfg)
	if err != nil || single == nil || single.Probe == nil {
		t.Fatalf("single-kind maintenance failed: %+v error=%v", single, err)
	}
	if single.Probe.TotalTasksScheduled != 4 || len(single.Probe.Rows) != 4 || single.Probe.AvailableNodes != 1 {
		t.Fatalf("single-kind maintenance omitted fresh baseline from accounting: %+v", single.Probe)
	}
	baselines, dependencies := 0, 0
	for _, row := range single.Probe.Rows {
		if row.Kind == string(domain.ProbeKindBaseline) {
			baselines++
		}
		if row.Kind == string(domain.ProbeKindStreaming) && row.ExecutionReason == "dependency_skipped" {
			dependencies++
		}
	}
	if baselines != 2 || dependencies != 1 {
		t.Fatalf("single-kind plan baselines=%d dependencies=%d rows=%+v", baselines, dependencies, single.Probe.Rows)
	}
}

func TestMaintenanceOrchestrator_Validate_Hermetic(t *testing.T) {
	for _, scenario := range []struct {
		name            string
		outcome         domain.FetchOutcome
		snapshotPublish bool
	}{
		{name: "success", outcome: domain.FetchOutcomeSuccess},
		{name: "partial", outcome: domain.FetchOutcomePartial},
		{name: "success-explicit-activation", outcome: domain.FetchOutcomeSuccess, snapshotPublish: true},
		{name: "partial-explicit-activation", outcome: domain.FetchOutcomePartial, snapshotPublish: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			outcome := scenario.outcome
			ctx := context.Background()
			db := setupIsolatedWorkflowDB(t)
			defer db.Close()

			subRepo := sqlite.NewSubscriptionRepository(db)
			now := domain.NowUTC()
			subID := domain.MustNewUUIDv7()
			subURL := "https://example.com/sub.yaml"
			if err := subRepo.Create(ctx, &domain.Subscription{
				ID:                 subID,
				Name:               "TestSub",
				SourceURLSecretRef: subURL,
				Enabled:            true,
				RefreshPolicy: domain.RefreshPolicy{
					IntervalSeconds: 86400,
					TimeoutSeconds:  30,
				},
				Revision:  "rev1",
				CreatedAt: now,
				UpdatedAt: now,
			}); err != nil {
				t.Fatalf("create sub: %v", err)
			}

			fetcher := newMockWorkflowFetcher()
			yamlContent := `proxies:
  - name: NodeA
    type: ss
    server: 198.51.100.1
    port: 8388
    cipher: aes-128-gcm
    password: p1
`
			if outcome == domain.FetchOutcomePartial {
				yamlContent += "  - {name: Rejected, type: ss, server: 198.51.100.2, cipher: aes-128-gcm, password: fixture}\n"
			}
			fetcher.setResponse(subURL, &fetch.Response{
				StatusCode:    200,
				Body:          []byte(yamlContent),
				ContentDigest: "digest-validate-" + string(outcome),
			})

			mockDialer := func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
				return mockHermeticHTTPClient(http.StatusNoContent, ""), func() error { return nil }, nil
			}

			reportDir := filepath.Join(t.TempDir(), "reports")
			orchestrator, _, _, pubService := setupTestMaintenanceOrchestrator(t, db, mockDialer, fetcher,
				probe.WithRunBudget(probe.RunBudget{
					MaxTasks:         1000,
					MaxResponseBytes: 1024 * 1024,
					TaskTimeout:      5 * time.Second,
				}),
			)

			// A successful Mihomo preview requires an actual saved routing rule. Do
			// not rely on the removed empty-policy fallback to manufacture one.
			policies := policy.NewService(sqlite.NewPolicyRepository(db), sqlite.NewRevisionRepository(db), sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db), sqlite.NewNodeFilterRepository(db))
			if _, err := policies.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
				BuiltinTarget: "DIRECT", Expression: "MATCH", ActorKind: domain.ActorKindAdmin,
			}); err != nil {
				t.Fatalf("create validation fixture routing rule: %v", err)
			}

			cfg := inventory.MaintenanceConfig{
				TargetDBPath:    ":memory:",
				Operation:       inventory.OperationValidate,
				SnapshotPublish: scenario.snapshotPublish,
				ReportDir:       reportDir,
				Kinds:           []domain.ProbeKind{domain.ProbeKindBaseline},
				AliveTimeout:    5 * time.Second,
			}

			report, err := orchestrator.Run(ctx, cfg)
			if err != nil {
				t.Fatalf("orchestrator.Run validate: %v", err)
			}

			if report.Status != "PASS" {
				t.Errorf("expected PASS status, got %s", report.Status)
			}

			if report.Refresh == nil || report.Refresh.SuccessfulSources != 1 || report.Refresh.FailedSources != 0 || len(report.Refresh.Sources) != 1 || report.Refresh.Sources[0].Status != string(outcome) {
				t.Fatalf("expected a successful adopted %s source, got %+v", outcome, report.Refresh)
			}
			if report.Probe == nil || report.Probe.AvailableNodes != 1 {
				t.Errorf("expected 1 available probed node, got %+v", report.Probe)
			}
			if report.Preview == nil || !report.Preview.Allowed || report.Preview.SnapshotID == "" || report.Preview.BytesSize == 0 {
				t.Fatalf("expected persisted, allowed preview, got %+v", report.Preview)
			}

			// The fixture is adopted by the real refresh stage, not just a bare node
			// row. Tie the preview manifest to that applied payload and current source.
			var nodeID string
			var connectionRevision int64
			if err := db.QueryRowContext(ctx, `SELECT e.node_logical_id,n.connection_revision
		FROM subscription_current_state cs
		JOIN subscription_payloads p ON p.id=cs.applied_payload_id AND p.fetch_id=cs.applied_fetch_id AND p.subscription_id=cs.subscription_id
		JOIN subscription_entries e ON e.payload_id=p.id AND e.subscription_id=cs.subscription_id AND e.entry_kind='proxy'
		JOIN node_sources ns ON ns.subscription_id=cs.subscription_id AND ns.node_logical_id=e.node_logical_id AND ns.last_seen_fetch_id=cs.applied_fetch_id
		JOIN nodes n ON n.logical_id=e.node_logical_id
		WHERE cs.subscription_id=?`, subID).Scan(&nodeID, &connectionRevision); err != nil {
				t.Fatalf("validation did not adopt its source generation: %v", err)
			}
			frozen, err := sqlite.NewPublicationRepository(db).GetByID(ctx, report.Preview.SnapshotID)
			if err != nil {
				t.Fatalf("load actual preview draft: %v", err)
			}
			if frozen.ContentDigest != report.Preview.ContentDigest || len(frozen.Content) != report.Preview.BytesSize || frozen.Manifest == nil || frozen.Manifest.NodeCount != 1 || len(frozen.Manifest.Included) != 1 {
				t.Fatalf("preview report is not its frozen artifact: %+v", frozen)
			}
			included := frozen.Manifest.Included[0]
			if included.NodeID != nodeID || included.ConnectionRevision != connectionRevision {
				t.Fatalf("preview used a different generation: %+v, adopted node=%s revision=%d", included, nodeID, connectionRevision)
			}
			var rendered struct {
				Proxies []struct{ Server string } `yaml:"proxies"`
				Rules   []string                  `yaml:"rules"`
			}
			if err := yaml.Unmarshal(frozen.Content, &rendered); err != nil {
				t.Fatalf("decode actual preview content: %v", err)
			}
			if len(rendered.Proxies) != 1 || rendered.Proxies[0].Server != "198.51.100.1" || len(rendered.Rules) != 1 || rendered.Rules[0] != "MATCH,DIRECT" {
				t.Fatalf("actual preview did not consume adopted node and saved route: %+v", rendered)
			}
			var publicationCount int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM publications;").Scan(&publicationCount); err != nil || publicationCount != 1 {
				t.Fatalf("validate must use exactly its own preview: count %d, err %v", publicationCount, err)
			}
			if !scenario.snapshotPublish {
				if report.Publish != nil || frozen.State != domain.PublicationStateDraft {
					t.Fatalf("validate without activation permission changed draft state: publish %+v, state %s", report.Publish, frozen.State)
				}
				// Drafts carry a storage placeholder, so token presence cannot prove activation.
				authorizationChecked := false
				_, err := pubService.ResolveAndServeAuthorized(ctx, frozen.ID, func(string) bool {
					authorizationChecked = true
					return true
				})
				if !errors.Is(err, publication.ErrRevoked) || authorizationChecked {
					t.Fatalf("unactivated preview must reject export before checking authorization: err %v, authorization checked %t", err, authorizationChecked)
				}
				return
			}
			if report.Publish == nil || report.Publish.State != string(domain.PublicationStateActive) || report.Publish.PublicationID != frozen.ID || frozen.State != domain.PublicationStateActive {
				t.Fatalf("explicit permission did not activate this run's preview: publish %+v, state %s", report.Publish, frozen.State)
			}
			if frozen.TokenHash == "" || strings.HasPrefix(frozen.TokenHash, "draft:") {
				t.Fatal("explicit activation did not replace the draft placeholder")
			}
			if report.Publish.ContentDigest != report.Preview.ContentDigest || report.Publish.Size != report.Preview.BytesSize || report.Publish.ExportURL != "/publish/v1/"+frozen.ID+"?token=***" {
				t.Fatal("activation report must identify the preview artifact and redact its export credential")
			}
			artifact, err := pubService.ResolveAndServeAuthorized(ctx, frozen.ID, func(string) bool { return true })
			if err != nil {
				t.Fatalf("explicitly activated preview cannot be exported: %v", err)
			}
			if string(artifact.Content) != string(frozen.Content) || artifact.ContentDigest != report.Preview.ContentDigest || artifact.SnapshotDigest != frozen.SnapshotDigest {
				t.Fatal("activation/export changed this run's frozen preview")
			}
		})
	}
}

func TestMaintenanceOrchestrator_DryRun_NoMutation(t *testing.T) {
	ctx := context.Background()
	db := setupIsolatedWorkflowDB(t)
	defer db.Close()

	subRepo := sqlite.NewSubscriptionRepository(db)
	seedSubscriptionsWorkflow(t, subRepo)

	reportDir := filepath.Join(t.TempDir(), "reports")
	orchestrator, _, _, _ := setupTestMaintenanceOrchestrator(t, db, nil, nil)

	cfg := inventory.MaintenanceConfig{
		TargetDBPath: ":memory:",
		Operation:    inventory.OperationValidate,
		DryRun:       true,
		ReportDir:    reportDir,
	}

	report, err := orchestrator.Run(ctx, cfg)
	if err != nil {
		t.Fatalf("orchestrator.Run dry-run: %v", err)
	}

	if !report.DryRun {
		t.Errorf("expected report.DryRun=true")
	}
	if report.Refresh == nil || report.Refresh.Sources == nil {
		t.Fatalf("expected dry-run refresh sources inspected")
	}
	for _, s := range report.Refresh.Sources {
		if s.Status != "dry_run_inspected" {
			t.Errorf("expected status 'dry_run_inspected', got %s", s.Status)
		}
	}

	// Verify no nodes were added
	var nodeCount int
	_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM nodes;").Scan(&nodeCount)
	if nodeCount != 0 {
		t.Errorf("expected 0 nodes in dry-run, got %d", nodeCount)
	}
}
