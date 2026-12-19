package publication_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/application/proxychain"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
)

// Nil repositories are intentional tripwires: these real consumer methods must
// use only the input supplied by the publication preview snapshot provider.
func TestPolicyPreviewUsesSavedMetadataAndDraftEvidenceFromOneFactsLoad(t *testing.T) {
	ctx := context.Background()
	facts := contractFacts()
	revision := int64(4)
	for i := range facts.Nodes {
		facts.Nodes[i].ConnectionRevision = revision
	}
	obs := facts.LatestObservations["node-hk-01"][domain.ProbeKindBaseline]
	obs.ConnectionRevision = &revision
	obs.ObservedAt = facts.AsOf
	facts.LatestObservations["node-hk-01"][domain.ProbeKindBaseline] = obs
	groupID := domain.MustNewUUIDv7()
	saved := domain.NodeGroup{ID: groupID, Name: "Saved in snapshot A", GroupType: domain.GroupTypeSelect, Revision: 7, Sources: []domain.MemberSource{{ID: "saved-regex", GroupID: groupID, Kind: domain.SourceKindRegex, Operation: domain.OperationAdd, Pattern: ptr(".*")}}}
	facts.Groups = []domain.NodeGroup{saved}
	facts.GroupSources = map[string][]domain.MemberSource{groupID: saved.Sources}
	originalSources := append([]domain.MemberSource(nil), saved.Sources...)
	loader := &contractFactsLoader{facts: facts}
	publisher := publication.NewService(nil, nil, publication.WithConsistentFactsLoader(loader))
	consumer := policy.NewService(nil, nil, nil, nil)
	consumer.SetInputProvider(publisher.AssembleResolveInputForPreview)
	// These dependencies are new in the unsaved draft, absent in the saved graph.
	sourceID := domain.MustNewUUIDv7()
	facts.NodeSources["node-hk-01"] = []domain.NodeSource{{NodeLogicalID: "node-hk-01", SubscriptionID: sourceID}}
	combined := draftSourceFilter()
	combined.Conditions[0].Value = sourceID
	combined.Conditions = append(combined.Conditions, draftProbeFilter().Conditions...)
	sources := []domain.MemberSource{{Kind: domain.SourceKindFilter, Operation: domain.OperationAdd, FilterSpec: combined}}
	expected := int64(7)
	result, err := consumer.PreviewGroup(ctx, policy.PreviewGroupCommand{GroupID: &groupID, ExpectedRevision: &expected, Sources: sources})
	if err != nil {
		t.Fatal(err)
	}
	if loader.previewCalls != 1 || loader.liveCalls != 0 {
		t.Fatalf("preview loads: preview=%d live=%d", loader.previewCalls, loader.liveCalls)
	}
	if result.Revision != 7 || result.MemberCount != 1 || result.NodeCount != 1 || result.Members[0].NodeLogicalID == nil || *result.Members[0].NodeLogicalID != "node-hk-01" {
		t.Fatalf("draft did not consume same-snapshot source and probe evidence: %+v", result)
	}
	if !reflect.DeepEqual(facts.GroupSources[groupID], originalSources) || !reflect.DeepEqual(facts.Groups[0], saved) || sources[0].Position != 0 {
		t.Fatal("preview changed saved graph or caller draft")
	}
	// Omitted means the saved sources of that same snapshot; explicit [] clears it.
	restored, err := consumer.PreviewGroup(ctx, policy.PreviewGroupCommand{GroupID: &groupID})
	if err != nil || restored.MemberCount != len(facts.Nodes) {
		t.Fatalf("omitted saved pipeline: %+v %v", restored, err)
	}
	cleared, err := consumer.PreviewGroup(ctx, policy.PreviewGroupCommand{GroupID: &groupID, Sources: []domain.MemberSource{}})
	if err != nil || cleared.MemberCount != 0 {
		t.Fatalf("explicit empty pipeline: %+v %v", cleared, err)
	}
	wrong := int64(6)
	_, err = consumer.PreviewGroup(ctx, policy.PreviewGroupCommand{GroupID: &groupID, ExpectedRevision: &wrong})
	var de *domain.DomainError
	if !errors.As(err, &de) || de.Code != "revision_conflict" || de.CurrentRevision == nil || *de.CurrentRevision != 7 {
		t.Fatalf("revision not checked against snapshot: %v", err)
	}
	if loader.previewCalls != 4 {
		t.Fatalf("expected one load per request, got %d", loader.previewCalls)
	}
}

func TestChainPreviewUsesSnapshotBindingsVersionAndEnabledTargetsWithoutRepositories(t *testing.T) {
	ctx := context.Background()
	facts := contractFacts()
	selected := make([]domain.Node, 0, 2)
	for _, node := range facts.Nodes {
		if node.LogicalID == "node-hk-01" || node.LogicalID == "node-us-01" {
			selected = append(selected, node)
		}
	}
	facts.Nodes = selected
	sourceID := domain.MustNewUUIDv7()
	facts.NodeSources["node-hk-01"] = []domain.NodeSource{{NodeLogicalID: "node-hk-01", SubscriptionID: sourceID}}
	facts.EnabledSubscriptionIDs = map[string]bool{sourceID: true, "source-disabled": false}
	loader := &contractFactsLoader{facts: facts}
	publisher := publication.NewService(nil, nil, publication.WithConsistentFactsLoader(loader))
	consumer := proxychain.NewService(nil, nil, nil, nil)
	consumer.SetInputProvider(func(ctx context.Context) (*resolver.ResolveInput, error) {
		return publisher.AssembleResolveInput(ctx, "")
	})
	candidate := domain.ProxyChainBinding{TargetType: domain.ProxyChainTargetSubscription, TargetID: sourceID, DialerType: domain.ProxyChainDialerNode, DialerID: "node-us-01", Enabled: true, SortOrder: 1}
	emptyVersion := domain.ProxyChainConfigVersion(nil)
	result, err := consumer.Preview(ctx, proxychain.PreviewCommand{Binding: candidate, ConfigVersion: emptyVersion})
	if err != nil {
		t.Fatal(err)
	}
	if result.Version != emptyVersion || len(result.Effects) != 1 || result.Effects[0].ChainCount != 1 {
		t.Fatalf("first unsaved subscription binding lacked snapshot evidence: %+v", result)
	}
	matched := false
	for _, node := range result.Nodes {
		if node.LogicalID == "node-hk-01" && node.DialerProxy == "United States 01" {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("expected actual chain algorithm to use snapshot source member: %+v", result.Nodes)
	}
	if len(facts.ProxyChainBindings) != 0 || !facts.EnabledSubscriptionIDs[sourceID] {
		t.Fatal("preview mutated saved facts")
	}
	if loader.previewCalls != 1 || loader.liveCalls != 0 {
		t.Fatal("chain preview did not use one complete snapshot")
	}
	// Membership alone cannot prove enabledness; reject even with source evidence.
	facts.EnabledSubscriptionIDs[sourceID] = false
	_, err = consumer.Preview(ctx, proxychain.PreviewCommand{Binding: candidate, ConfigVersion: emptyVersion})
	var de *domain.DomainError
	if !errors.As(err, &de) || de.Code != "chain_reference_missing" {
		t.Fatalf("disabled snapshot subscription accepted: %v", err)
	}
	delete(facts.EnabledSubscriptionIDs, sourceID)
	_, err = consumer.Preview(ctx, proxychain.PreviewCommand{Binding: candidate, ConfigVersion: emptyVersion})
	if !errors.As(err, &de) || de.Code != "chain_reference_missing" {
		t.Fatalf("absent snapshot subscription accepted: %v", err)
	}
	candidate.Enabled = false
	if _, err = consumer.Preview(ctx, proxychain.PreviewCommand{Binding: candidate, ConfigVersion: emptyVersion}); err != nil {
		t.Fatalf("disabled missing binding must remain previewable: %v", err)
	}
	// A later saved binding changes the input version. It cannot be hidden by an
	// independently read empty repository/configuration.
	saved := candidate
	saved.ID = "saved-disabled"
	facts.ProxyChainBindings = []domain.ProxyChainBinding{saved}
	_, err = consumer.Preview(ctx, proxychain.PreviewCommand{Binding: candidate, ConfigVersion: emptyVersion})
	if !errors.As(err, &de) || de.Code != "proxy_chain_conflict" {
		t.Fatalf("stale input version accepted: %v", err)
	}
	currentVersion := domain.ProxyChainConfigVersion(facts.ProxyChainBindings)
	candidate.ID = saved.ID
	if _, err = consumer.Preview(ctx, proxychain.PreviewCommand{Binding: candidate, ConfigVersion: currentVersion}); err != nil {
		t.Fatal(err)
	}
	if len(facts.ProxyChainBindings) != 1 || facts.ProxyChainBindings[0] != saved {
		t.Fatal("candidate overlay changed saved bindings")
	}
	if loader.previewCalls != 6 || loader.liveCalls != 0 {
		t.Fatalf("expected six independent one-snapshot previews, got %d/%d", loader.previewCalls, loader.liveCalls)
	}
}
