package publication_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
)

func incompatibleMihomoFacts() *domain.ConsistentFacts {
	now := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	goodID, badID := "node_0123456789abcdef", "node_abcdef0123456789"
	good := domain.Node{LogicalID: goodID, DisplayName: "Good", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "synthetic-secret"}, CreatedAt: now, UpdatedAt: now}
	bad := good
	bad.LogicalID, bad.DisplayName, bad.Server = badID, "Legacy", "192.0.2.2"
	bad.Credentials.Transport = map[string]string{"skip_cert_verify": "true"}
	const mainID = "019a8320-0000-7000-8000-000000000001"
	const fallbackID = "019a8320-0000-7000-8000-000000000002"
	groups := []domain.NodeGroup{
		{ID: mainID, Name: "Main", GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true},
		{ID: fallbackID, Name: "Fallback", GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true},
	}
	sources := map[string][]domain.MemberSource{
		mainID:     {{ID: "good-source", GroupID: mainID, Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &goodID}},
		fallbackID: {{ID: "legacy-source", GroupID: fallbackID, Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &badID}},
	}
	for i := range groups {
		groups[i].Sources = sources[groups[i].ID]
	}
	pass := true
	return &domain.ConsistentFacts{
		AsOf: now, Revision: &domain.ConfigurationRevision{ID: "rev-projection", State: domain.RevisionStateActive, CreatedAt: now},
		Nodes: []domain.Node{good, bad}, Groups: groups, GroupSources: sources,
		GlobalEmptyFallbackPass: &pass,
		PolicyRules: []domain.PolicyRule{
			{ID: "specific", RevisionID: "rev-projection", TargetGroupID: fallbackID, Expression: "DOMAIN,fixture.invalid", Enabled: true},
			{ID: "terminal", RevisionID: "rev-projection", TargetGroupID: mainID, Expression: "MATCH", Position: 1, Enabled: true},
		},
	}
}

func TestMihomoProjectionPreviewLiveAndPublicExportAgree(t *testing.T) {
	ctx := context.Background()
	facts := incompatibleMihomoFacts()
	loader := &memoryFactsLoader{facts: facts}
	svc := publication.NewService(nil, publication.WithConsistentFactsLoader(loader))
	live, projected, err := svc.BuildCurrentArtifact(ctx, facts, domain.TargetMihomo)
	if err != nil {
		t.Fatal(err)
	}
	if len(projected.Nodes) != 1 || len(live.ExcludedNodes) != 1 || live.ExcludedNodes[0].NodeID != facts.Nodes[1].LogicalID || live.ExcludedNodes[0].DisplayName != "Legacy" {
		t.Fatalf("wrong projection: %+v %+v", projected.Nodes, live.ExcludedNodes)
	}
	if !strings.Contains(string(live.Content), "empty-fallback: PASS") || !strings.Contains(string(live.Content), "- PASS") || strings.Contains(string(live.Content), "Legacy") {
		t.Fatalf("missing PASS or incompatible node leaked: %s", live.Content)
	}
	if len(facts.Nodes) != 2 || len(facts.Groups[1].Sources) != 1 {
		t.Fatal("projection mutated inventory facts")
	}
	preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetMihomo})
	if err != nil {
		t.Fatal(err)
	}
	if string(preview.Content) != string(live.Content) || preview.SnapshotDigest != live.SnapshotDigest || !reflect.DeepEqual(preview.Manifest.Excluded, live.ExcludedNodes) {
		t.Fatalf("preview/live divergence: %+v %+v", preview.Manifest, live)
	}
	if preview.Manifest.NodeCount != 1 || preview.Manifest.ExcludedCount != 1 || preview.Manifest.Included[0].NodeID != facts.Nodes[0].LogicalID {
		t.Fatalf("wrong manifest: %+v", preview.Manifest)
	}
	foundWarning := false
	for _, d := range preview.Diagnostics {
		if d.Code == "unsupported_target_capability" && d.Target == "mihomo" && d.Severity == resolver.DiagnosticSeverityWarning {
			foundWarning = true
		}
	}
	if !foundWarning {
		t.Fatal("exclusion not diagnosed")
	}
	// A current visible-node rename must affect live output without changing the old preview.
	facts.Nodes[0].DisplayName = "Visible node renamed"
	liveAfterVisibleRename, _, err := svc.BuildCurrentArtifact(ctx, facts, domain.TargetMihomo)
	if err != nil {
		t.Fatal(err)
	}
	if string(liveAfterVisibleRename.Content) == string(preview.Content) || !strings.Contains(string(liveAfterVisibleRename.Content), "Visible node renamed") || !strings.Contains(string(preview.Content), "Good") || strings.Contains(string(preview.Content), "Visible node renamed") {
		t.Fatal("live output did not observe visible-node rename or original preview changed")
	}

	// An excluded-node rename belongs only in the new exclusion metadata, not YAML.
	facts.Nodes[1].DisplayName = "Renamed excluded node"
	liveAfterExcludedRename, _, err := svc.BuildCurrentArtifact(ctx, facts, domain.TargetMihomo)
	if err != nil {
		t.Fatal(err)
	}
	if string(liveAfterExcludedRename.Content) != string(liveAfterVisibleRename.Content) || len(liveAfterExcludedRename.ExcludedNodes) != 1 || liveAfterExcludedRename.ExcludedNodes[0].DisplayName != "Renamed excluded node" || strings.Contains(string(liveAfterExcludedRename.Content), "Renamed excluded node") {
		t.Fatalf("excluded-node rename leaked or was not reflected in exclusion metadata: %+v", liveAfterExcludedRename.ExcludedNodes)
	}
	if len(compiler.ValidateTargetCapabilities(&resolver.ResolvedPolicySnapshot{Nodes: []resolver.ResolvedNode{{LogicalID: facts.Nodes[1].LogicalID, DisplayName: "Legacy", Protocol: domain.ProtocolSS, Server: "192.0.2.2", Port: 8388, Credentials: facts.Nodes[1].Credentials}}}, domain.TargetMihomo)) == 0 {
		t.Fatal("capability validator no longer diagnoses original node")
	}
}

func TestMihomoProjectionRejectsUnusableTopologyAndAllExcluded(t *testing.T) {
	ctx := context.Background()
	for _, scenario := range []string{"no-pass", "all-excluded"} {
		t.Run(scenario, func(t *testing.T) {
			facts := incompatibleMihomoFacts()
			if scenario == "no-pass" {
				disabled := false
				facts.GlobalEmptyFallbackPass = &disabled
			} else {
				facts.Nodes = facts.Nodes[1:]
			}
			svc := publication.NewService(nil, publication.WithConsistentFactsLoader(&memoryFactsLoader{facts: facts}))
			if _, _, err := svc.BuildCurrentArtifact(ctx, facts, domain.TargetMihomo); err == nil {
				t.Fatal("unusable live export succeeded")
			}
			if _, err := svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetMihomo}); err == nil {
				t.Fatal("unusable preview succeeded")
			}
		})
	}
}

func TestMihomoSnapshotPreflightAndPreviewUseProjection(t *testing.T) {
	ctx := context.Background()
	facts := incompatibleMihomoFacts()
	input := resolver.ResolveInput{Nodes: facts.Nodes, Groups: facts.Groups, GroupSources: facts.GroupSources, PolicyRules: facts.PolicyRules, GlobalEmptyFallbackPass: facts.GlobalEmptyFallbackPass, RevisionID: facts.Revision.ID}
	snapshot, err := resolver.New().Resolve(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	svc := publication.NewService(nil)
	preflight, err := svc.Preflight(ctx, publication.PreflightCommand{Target: domain.TargetMihomo, Snapshot: snapshot})
	if err != nil || !preflight.Allowed || preflight.SnapshotDigest == snapshot.SnapshotDigest {
		t.Fatalf("preflight rejected projected snapshot: %+v %v", preflight, err)
	}
	preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetMihomo, Snapshot: snapshot})
	if err != nil || preview.Manifest.ExcludedCount != 1 {
		t.Fatalf("snapshot preview failed: %+v %v", preview, err)
	}
	preview, err = previewArtifact(ctx, svc, publication.PreviewQuery{Target: domain.TargetMihomo, Snapshot: snapshot})
	if err != nil || preview.Manifest.ExcludedCount != 1 {
		t.Fatalf("direct preview bypassed projection: %+v %v", preview, err)
	}
	if len(snapshot.Nodes) != 2 {
		t.Fatal("preview mutated original snapshot")
	}
	for _, group := range snapshot.Groups {
		if group.EffectiveEmptyPass {
			t.Fatal("preview mutated original group PASS state")
		}
	}
}
