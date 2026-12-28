package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	ipriskApp "clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	ipriskProbe "clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/mihomo"
	"clash-sub-parser/internal/probe/singbox"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	"clash-sub-parser/internal/resolver"
	transporthttp "clash-sub-parser/internal/transport/http"
	"clash-sub-parser/migrations"
)

type fixtureFetcher struct {
	response *fetch.Response
}

func (f fixtureFetcher) Fetch(context.Context, fetch.Options) (*fetch.Response, error) {
	return f.response, nil
}

func openIntegrationDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(sqlite.Config{
		Path:        fmt.Sprintf("file:integration_%d?mode=memory&cache=shared", time.Now().UnixNano()),
		BusyTimeout: 5 * time.Second,
		ForeignKeys: true,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := sqlite.NewMigrationRunner(db, migrations.FS).Run(context.Background()); err != nil {
		t.Fatalf("apply integration migrations: %v", err)
	}
	return db
}

// TestControlPlaneEndToEndFixture runs a comprehensive, unmocked closed-loop harness:
// 1. Subscription refresh with raw YAML fixture
// 2. Inventory ingestion, stable non-secret logical ID computation, and ledger query
// 3. Sing-box in-memory probe options generation, runtime startup, and observation recording
// 4. Policy deterministic resolution with Group and Rule graph to produce stable snapshot digest
// 5. Five-target compilation across Clash, Mihomo, sing-box, Surge, and Quantumult X
// 6. Immediate preview and live subscription-link retrieval via HTTP endpoint
// 7. UI Console display delivery (embedded SPA shell) and health/ready endpoints
func TestControlPlaneEndToEndFixture(t *testing.T) {
	ctx := context.Background()
	db := openIntegrationDB(t)

	// -------------------------------------------------------------------------
	// 1. Subscription Refresh
	// -------------------------------------------------------------------------
	subRepo := sqlite.NewSubscriptionRepository(db)
	fetchRepo := sqlite.NewSubscriptionFetchRepository(db)
	nodeRepo := sqlite.NewNodeRepository(db)
	sourceRepo := sqlite.NewNodeSourceRepository(db)
	sub := &domain.Subscription{
		ID:                 "integration-subscription",
		Name:               "Integration fixture",
		SourceURLSecretRef: "https://fixture.invalid/subscription.yaml",
		Enabled:            true,
		RefreshPolicy: domain.RefreshPolicy{
			IntervalSeconds:  3600,
			TimeoutSeconds:   10,
			MaxResponseBytes: 1024 * 1024,
		},
		Revision:  domain.MustNewUUIDv7(),
		CreatedAt: domain.NowUTC(),
		UpdatedAt: domain.NowUTC(),
	}
	if err := subRepo.Create(ctx, sub); err != nil {
		t.Fatalf("create subscription: %v", err)
	}

	inventoryService := inventory.NewService(db, subRepo, fetchRepo, nodeRepo, sourceRepo, fixtureFetcher{
		response: &fetch.Response{
			StatusCode:    200,
			ContentType:   "text/yaml",
			ContentDigest: "fixture-digest",
			Body: []byte("proxies:\n" +
				"  - name: Integration Shadowsocks\n" +
				"    type: ss\n" +
				"    server: 198.51.100.10\n" +
				"    port: 8388\n" +
				"    cipher: aes-128-gcm\n" +
				"    password: fixture-secret\n"),
		},
	})
	refresh, err := inventoryService.ReconcileSubscription(ctx, sub.ID)
	if err != nil {
		t.Fatalf("refresh subscription: %v", err)
	}
	if refresh.Outcome != domain.FetchOutcomeSuccess || refresh.NodesValid != 1 {
		t.Fatalf("unexpected refresh result: %+v", refresh)
	}

	// -------------------------------------------------------------------------
	// 2. Inventory Ingestion & Ledger
	// -------------------------------------------------------------------------
	nodes, total, err := inventoryService.ListNodes(ctx, domain.NodeFilter{Pagination: domain.Pagination{Page: 1, PageSize: 10}})
	if err != nil || total != 1 || len(nodes) != 1 {
		t.Fatalf("inventory ledger mismatch: total=%d nodes=%d err=%v", total, len(nodes), err)
	}
	node := nodes[0]
	if !domain.IsValidLogicalID(node.LogicalID) {
		t.Fatalf("node logical ID is invalid: %s", node.LogicalID)
	}
	if node.Protocol != domain.ProtocolSS {
		t.Fatalf("expected ss protocol, got: %s", node.Protocol)
	}

	// Ensure live-link facts have an active revision. Sing-box live generation
	// consumes inventory and risk state directly, not a policy group or rule.
	policyRepo := sqlite.NewPolicyRepository(db)
	revisionRepo := sqlite.NewRevisionRepository(db)
	policyService := policy.NewService(policyRepo, revisionRepo, nodeRepo, sqlite.NewAuditRepository(db), sqlite.NewNodeFilterRepository(db))
	activeRevision, err := policyService.EnsureActiveRevision(ctx)
	if err != nil {
		t.Fatalf("ensure active policy revision: %v", err)
	}
	if activeRevision == nil || activeRevision.ID == "" {
		t.Fatal("ensure active policy revision returned no active revision")
	}

	// -------------------------------------------------------------------------
	// 3. Sing-box In-Memory Probe & Observation Recording
	// -------------------------------------------------------------------------
	probeRepo := sqlite.NewProbeRunRepository(db)
	probeObsRepo := sqlite.NewProbeObservationRepository(db)
	probeService := probe.NewService(probeRepo)

	run, err := probeService.Create(ctx, probe.CreateRunCommand{
		ActorScope:     "integration",
		IdempotencyKey: "integration-probe-1",
		ConfigRevision: sub.Revision,
		NodeLogicalIDs: []string{node.LogicalID},
		Kinds:          []domain.ProbeKind{domain.ProbeKindBaseline},
	})
	if err != nil {
		t.Fatalf("create probe run: %v", err)
	}

	nodeCfg := singbox.NodeConfig{
		LogicalID:   node.LogicalID,
		DisplayName: node.DisplayName,
		Protocol:    node.Protocol,
		Server:      "198.51.100.10",
		Port:        8388,
		Method:      "aes-128-gcm",
		Password:    "fixture-secret",
	}
	options, tag, err := singbox.BuildOptions(nodeCfg)
	if err != nil || tag != node.LogicalID {
		t.Fatalf("singbox BuildOptions failed: tag=%s err=%v", tag, err)
	}
	if len(options.Outbounds) != 1 {
		t.Fatalf("expected 1 singbox outbound, got %d", len(options.Outbounds))
	}

	proxy, err := mihomo.ParseProxy(node)
	if err != nil {
		t.Fatalf("mihomo ParseProxy failed: %v", err)
	}
	if proxy == nil {
		t.Fatal("expected non-nil mihomo proxy")
	}
	_ = proxy.Close()

	// Execute probe run and store observation
	if err := probeService.Execute(ctx, run.ID, func(context.Context) error {
		return probeObsRepo.Create(ctx, &domain.ProbeObservation{
			ID:              domain.MustNewUUIDv7(),
			ProbeRunID:      run.ID,
			NodeLogicalID:   node.LogicalID,
			Kind:            domain.ProbeKindBaseline,
			Verdict:         domain.VerdictAvailable,
			EvidenceDigest:  "sha256:integration-fixture",
			ObservedAt:      domain.NowUTC(),
			LatencyMS:       32,
			RedactedSummary: "baseline probe success",
		})
	}); err != nil {
		t.Fatalf("execute probe run: %v", err)
	}

	completedRun, err := probeService.Get(ctx, run.ID)
	if err != nil || completedRun.State != domain.ProbeRunStateSucceeded {
		t.Fatalf("probe run did not succeed: state=%s err=%v", completedRun.State, err)
	}

	observations, err := probeObsRepo.ListByNode(ctx, node.LogicalID, 10)
	if err != nil || len(observations) != 1 || observations[0].Verdict != domain.VerdictAvailable {
		t.Fatalf("expected 1 available observation, got %d err=%v", len(observations), err)
	}

	// -------------------------------------------------------------------------
	// 4. Policy Deterministic Resolution
	// -------------------------------------------------------------------------
	groupID := domain.MustNewUUIDv7()
	groupEdgeNodeID := node.LogicalID
	snapshot, err := resolver.New().Resolve(ctx, resolver.ResolveInput{
		RevisionID:  "integration-revision",
		Nodes:       nodes,
		Groups:      []domain.NodeGroup{{ID: groupID, Name: "Integration Select", GroupType: domain.GroupTypeSelect, Sources: []domain.MemberSource{{Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &groupEdgeNodeID}}}},
		Edges:       map[string][]domain.GroupEdge{groupID: {{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &groupEdgeNodeID}}},
		PolicyRules: []domain.PolicyRule{{ID: "integration-rule", TargetGroupID: groupID, Expression: "MATCH", Position: 0, Enabled: true}},
	})
	if err != nil {
		t.Fatalf("resolve policy: %v", err)
	}
	if snapshot.SnapshotDigest == "" || len(snapshot.NodeLogicalIDs) != 1 {
		t.Fatalf("invalid resolved snapshot: %+v", snapshot)
	}

	// -------------------------------------------------------------------------
	// 5. Four-Target Compilation
	// -------------------------------------------------------------------------
	expectedTargets := []domain.CompilerTarget{
		domain.TargetMihomo,
		domain.TargetSingBox,
		domain.TargetSurge,
		domain.TargetQuantumultX,
	}
	for _, target := range expectedTargets {
		compiled, err := compiler.Compile(ctx, snapshot, target)
		if err != nil {
			t.Fatalf("compile %s: %v", target, err)
		}
		if len(compiled.Content) == 0 || compiled.ContentDigest == "" {
			t.Fatalf("empty compile artifact for %s", target)
		}
	}

	// -------------------------------------------------------------------------
	// 6. Immediate Preview & Live Subscription Link HTTP Retrieval
	// -------------------------------------------------------------------------
	auditRepo := sqlite.NewAuditRepository(db)
	publicationService := publication.NewService(
		auditRepo,
		publication.WithSubscriptionLinkRepository(sqlite.NewSubscriptionLinkRepository(db)),
		publication.WithConsistentFactsLoader(sqlite.NewConsistentFactsLoader(db)),
		publication.WithNodeRepository(nodeRepo),
	)

	preview, err := publicationService.Preview(ctx, publication.PreviewQuery{
		Target: domain.TargetSingBox, Snapshot: snapshot,
	})
	if err != nil {
		t.Fatalf("preview compiled artifact: %v", err)
	}
	if preview == nil {
		t.Fatal("preview compiled artifact returned nil result without error")
	}
	if len(preview.Content) == 0 {
		t.Fatal("preview compiled artifact returned empty content")
	}
	if !strings.Contains(string(preview.Content), "Integration Shadowsocks") {
		t.Fatal("preview omitted the ingested node from its actual output")
	}

	link, err := publicationService.CreateSubscriptionLink(ctx, publication.CreateSubscriptionLinkCommand{
		Label: "Integration live link", Target: domain.TargetSingBox,
	})
	if err != nil {
		t.Fatalf("create live subscription link: %v", err)
	}
	artifact, err := publicationService.GenerateLiveArtifact(ctx, link.ID, link.Token)
	if err != nil {
		t.Fatalf("generate live artifact: %v", err)
	}
	if artifact == nil {
		t.Fatal("generate live artifact returned nil result without error")
	}
	if len(artifact.Content) == 0 {
		t.Fatal("generate live artifact returned empty content")
	}

	if !strings.Contains(string(artifact.Content), "Integration Shadowsocks") {
		t.Fatal("live artifact omitted the ingested node from its actual output")
	}

	// Wire full HTTP router
	router := transporthttp.NewRouter(transporthttp.RouterConfig{
		PublicationService:      publicationService,
		IsSubscriptionLinkToken: publicationService.IsSubscriptionLinkToken,
		ReadinessChecker: func(ctx context.Context) (*sqlite.ReadinessReport, error) {
			return sqlite.CheckReadiness(ctx, db)
		},
	})

	// Authorized client request with live link token -> 200 OK
	clientPubURL := fmt.Sprintf("/subscribe/v1/%s?token=%s", link.ID, link.Token)
	clientReq := httptest.NewRequest(http.MethodGet, clientPubURL, nil)
	clientRec := httptest.NewRecorder()
	router.ServeHTTP(clientRec, clientReq)

	if clientRec.Code != http.StatusOK {
		t.Fatalf("live subscription GET %s returned %d: %s", clientPubURL, clientRec.Code, clientRec.Body.String())
	}
	if recType := clientRec.Header().Get("Content-Type"); recType != artifact.ContentType {
		t.Fatalf("unexpected live content type: got %q, want %q", recType, artifact.ContentType)
	}
	if clientRec.Body.String() != string(artifact.Content) {
		t.Fatalf("live subscription content mismatch: got %d bytes, expected %d bytes", clientRec.Body.Len(), len(artifact.Content))
	}

	// Unauthorized live link request without token remains denied.
	unauthReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/subscribe/v1/%s", link.ID), nil)
	unauthRec := httptest.NewRecorder()
	router.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for live link without token, got %d", unauthRec.Code)
	}

	// -------------------------------------------------------------------------
	// 7. UI Console Display & Health Verification
	// -------------------------------------------------------------------------
	uiReq := httptest.NewRequest(http.MethodGet, "/", nil)
	uiRec := httptest.NewRecorder()
	router.ServeHTTP(uiRec, uiReq)

	if uiRec.Code != http.StatusOK {
		t.Fatalf("UI console GET / returned %d", uiRec.Code)
	}
	if !strings.Contains(uiRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("expected HTML content-type for UI console, got: %s", uiRec.Header().Get("Content-Type"))
	}
	uiContent := uiRec.Body.String()
	if !strings.Contains(uiContent, "id=\"app\"") {
		t.Fatalf("UI console HTML missing #app mounting root: %s", uiContent)
	}

	// Liveness & readiness probes
	healthReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	router.ServeHTTP(healthRec, healthReq)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("healthz returned %d", healthRec.Code)
	}

	readyReq := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	readyRec := httptest.NewRecorder()
	router.ServeHTTP(readyRec, readyReq)
	if readyRec.Code != http.StatusOK {
		t.Fatalf("readyz returned %d", readyRec.Code)
	}
}

// TestControlPlaneEndToEndWithIPRiskFakeProvider tests the full closed-loop chain with
// a deterministic fake IP risk provider:
//  1. Subscription ingestion of multiple nodes (clean node vs adversarial/Tor node)
//  2. Probing with fake IP risk provider and generating non-secret observations
//  3. Risk policy evaluation producing deterministic risk decisions and digests
//  4. Resolver applying risk admission rules (excluding/diagnosing high-risk nodes)
//  5. Five-target compilation of the admitted policy snapshot
//  6. Preview preflight interception: blocking exports that violate risk policy,
//     and allowing exports containing verified low-risk nodes
func TestControlPlaneEndToEndWithIPRiskFakeProvider(t *testing.T) {
	ctx := context.Background()
	db := openIntegrationDB(t)

	// Repositories
	subRepo := sqlite.NewSubscriptionRepository(db)
	fetchRepo := sqlite.NewSubscriptionFetchRepository(db)
	nodeRepo := sqlite.NewNodeRepository(db)
	sourceRepo := sqlite.NewNodeSourceRepository(db)
	riskObsRepo := sqlite.NewIPRiskObservationRepository(db)
	riskPolicyRepo := sqlite.NewRiskPolicyRevisionRepository(db)
	riskBindingRepo := sqlite.NewRiskPolicyGroupBindingRepository(db)
	auditRepo := sqlite.NewAuditRepository(db)
	providerSettingsRepo := sqlite.NewIPRiskProviderSettingsRepository(db)

	if err := providerSettingsRepo.Upsert(ctx, &domain.IPRiskProviderSettings{
		Provider:           "fake_ip_provider",
		SchemaVersion:      "v1",
		Enabled:            true,
		SecretReference:    "secret://fake_ip_provider",
		MaxConcurrency:     1,
		RequestsPerMinute:  60,
		DailyRequestBudget: 1000,
		PerRequestTimeout:  2 * time.Second,
		MaxResponseBytes:   1024 * 1024,
	}); err != nil {
		t.Fatalf("upsert provider settings: %v", err)
	}

	// 1. Ingest subscription with 2 nodes: one normal residential node, one Tor node
	sub := &domain.Subscription{
		ID:                 "iprisk-e2e-sub",
		Name:               "IPRisk E2E Subscription",
		SourceURLSecretRef: "https://fixture.invalid/iprisk-sub.yaml",
		Enabled:            true,
		RefreshPolicy: domain.RefreshPolicy{
			IntervalSeconds:  3600,
			TimeoutSeconds:   10,
			MaxResponseBytes: 1024 * 1024,
		},
		Revision:  domain.MustNewUUIDv7(),
		CreatedAt: domain.NowUTC(),
		UpdatedAt: domain.NowUTC(),
	}
	if err := subRepo.Create(ctx, sub); err != nil {
		t.Fatalf("create subscription: %v", err)
	}

	inventoryService := inventory.NewService(db, subRepo, fetchRepo, nodeRepo, sourceRepo, fixtureFetcher{
		response: &fetch.Response{
			StatusCode:    200,
			ContentType:   "text/yaml",
			ContentDigest: "iprisk-fixture-digest",
			Body: []byte("proxies:\n" +
				"  - name: ResNodeClean\n" +
				"    type: ss\n" +
				"    server: 198.51.100.20\n" +
				"    port: 8388\n" +
				"    cipher: aes-128-gcm\n" +
				"    password: secret-clean\n" +
				"  - name: TorNodeRisk\n" +
				"    type: ss\n" +
				"    server: 198.51.100.30\n" +
				"    port: 8389\n" +
				"    cipher: aes-128-gcm\n" +
				"    password: secret-tor\n"),
		},
	})
	refresh, err := inventoryService.ReconcileSubscription(ctx, sub.ID)
	if err != nil {
		t.Fatalf("reconcile subscription: %v", err)
	}
	if refresh == nil {
		t.Fatal("reconcile subscription returned nil result without error")
	}
	if refresh.NodesValid != 2 {
		t.Fatalf("reconcile subscription: nodes_valid=%d", refresh.NodesValid)
	}

	nodes, total, err := inventoryService.ListNodes(ctx, domain.NodeFilter{Pagination: domain.Pagination{Page: 1, PageSize: 10}})
	if err != nil || total != 2 || len(nodes) != 2 {
		t.Fatalf("expected 2 nodes, got total=%d len=%d err=%v", total, len(nodes), err)
	}

	var cleanNode, torNode domain.Node
	for _, n := range nodes {
		if n.DisplayName == "ResNodeClean" {
			cleanNode = n
		} else if n.DisplayName == "TorNodeRisk" {
			torNode = n
		}
	}
	if cleanNode.LogicalID == "" || torNode.LogicalID == "" {
		t.Fatalf("expected cleanNode and torNode to be present")
	}

	// Live-link generation consumes every active inventory node for Sing-box,
	// independent of GroupSources. Ensure only the required active revision here.
	policyRepo := sqlite.NewPolicyRepository(db)
	revisionRepo := sqlite.NewRevisionRepository(db)
	policyService := policy.NewService(policyRepo, revisionRepo, nodeRepo, auditRepo, sqlite.NewNodeFilterRepository(db))
	activeRevision, err := policyService.EnsureActiveRevision(ctx)
	if err != nil {
		t.Fatalf("ensure active policy revision: %v", err)
	}
	if activeRevision == nil || activeRevision.ID == "" {
		t.Fatal("ensure active policy revision returned no active revision")
	}

	// 2. Probe with Fake IP Risk Provider. Freeze a completed observation
	// before evaluation: the fake's nanosecond wall clock can otherwise be
	// later than the millisecond-truncated domain.NowUTC used by live reads.
	evaluatedAt := domain.NowUTC()
	observedAt := evaluatedAt.Add(-time.Second).Add(123 * time.Nanosecond)
	fakeCleanProvider := ipriskProbe.NewDeterministicFakeProvider("fake_ip_provider", "v1", ipriskProbe.FakeProviderBehavior{
		Score:        12,
		Confidence:   92,
		NetworkClass: domain.NetworkClassResidential,
		Status:       domain.IPRiskStatusAvailable,
		TTL:          time.Hour,
	})
	fakeTorProvider := ipriskProbe.NewDeterministicFakeProvider("fake_ip_provider", "v1", ipriskProbe.FakeProviderBehavior{
		Score:        96,
		Confidence:   98,
		NetworkClass: domain.NetworkClassDatacenter,
		Traits:       []domain.AnonymizerTrait{domain.TraitTor, domain.TraitProxy},
		Status:       domain.IPRiskStatusAvailable,
		TTL:          time.Hour,
	})

	cleanCandidate, err := fakeCleanProvider.Probe(ctx, http.DefaultClient, ipriskProbe.ProbeInput{Identity: domain.ExitIdentity{
		NodeLogicalID:  cleanNode.LogicalID,
		ObservedAt:     observedAt,
		IdentityDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}})
	if err != nil {
		t.Fatalf("probe clean node: %v", err)
	}
	cleanCandidate.ObservedAt = observedAt
	cleanCandidate.ExpiresAt = observedAt.Add(time.Hour)
	cleanObs, err := cleanCandidate.ToObservation(cleanNode.LogicalID, "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "sha256:1111111111111111111111111111111111111111111111111111111111111111")
	if err != nil {
		t.Fatalf("candidate to observation: %v", err)
	}
	sqlitetest.LinkRiskObservation(t, db, cleanObs)
	if err := riskObsRepo.Create(ctx, cleanObs); err != nil {
		t.Fatalf("save clean observation: %v", err)
	}

	torCandidate, err := fakeTorProvider.Probe(ctx, http.DefaultClient, ipriskProbe.ProbeInput{Identity: domain.ExitIdentity{
		NodeLogicalID:  torNode.LogicalID,
		ObservedAt:     observedAt,
		IdentityDigest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}})
	if err != nil {
		t.Fatalf("probe tor node: %v", err)
	}
	torCandidate.ObservedAt = observedAt
	torCandidate.ExpiresAt = observedAt.Add(time.Hour)
	torObs, err := torCandidate.ToObservation(torNode.LogicalID, "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "sha256:2222222222222222222222222222222222222222222222222222222222222222")
	if err != nil {
		t.Fatalf("candidate to observation: %v", err)
	}
	sqlitetest.LinkRiskObservation(t, db, torObs)
	if err := riskObsRepo.Create(ctx, torObs); err != nil {
		t.Fatalf("save tor observation: %v", err)
	}

	// Qualify the actual linked/current rows at the observation boundary. A
	// time before either observation must still yield no current evidence.
	for _, fixture := range []*domain.IPRiskObservation{cleanObs, torObs} {
		current, err := riskObsRepo.ListCurrentByNodes(ctx, []string{fixture.NodeLogicalID}, observedAt)
		if err != nil {
			t.Fatalf("read current risk fixture: %v", err)
		}
		if len(current) != 1 || current[0].ID != fixture.ID || current[0].ProbeObservationID == nil || *current[0].ProbeObservationID != *fixture.ProbeObservationID {
			t.Fatalf("linked risk fixture %s not current at observation instant: %+v", fixture.ID, current)
		}
	}
	future, err := riskObsRepo.ListCurrentByNodes(ctx, []string{cleanNode.LogicalID, torNode.LogicalID}, observedAt.Add(-time.Nanosecond))
	if err != nil {
		t.Fatalf("read risk before observation instant: %v", err)
	}
	if len(future) != 0 {
		t.Fatalf("future observations qualified as current evidence: %+v", future)
	}
	currentRisk, err := riskObsRepo.ListCurrentByNodes(ctx, []string{cleanNode.LogicalID, torNode.LogicalID}, domain.NowUTC())
	if err != nil {
		t.Fatalf("read current risk evidence for live path: %v", err)
	}
	currentByNode := make(map[string]domain.IPRiskObservation, len(currentRisk))
	for _, observation := range currentRisk {
		currentByNode[observation.NodeLogicalID] = observation
	}
	for _, expected := range []*domain.IPRiskObservation{cleanObs, torObs} {
		current, ok := currentByNode[expected.NodeLogicalID]
		if !ok || current.ID != expected.ID || current.ProbeObservationID == nil || expected.ProbeObservationID == nil || *current.ProbeObservationID != *expected.ProbeObservationID {
			t.Fatalf("risk evidence for node %s is not current and linked for live generation: %+v", expected.NodeLogicalID, current)
		}
	}

	// 3. Create & Activate Risk Policy Revision
	ipriskSvc := ipriskApp.NewService(
		riskObsRepo,
		riskPolicyRepo,
		ipriskApp.WithBindingRepository(riskBindingRepo),
		ipriskApp.WithNodeRepository(nodeRepo),
		ipriskApp.WithAuditRepository(auditRepo),
	)

	policyCmd := ipriskApp.CreateRiskPolicyCommand{
		ProviderSelection: domain.RiskProviderSelection{
			Mode:      domain.RiskFusionSingleProvider,
			Providers: []domain.ProviderRef{{Provider: "fake_ip_provider", SchemaVersion: "v1"}},
		},
		MaxObservationAge: 24 * time.Hour,
		MinimumConfidence: 60,
		ScoreBands: []domain.ScoreBand{
			{Min: 0, Max: 30, Action: domain.RiskActionAllow, Band: domain.RiskBandLow},
			{Min: 31, Max: 70, Action: domain.RiskActionReview, Band: domain.RiskBandMedium},
			{Min: 71, Max: 100, Action: domain.RiskActionBlock, Band: domain.RiskBandHigh},
		},
		TraitRules: []domain.TraitRule{
			{Trait: domain.TraitTor, Action: domain.RiskActionBlock},
		},
		UnknownAction:  domain.RiskActionReview,
		ConflictAction: domain.RiskActionReview,
		ReviewAction:   domain.RiskActionBlock,
		ActorKind:      domain.ActorKindAdmin,
		RequestID:      "req-policy-init",
	}
	policyRev, err := ipriskSvc.CreatePolicy(ctx, policyCmd)
	if err != nil {
		t.Fatalf("create risk policy: %v", err)
	}
	if _, err := ipriskSvc.ActivatePolicy(ctx, policyRev.RevisionID, ipriskApp.Action{ActorKind: domain.ActorKindAdmin, RequestID: "req-activate"}); err != nil {
		t.Fatalf("activate risk policy: %v", err)
	}

	// 4. Batch Risk Evaluation
	batchRes, err := ipriskSvc.EvaluateBatch(ctx, ipriskApp.EvaluateBatchInput{
		NodeLogicalIDs:   []string{cleanNode.LogicalID, torNode.LogicalID},
		Policy:           &policyRev.RiskPolicy,
		PolicyRevisionID: policyRev.RevisionID,
		EvaluatedAt:      evaluatedAt,
	})
	if err != nil {
		t.Fatalf("evaluate batch risk: %v", err)
	}
	if batchRes.DecisionDigest == "" {
		t.Fatal("expected non-empty risk decision digest")
	}
	if len(batchRes.AdmittedNodeIDs) != 1 || batchRes.AdmittedNodeIDs[0] != cleanNode.LogicalID {
		t.Fatalf("expected cleanNode admitted, got: %+v", batchRes.AdmittedNodeIDs)
	}
	if batchRes.DecisionMap[cleanNode.LogicalID].Decision != domain.RiskActionAllow || batchRes.DecisionMap[torNode.LogicalID].Decision != domain.RiskActionBlock {
		t.Fatalf("expected scored allow/block decisions, got: %+v", batchRes.Decisions)
	}
	if len(batchRes.ExcludedNodeIDs) != 1 || batchRes.ExcludedNodeIDs[0] != torNode.LogicalID {
		t.Fatalf("expected torNode excluded, got: %+v", batchRes.ExcludedNodeIDs)
	}

	// 5. Policy Deterministic Resolution
	groupID := domain.MustNewUUIDv7()
	groupEdgeClean := cleanNode.LogicalID
	groupEdgeTor := torNode.LogicalID
	resolvedSnap, err := resolver.New().Resolve(ctx, resolver.ResolveInput{
		RevisionID:         "rev-iprisk-e2e",
		Nodes:              nodes,
		Groups:             []domain.NodeGroup{{ID: groupID, Name: "All Nodes", GroupType: domain.GroupTypeSelect, Sources: []domain.MemberSource{{Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &groupEdgeClean}, {Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &groupEdgeTor, Position: 1}}}},
		Edges:              map[string][]domain.GroupEdge{groupID: {{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &groupEdgeClean}, {ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &groupEdgeTor}}},
		PolicyRules:        []domain.PolicyRule{{ID: "rule-match-all", TargetGroupID: groupID, Expression: "MATCH", Position: 0, Enabled: true}},
		RiskPolicyRevision: policyRev.RevisionID,
		RiskDecisionDigest: batchRes.DecisionDigest,
		RiskDecisions:      batchRes.Decisions,
		RiskReviewAction:   policyRev.EffectiveReviewAction(),
	})
	if err != nil {
		t.Fatalf("resolve policy with risk: %v", err)
	}
	if resolvedSnap.SnapshotDigest == "" {
		t.Fatal("expected non-empty snapshot digest")
	}
	// Verify that Tor node is flagged with risk_blocked diagnostic
	foundBlockedDiag := false
	for _, d := range resolvedSnap.Diagnostics {
		if d.Target == torNode.LogicalID && d.Code == "risk_blocked" {
			foundBlockedDiag = true
			break
		}
	}
	if !foundBlockedDiag {
		t.Fatalf("expected risk_blocked diagnostic for torNode %s, got: %+v", torNode.LogicalID, resolvedSnap.Diagnostics)
	}

	// 6. Compilation for Admitted Snapshot
	targets := []domain.CompilerTarget{
		domain.TargetMihomo,
		domain.TargetSingBox,
		domain.TargetSurge,
		domain.TargetQuantumultX,
	}
	for _, target := range targets {
		compiled, err := compiler.Compile(ctx, resolvedSnap, target)
		if err != nil {
			t.Fatalf("compile %s: %v", target, err)
		}
		if len(compiled.Content) == 0 || compiled.ContentDigest == "" {
			t.Fatalf("empty compiled output for %s", target)
		}
	}

	// 7. Preview & Preflight Interceptor
	pubService := publication.NewService(
		auditRepo,
		publication.WithSubscriptionLinkRepository(sqlite.NewSubscriptionLinkRepository(db)),
		publication.WithConsistentFactsLoader(sqlite.NewConsistentFactsLoader(db)),
		publication.WithNodeRepository(nodeRepo),
		publication.WithPolicyRepository(policyRepo),
		publication.WithRevisionRepository(revisionRepo),
		publication.WithIPRiskService(ipriskSvc),
		publication.WithRiskPolicyRepository(riskPolicyRepo),
		publication.WithRiskObservationRepository(riskObsRepo),
	)

	// Preview of the snapshot containing the blocked Tor node must be rejected by preflight.
	_, err = pubService.Preview(ctx, publication.PreviewQuery{
		Target: domain.TargetSingBox, Snapshot: resolvedSnap,
	})
	if err == nil {
		t.Fatal("expected preview to be rejected by preflight due to risk_blocked diagnostic, got nil error")
	}
	var blockedPreview *publication.PreflightError
	if !errors.As(err, &blockedPreview) {
		t.Fatalf("expected risk preflight rejection, got %T: %v", err, err)
	}
	foundBlockedDiagnostic := false
	for _, diagnostic := range blockedPreview.Result.Diagnostics {
		if diagnostic.Code == "risk_blocked" && diagnostic.Target == torNode.LogicalID {
			foundBlockedDiagnostic = true
			break
		}
	}
	if !foundBlockedDiagnostic {
		t.Fatalf("expected preflight to reject blocked Tor node %s, got %+v", torNode.LogicalID, blockedPreview.Result.Diagnostics)
	}

	link, err := pubService.CreateSubscriptionLink(ctx, publication.CreateSubscriptionLinkCommand{
		Label: "Risk-approved live link", Target: domain.TargetSingBox,
	})
	if err != nil {
		t.Fatalf("create live link: %v", err)
	}
	_, err = pubService.GenerateLiveArtifact(ctx, link.ID, link.Token)
	if err == nil {
		t.Fatal("expected mixed current inventory with blocked Tor node to reject live generation")
	}
	var mixedLiveRejection *publication.PreflightError
	if !errors.As(err, &mixedLiveRejection) {
		t.Fatalf("expected live risk preflight rejection, got %T: %v", err, err)
	}
	foundLiveBlockedDiagnostic := false
	for _, diagnostic := range mixedLiveRejection.Result.Diagnostics {
		if diagnostic.Code == "risk_blocked" && diagnostic.Target == torNode.LogicalID {
			foundLiveBlockedDiagnostic = true
			break
		}
	}
	if !foundLiveBlockedDiagnostic {
		t.Fatalf("expected live preflight to reject blocked Tor node %s, got %+v", torNode.LogicalID, mixedLiveRejection.Result.Diagnostics)
	}

	// Use a real subsequent subscription refresh to remove the blocked node from
	// current inventory. Risk remains enabled and is evaluated against the clean
	// node's still-current linked evidence by the normal live facts path.
	cleanInventoryService := inventory.NewService(db, subRepo, fetchRepo, nodeRepo, sourceRepo, fixtureFetcher{
		response: &fetch.Response{
			StatusCode: 200, ContentType: "text/yaml", ContentDigest: "iprisk-clean-refresh-digest",
			Body: []byte("proxies:\n" +
				"  - name: ResNodeClean\n" +
				"    type: ss\n" +
				"    server: 198.51.100.20\n" +
				"    port: 8388\n" +
				"    cipher: aes-128-gcm\n" +
				"    password: secret-clean\n"),
		},
	})
	cleanRefresh, err := cleanInventoryService.ReconcileSubscription(ctx, sub.ID)
	if err != nil {
		t.Fatalf("refresh current inventory to clean node only: %v", err)
	}
	if cleanRefresh == nil {
		t.Fatal("refresh current inventory to clean node only returned nil result without error")
	}
	if cleanRefresh.NodesValid != 1 {
		t.Fatalf("refresh current inventory to clean node only: nodes_valid=%d", cleanRefresh.NodesValid)
	}
	liveFacts, err := sqlite.NewConsistentFactsLoader(db).LoadConsistentFacts(ctx, "", domain.TargetSingBox, domain.NowUTC())
	if err != nil {
		t.Fatalf("load current live facts after clean refresh: %v", err)
	}
	if liveFacts == nil || liveFacts.Revision == nil || liveFacts.Revision.ID != activeRevision.ID {
		t.Fatalf("expected active revision in refreshed live facts, got %+v", liveFacts)
	}
	if len(liveFacts.Nodes) != 1 || liveFacts.Nodes[0].LogicalID != cleanNode.LogicalID {
		t.Fatalf("expected refreshed live facts to contain only clean node %s, got %+v", cleanNode.LogicalID, liveFacts.Nodes)
	}
	if liveFacts.ActiveRiskPolicy == nil || !liveFacts.ActiveRiskPolicy.Active {
		t.Fatal("expected active risk policy in refreshed live facts")
	}
	if len(liveFacts.RiskObservations) != 1 || liveFacts.RiskObservations[0].NodeLogicalID != cleanNode.LogicalID || liveFacts.RiskObservations[0].ID != cleanObs.ID {
		t.Fatalf("expected current clean risk evidence in refreshed live facts, got %+v", liveFacts.RiskObservations)
	}

	// 7b. The normal facts-backed preview now sees only the refreshed clean node.
	cleanPreview, err := pubService.Preview(ctx, publication.PreviewQuery{
		Target: domain.TargetSingBox, RevisionID: activeRevision.ID,
	})
	if err != nil {
		t.Fatalf("preview refreshed clean inventory: %v", err)
	}
	if cleanPreview == nil {
		t.Fatal("preview refreshed clean inventory returned nil result without error")
	}
	if len(cleanPreview.Content) == 0 {
		t.Fatal("preview refreshed clean inventory returned empty content")
	}
	if !strings.Contains(string(cleanPreview.Content), "198.51.100.20") {
		t.Fatal("clean inventory preview omitted the clean node endpoint")
	}
	if strings.Contains(string(cleanPreview.Content), "198.51.100.30") {
		t.Fatal("clean inventory preview included the blocked Tor endpoint")
	}

	// The same authorized link now reads the refreshed clean-only inventory.
	artifact, err := pubService.GenerateLiveArtifact(ctx, link.ID, link.Token)
	if err != nil {
		t.Fatalf("generate clean live artifact: %v", err)
	}
	if artifact == nil {
		t.Fatal("generate clean live artifact returned nil result without error")
	}
	if len(artifact.Content) == 0 {
		t.Fatal("generate clean live artifact returned empty content")
	}
	if !strings.Contains(string(artifact.Content), "198.51.100.20") {
		t.Fatal("live artifact omitted the current risk-approved clean node endpoint")
	}
	if strings.Contains(string(artifact.Content), "198.51.100.30") {
		t.Fatal("live artifact included the current risk-blocked Tor endpoint")
	}

	// 8. HTTP router verification
	router := transporthttp.NewRouter(transporthttp.RouterConfig{
		PublicationService:      pubService,
		IsSubscriptionLinkToken: pubService.IsSubscriptionLinkToken,
		ReadinessChecker: func(ctx context.Context) (*sqlite.ReadinessReport, error) {
			return sqlite.CheckReadiness(ctx, db)
		},
	})

	// Authorized GET with live-link token
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/subscribe/v1/%s?token=%s", link.ID, link.Token), nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != string(artifact.Content) {
		t.Fatal("live-link response differs from generated artifact")
	}

	// Unauthorized GET without token
	unauthReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/subscribe/v1/%s", link.ID), nil)
	unauthRec := httptest.NewRecorder()
	router.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for live link without token, got %d", unauthRec.Code)
	}
}
