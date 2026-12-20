package publication_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/resolver"
	transporthttp "clash-sub-parser/internal/transport/http"
)

// The application must redact topology diagnostics, not rely on the HTTP error
// formatter: read-only preflight and internal snapshot callers share this boundary.
func TestPreflightTopologyRedaction(t *testing.T) {
	ctx := context.Background()
	db := newCleanSQLiteDB(t)
	now := domain.NowUTC()
	const credential = "synthetic-topology-password"
	const privateGroup = "private-group-marker synthetic-topology-password"
	const privateRule = "private-rule-marker.invalid"
	private := []string{privateGroup, privateRule, credential}
	assertSafe := func(value any) {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("encode diagnostic view: %v", err)
		}
		for _, marker := range private {
			if strings.Contains(string(body), marker) {
				t.Fatal("public diagnostic view exposed synthetic private topology or credentials")
			}
		}
	}
	ssID := "node_00000000000000000000000000000011"
	vlessID := "node_00000000000000000000000000000012"
	nodes := []domain.Node{
		{LogicalID: ssID, Protocol: domain.ProtocolSS, DisplayName: "Safe Synthetic SS", Server: "198.51.100.21", Port: 8388, Active: true, ConnectionRevision: 1,
			Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "synthetic-ss-password"}, CreatedAt: now, UpdatedAt: now},
		{LogicalID: vlessID, Protocol: domain.ProtocolVLESS, DisplayName: "Excluded Synthetic VLESS", Server: "198.51.100.22", Port: 443, Active: true, ConnectionRevision: 1,
			Credentials: domain.InboundProtocolCredential{UUID: "11111111-2222-4333-8444-555555555555", Transport: map[string]string{"network": "kcp", "path": credential}}, CreatedAt: now, UpdatedAt: now},
	}
	setupSyntheticInventory(t, ctx, db, nodes)
	revisions := sqlite.NewRevisionRepository(db)
	rev := &domain.ConfigurationRevision{ID: domain.MustNewUUIDv7(), State: domain.RevisionStateDraft, ContentDigest: "synthetic-topology", CreatedAt: now}
	if err := revisions.Create(ctx, rev); err != nil {
		t.Fatal(err)
	}
	if err := revisions.SetActive(ctx, rev.ID); err != nil {
		t.Fatal(err)
	}
	policies := sqlite.NewPolicyRepository(db)
	emptyID, populatedID := domain.MustNewUUIDv7(), domain.MustNewUUIDv7()
	for _, group := range []domain.NodeGroup{
		{ID: emptyID, Name: privateGroup, GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true, CreatedAt: now, UpdatedAt: now},
		{ID: populatedID, Name: "Safe Destination", GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true, CreatedAt: now, UpdatedAt: now},
	} {
		sources := []domain.MemberSource{}
		if group.ID == populatedID {
			sources = append(sources, domain.MemberSource{ID: domain.MustNewUUIDv7(), Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &ssID})
		}
		if _, err := policies.SaveGroupWithSources(ctx, &group, 0, sources); err != nil {
			t.Fatal(err)
		}
	}
	for _, rule := range []domain.PolicyRule{
		{ID: domain.MustNewUUIDv7(), RevisionID: rev.ID, TargetGroupID: emptyID, Expression: "DOMAIN-SUFFIX," + privateRule, Position: 0, Enabled: true},
		{ID: domain.MustNewUUIDv7(), RevisionID: rev.ID, TargetGroupID: populatedID, Expression: "MATCH", Position: 1, Enabled: true},
	} {
		if err := policies.CreatePolicyRule(ctx, &rule); err != nil {
			t.Fatal(err)
		}
	}
	filterRepo := sqlite.NewNodeFilterRepository(db)
	strict := false
	if err := filterRepo.SetGlobalFilter(ctx, &domain.GlobalNodeFilter{EmptyFallbackPass: &strict, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	loader := sqlite.NewConsistentFactsLoader(db)
	pubRepo := sqlite.NewPublicationRepository(db)
	svc := publication.NewService(pubRepo, sqlite.NewAuditRepository(db), publication.WithConsistentFactsLoader(loader))
	facts, err := loader.LoadConsistentFacts(ctx, rev.ID, domain.TargetMihomo, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := resolver.New().Resolve(ctx, resolver.ResolveInput{
		RevisionID: rev.ID, Nodes: facts.Nodes, Groups: facts.Groups, GroupSources: facts.GroupSources, Edges: facts.GroupEdges,
		PolicyRules: facts.PolicyRules, GlobalEmptyFallbackPass: &strict, NodeSources: facts.NodeSources,
		EnabledSubscriptionIDs: facts.EnabledSubscriptionIDs, DNS: resolver.DNSConfig{Enabled: false}, AsOf: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	rawDiagnostics, err := json.Marshal(compiler.ValidateTargetCapabilities(raw, domain.TargetMihomo))
	if err != nil || !strings.Contains(string(rawDiagnostics), privateGroup) || !strings.Contains(string(rawDiagnostics), credential) {
		t.Fatal("synthetic raw compiler diagnostics must actually contain the private group/credential markers")
	}
	// A second raw internal topology demonstrates why a rule expression cannot
	// simply be passed through the generic credential sanitizer.
	internal := *raw
	internal.Rules = append([]resolver.ResolvedRule(nil), raw.Rules...)
	internal.Rules = append(internal.Rules, resolver.ResolvedRule{ID: domain.MustNewUUIDv7(), TargetGroupID: domain.MustNewUUIDv7(), TargetGroupName: "Absent Private Group", Expression: "DOMAIN-SUFFIX," + privateRule})
	rawRuleDiagnostics, err := json.Marshal(compiler.ValidateTargetCapabilities(&internal, domain.TargetMihomo))
	if err != nil || !strings.Contains(string(rawRuleDiagnostics), privateRule) {
		t.Fatal("raw internal diagnostic must actually contain the private rule marker")
	}
	readCount := func(query string) int {
		t.Helper()
		var count int
		if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	beforeDrafts := readCount("SELECT count(*) FROM publications")
	beforeAudits := readCount("SELECT count(*) FROM audit_events WHERE action='publication.preview' AND result='failure'")
	checkRejected := func(result *publication.PreflightResult) {
		t.Helper()
		if result == nil || result.Allowed || result.SnapshotDigest == "" {
			t.Fatal("preflight must reject with the actual projected snapshot digest")
		}
		assertSafe(result)
		empty, required, exclusion := false, false, false
		for _, d := range result.Diagnostics {
			empty = empty || d.Code == "empty_routed_group" && d.Target == emptyID
			required = required || d.Code == "required_nonempty"
			exclusion = exclusion || d.Code == "unsupported_target_capability" && d.Severity == resolver.DiagnosticSeverityWarning && d.Target == string(domain.TargetMihomo)
		}
		if !empty || !required || !exclusion {
			t.Fatal("preflight lost routed group identity, compiler diagnostic or exclusion warning")
		}
	}
	result, err := svc.Preflight(ctx, publication.PreflightCommand{Target: domain.TargetMihomo, RevisionID: rev.ID})
	if err != nil {
		t.Fatal(err)
	}
	checkRejected(result)
	_, resolved, buildErr := svc.BuildCurrentArtifact(ctx, facts, domain.TargetMihomo)
	if buildErr == nil || resolved == nil || resolved.SnapshotDigest != result.SnapshotDigest {
		t.Fatal("preflight summary must identify the same target-projected snapshot")
	}
	assertSafe(resolved.Diagnostics)
	computed, err := resolver.ComputeSnapshotDigest(resolved)
	if err != nil || computed != resolved.SnapshotDigest {
		t.Fatal("redacted snapshot digest does not describe its returned diagnostics")
	}
	internalResult, err := svc.Preflight(ctx, publication.PreflightCommand{Target: domain.TargetMihomo, Snapshot: &internal})
	if err != nil {
		t.Fatal(err)
	}
	assertSafe(internalResult)
	if internalResult.Allowed {
		t.Fatal("internal invalid topology must remain blocked after redaction")
	}
	router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: "synthetic-preflight-admin", PublicationService: svc})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer synthetic-preflight-admin")
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		for _, marker := range private {
			if strings.Contains(response.Body.String(), marker) {
				t.Fatal("HTTP diagnostic response leaked synthetic private data")
			}
		}
		return response
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		path, body := "/api/v1/publications/preflight?target=mihomo", ""
		if method == http.MethodPost {
			path, body = "/api/v1/publications/preflight", `{"target":"mihomo"}`
		}
		response := request(method, path, body)
		if response.Code != http.StatusOK {
			t.Fatalf("read-only HTTP preflight failed: status=%d", response.Code)
		}
		var envelope struct {
			Data publication.PreflightResult `json:"data"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		checkRejected(&envelope.Data)
		if envelope.Data.SnapshotDigest != result.SnapshotDigest {
			t.Fatal("HTTP preflight changed the projected snapshot identity")
		}
	}
	if readCount("SELECT count(*) FROM publications") != beforeDrafts || readCount("SELECT count(*) FROM audit_events WHERE action='publication.preview' AND result='failure'") != beforeAudits {
		t.Fatal("read-only preflight created a draft or failure audit")
	}
	// Pure topology/capability rejection is a 422 with one failed draft; both
	// application and HTTP preview record exactly one safe rejection audit.
	_, err = svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetMihomo, RevisionID: rev.ID})
	var capability *publication.CapabilityValidationError
	if !errors.As(err, &capability) || capability.SnapshotID == "" {
		t.Fatal("capability preview must return its failed snapshot")
	}
	assertSafe(capability)
	if readCount("SELECT count(*) FROM audit_events WHERE action='publication.preview' AND result='failure'") != beforeAudits+1 {
		t.Fatal("application preview rejection must record exactly one audit")
	}
	response := request(http.MethodPost, "/api/v1/publications/preview", `{"target":"mihomo"}`)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("pure capability preview must be 422: status=%d", response.Code)
	}
	var failure struct {
		Details struct {
			SnapshotID string `json:"snapshot_id"`
		} `json:"details"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil || !strings.HasPrefix(failure.Details.SnapshotID, "snapshot_") || !domain.IsValidUUIDv7(strings.TrimPrefix(failure.Details.SnapshotID, "snapshot_")) {
		t.Fatal("HTTP failed preview returned an illegal snapshot identity")
	}
	draft, err := pubRepo.GetByID(ctx, failure.Details.SnapshotID)
	if err != nil || draft.State != domain.PublicationStateDraft || len(draft.Content) != 0 {
		t.Fatal("capability rejection must persist an empty failed draft")
	}
	assertSafe(draft)
	if readCount("SELECT count(*) FROM publications") != beforeDrafts+2 || readCount("SELECT count(*) FROM audit_events WHERE action='publication.preview' AND result='failure'") != beforeAudits+2 {
		t.Fatal("each capability rejection must create exactly one failed draft and audit")
	}
	response = request(http.MethodGet, "/api/v1/publications/"+draft.ID, "")
	if response.Code != http.StatusOK {
		t.Fatalf("failed draft admin read failed: status=%d", response.Code)
	}
	for _, target := range []domain.CompilerTarget{domain.TargetSingBox, domain.TargetSurge, domain.TargetQuantumultX} {
		preflight, err := svc.Preflight(ctx, publication.PreflightCommand{Target: target, RevisionID: rev.ID})
		if err != nil || !preflight.Allowed {
			t.Fatalf("node-only target must ignore unrelated policy topology: target=%s err=%v", target, err)
		}
		assertSafe(preflight)
	}
	// An exhausted global filter is not a capability draft: preview is 409,
	// no new draft is written, but one safe rejection audit is retained.
	if err := filterRepo.SetGlobalFilter(ctx, &domain.GlobalNodeFilter{Spec: domain.NodeFilterSpec{Conditions: []domain.FilterCondition{{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpRegex, Value: "^no-synthetic-node-matches$"}}}, EmptyFallbackPass: &strict, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	response = request(http.MethodPost, "/api/v1/publications/preview", `{"target":"mihomo"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "filtered_nodes_empty") {
		t.Fatal("filter exhaustion must remain a 409 preflight rejection")
	}
	if readCount("SELECT count(*) FROM publications") != beforeDrafts+2 || readCount("SELECT count(*) FROM audit_events WHERE action='publication.preview' AND result='failure'") != beforeAudits+3 {
		t.Fatal("preflight rejection wrote a draft or an incorrect number of audits")
	}
	rows, err := db.QueryContext(ctx, "SELECT redacted_summary FROM audit_events WHERE action='publication.preview' AND result='failure'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var summary string
		if err := rows.Scan(&summary); err != nil {
			t.Fatal(err)
		}
		assertSafe(summary)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
