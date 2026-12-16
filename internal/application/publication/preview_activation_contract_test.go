package publication_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
)

type contractFactsLoader struct {
	facts                   *domain.ConsistentFacts
	liveCalls, previewCalls int
}

func (l *contractFactsLoader) LoadConsistentFacts(_ context.Context, _ string, _ domain.CompilerTarget, _ time.Time) (*domain.ConsistentFacts, error) {
	l.liveCalls++
	return l.facts, nil
}
func (l *contractFactsLoader) LoadPreviewFacts(_ context.Context, _ string, _ domain.CompilerTarget, _ time.Time) (*domain.ConsistentFacts, error) {
	l.previewCalls++
	return l.facts, nil
}

func contractFacts() *domain.ConsistentFacts {
	nodes, _ := setupSampleNodeSource().ListAll(context.Background(), domain.NodeFilter{})
	return &domain.ConsistentFacts{AsOf: domain.NowUTC(), Revision: &domain.ConfigurationRevision{ID: "revision-contract", State: domain.RevisionStateActive}, Nodes: nodes,
		NodeSources:        map[string][]domain.NodeSource{"node-hk-01": {{NodeLogicalID: "node-hk-01", SubscriptionID: "source-A"}}},
		LatestObservations: map[string]map[domain.ProbeKind]domain.ProbeObservation{"node-hk-01": {domain.ProbeKindBaseline: {NodeLogicalID: "node-hk-01", Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable}}},
	}
}
func TestPreviewProviderConsumesOneFactsSnapshotAndOwnsOverlay(t *testing.T) {
	facts := contractFacts()
	saved := domain.NodeGroup{ID: "saved", Name: "Saved", GroupType: domain.GroupTypeSelect, Sources: []domain.MemberSource{{ID: "old", GroupID: "saved", Kind: domain.SourceKindRegex, Operation: domain.OperationAdd, Pattern: ptr(".*")}}}
	facts.Groups = []domain.NodeGroup{saved}
	facts.GroupSources = map[string][]domain.MemberSource{saved.ID: saved.Sources}
	loader := &contractFactsLoader{facts: facts}
	svc := publication.NewService(newMockPublicationRepo(), nil, publication.WithConsistentFactsLoader(loader))
	draft := saved
	draft.Sources = []domain.MemberSource{{ID: "new", GroupID: "saved", Kind: domain.SourceKindFilter, Operation: domain.OperationAdd, FilterSpec: draftSourceFilter()}}
	input, err := svc.AssembleResolveInputForPreview(context.Background(), "", &draft)
	if err != nil {
		t.Fatal(err)
	}
	if loader.previewCalls != 1 || loader.liveCalls != 0 {
		t.Fatal("draft did not use one complete preview snapshot")
	}
	if input.GroupSources["saved"][0].ID != "new" || facts.GroupSources["saved"][0].ID != "old" || facts.Groups[0].Sources[0].ID != "old" {
		t.Fatal("overlay changed saved graph")
	}
	if len(input.NodeSources["node-hk-01"]) != 1 || input.LatestObservations["node-hk-01"][domain.ProbeKindBaseline].Verdict != domain.VerdictAvailable {
		t.Fatal("draft evidence absent")
	}
	input.Groups[0].Name = "consumer mutation"
	input.GroupSources["saved"][0].ID = "consumer mutation"
	if facts.Groups[0].Name != "Saved" || facts.GroupSources["saved"][0].ID != "old" {
		t.Fatal("consumer changed immutable facts")
	}
	// A newly introduced subscription binding receives source facts even when the saved graph had no dependency.
	chainInput, err := svc.AssembleResolveInput(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(chainInput.NodeSources) == 0 || loader.previewCalls != 2 {
		t.Fatal("new chain target evidence missing")
	}
}
func TestPublicationPreviewAThenLiveBActivatesOnlyFrozenA(t *testing.T) {
	ctx := context.Background()
	loader := &contractFactsLoader{facts: contractFacts()}
	repo := newMockPublicationRepo()
	svc := publication.NewService(repo, nil, publication.WithConsistentFactsLoader(loader))
	preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetSingBox})
	if err != nil {
		t.Fatal(err)
	}
	frozen := string(preview.Content)
	next := contractFacts()
	next.Nodes = append([]domain.Node(nil), next.Nodes...)
	next.Nodes[0].DisplayName = "Generation B"
	loader.facts = next
	live, _, err := svc.BuildCurrentArtifact(ctx, next, domain.TargetSingBox)
	if err != nil {
		t.Fatal(err)
	}
	if string(live.Content) == frozen {
		t.Fatal("fixture did not change live bytes")
	}
	before := loader.liveCalls + loader.previewCalls
	active, err := svc.Publish(ctx, publication.PublishCommand{Target: domain.TargetSingBox, SnapshotID: preview.SnapshotID})
	if err != nil {
		t.Fatal(err)
	}
	if loader.liveCalls+loader.previewCalls != before {
		t.Fatal("activation reread live facts")
	}
	served, err := svc.ResolveAndServe(ctx, active.Publication.ID, active.RawToken)
	if err != nil {
		t.Fatal(err)
	}
	if string(served.Content) != frozen || served.ContentDigest != preview.ContentDigest {
		t.Fatal("activation recomputed frozen A")
	}
	_, err = svc.Publish(ctx, publication.PublishCommand{Target: domain.TargetSingBox, SnapshotID: preview.SnapshotID})
	var de *domain.DomainError
	if !errors.As(err, &de) || de.Category != domain.CategoryConflict {
		t.Fatalf("active retry must conflict, got %v", err)
	}
	if _, err = svc.ResolveAndServe(ctx, active.Publication.ID, active.RawToken); err != nil {
		t.Fatal("retry invalidated original token")
	}
}
func TestPublishRequiresFrozenIDAndPreviewRequiresLoader(t *testing.T) {
	svc := publication.NewService(newMockPublicationRepo(), nil)
	_, err := svc.Publish(context.Background(), publication.PublishCommand{Target: domain.TargetMihomo, Snapshot: buildSampleSnapshot()})
	var de *domain.DomainError
	if !errors.As(err, &de) || de.Code != "snapshot_required" {
		t.Fatalf("missing ID accepted: %v", err)
	}
	_, err = svc.AssembleResolveInput(context.Background(), "")
	if !errors.As(err, &de) || de.Code != "missing_loader" {
		t.Fatalf("missing preview loader accepted: %v", err)
	}
	_, err = svc.Preview(context.Background(), publication.PreviewQuery{Target: domain.TargetMihomo})
	if !errors.As(err, &de) || de.Code != "missing_loader" {
		t.Fatalf("missing facts loader accepted: %v", err)
	}
}
