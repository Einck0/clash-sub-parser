package publication_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
)

type setFilterSourceRepo struct {
	domain.NodeSourceRepository
	facts map[string][]domain.NodeSource
	calls int
}

func (r *setFilterSourceRepo) ListByNodes(_ context.Context, _ []string) (map[string][]domain.NodeSource, error) {
	r.calls++
	return r.facts, nil
}

func TestSetFiltersPreviewAndPublicationUseSameEvidence(t *testing.T) {
	ctx := context.Background()
	rev := int64(1)
	now := time.Now().UTC().Add(-time.Minute)
	sub := "0191e4a0-0000-7000-8000-000000000010"
	sources := &setFilterSourceRepo{facts: map[string][]domain.NodeSource{
		hkNodeID: {{NodeLogicalID: hkNodeID, SubscriptionID: sub}},
		usNodeID: {{NodeLogicalID: usNodeID, SubscriptionID: sub}},
	}}
	obs := &observationReadRepo{latest: map[string]map[domain.ProbeKind]domain.ProbeObservation{
		hkNodeID: {domain.ProbeKindIPRisk: {Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &rev, ObservedAt: now, NetworkClass: "residential"}},
		usNodeID: {domain.ProbeKindIPRisk: {Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &rev, ObservedAt: now, NetworkClass: "datacenter"}},
	}}
	filter := &filterReadRepo{global: domain.NodeFilterSpec{Conditions: []domain.FilterCondition{
		{Field: domain.FilterFieldSourceSubscriptions, Op: domain.FilterOpIn, Values: []string{sub}},
		{Field: domain.FilterFieldNetworkClass, Op: domain.FilterOpNotIn, Values: []string{"datacenter", "unknown"}},
	}}}
	svc, _ := exportFilterFixture(t, false, filter, obs, sources)
	preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetMihomo})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if sources.calls == 0 {
		t.Fatal("source evidence was not loaded for global set filter")
	}
	if !strings.Contains(string(preview.Content), "Hong Kong 01") || strings.Contains(string(preview.Content), "United States 01") {
		t.Fatalf("preview members do not reflect source and network sets: %s", preview.Content)
	}
	published, err := previewAndPublish(ctx, svc, publication.PublishCommand{Target: domain.TargetMihomo})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if published.ContentDigest != preview.ContentDigest {
		t.Fatalf("preview and published output differ: %s != %s", preview.ContentDigest, published.ContentDigest)
	}
}

func TestDraftSetFiltersLoadEvidence(t *testing.T) {
	ctx := context.Background()
	sources := &draftSourceBatchRepo{}
	observations := &draftObservationBatchRepo{}
	svc := draftFilterService(t, nil, sources, observations)
	kind := domain.ProbeKindStreaming
	spec := &domain.NodeFilterSpec{Conditions: []domain.FilterCondition{
		{Field: domain.FilterFieldSourceSubscriptions, Op: domain.FilterOpIn, Values: []string{"0191e4a0-0000-7000-8000-000000000010"}},
		{Field: domain.FilterFieldNetworkClass, Op: domain.FilterOpNotIn, Values: []string{"unknown"}},
		{Field: domain.FilterFieldPlatformVerdict, Op: domain.FilterOpIn, ProbeKind: &kind, Platform: "netflix", Values: []string{"available", "restricted"}},
	}}
	draft := &domain.NodeGroup{ID: "draft-set", Sources: []domain.MemberSource{{ID: "set-source", GroupID: "draft-set", Kind: domain.SourceKindFilter, Operation: domain.OperationAdd, FilterSpec: spec}}}
	input, err := svc.AssembleResolveInputForPreview(ctx, "", draft)
	if err != nil {
		t.Fatalf("assemble draft: %v", err)
	}
	if sources.calls != 1 || observations.calls != 1 {
		t.Fatalf("draft evidence batches: sources=%d observations=%d, want one each", sources.calls, observations.calls)
	}
	if len(input.NodeSources["node-hk-01"]) == 0 || len(input.Groups) != 1 || input.Groups[0].Sources[0].FilterSpec == nil {
		t.Fatalf("draft or source facts missing: %+v", input)
	}
}
