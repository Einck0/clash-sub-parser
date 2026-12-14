package sqlite_test

import (
	"context"
	"errors"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/resolver"
)

func TestFactsSourcesIgnoreObsoleteFiltersAndFreezeRevision(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	policies := sqlite.NewPolicyRepository(db)
	filters := sqlite.NewNodeFilterRepository(db)
	revisions := sqlite.NewRevisionRepository(db)
	group := &domain.NodeGroup{ID: domain.MustNewUUIDv7(), Name: "Region", GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true}
	if err := policies.CreateGroup(ctx, group); err != nil {
		t.Fatal(err)
	}
	// The current legacy-shaped write port translates into sources, not the
	// obsolete group_node_filters table.
	if err := filters.SetGroupFilter(ctx, &domain.GroupNodeFilter{GroupID: group.ID, Spec: domain.NodeFilterSpec{
		Conditions: []domain.FilterCondition{{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpContains, Value: "HK"}},
	}}); err != nil {
		t.Fatal(err)
	}
	frozen := &domain.ConfigurationRevision{ID: domain.MustNewUUIDv7(), State: domain.RevisionStateDraft, CreatedAt: domain.NowUTC()}
	if err := revisions.Create(ctx, frozen); err != nil {
		t.Fatal(err)
	}
	if err := filters.SetGroupFilter(ctx, &domain.GroupNodeFilter{GroupID: group.ID, Spec: domain.NodeFilterSpec{
		Conditions: []domain.FilterCondition{{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpContains, Value: "US"}},
	}}); err != nil {
		t.Fatal(err)
	}
	active := &domain.ConfigurationRevision{ID: domain.MustNewUUIDv7(), State: domain.RevisionStateDraft, CreatedAt: domain.NowUTC()}
	if err := revisions.CreateActive(ctx, active); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO group_node_filters(group_id,filter_spec,updated_at) VALUES (?, '{broken', '2026-12-14T00:00:00Z')`, group.ID); err != nil {
		t.Fatal(err)
	}
	loader := sqlite.NewConsistentFactsLoader(db)
	for _, tc := range []struct{ revision, want string }{{frozen.ID, "HK"}, {active.ID, "US"}} {
		facts, err := loader.LoadConsistentFacts(ctx, tc.revision, domain.TargetMihomo, domain.NowUTC())
		if err != nil {
			t.Fatal(err)
		}
		if len(facts.GroupFilters) != 0 || len(facts.Groups) != 1 || len(facts.Groups[0].Sources) != 1 {
			t.Fatalf("expected source-only graph, got %+v", facts)
		}
		source := facts.Groups[0].Sources[0]
		if source.FilterSpec == nil || len(source.FilterSpec.Conditions) != 1 || source.FilterSpec.Conditions[0].Value != tc.want {
			t.Fatalf("revision %s lost its source filter: %+v", tc.revision, source)
		}
		snapshot, err := resolver.New().Resolve(ctx, resolver.ResolveInput{
			Groups: facts.Groups, GroupSources: facts.GroupSources,
			Nodes: []domain.Node{
				{LogicalID: "node_0123456789abcdef", DisplayName: "HK", Protocol: domain.ProtocolSS, Active: true},
				{LogicalID: "node_fedcba9876543210", DisplayName: "US", Protocol: domain.ProtocolSS, Active: true},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Groups) != 1 || len(snapshot.Groups[0].Members) != 1 || snapshot.Groups[0].Members[0].DisplayName != tc.want {
			t.Fatalf("revision %s resolved the wrong filter: %+v", tc.revision, snapshot.Groups)
		}
	}
	// Unlike dead rows, a damaged authoritative source must still fail closed.
	if _, err := db.ExecContext(ctx, `UPDATE policy_group_sources SET filter_spec_json='{broken' WHERE group_id=?`, group.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := loader.LoadConsistentFacts(ctx, active.ID, domain.TargetMihomo, domain.NowUTC()); err == nil {
		t.Fatal("corrupt authoritative source was ignored")
	}
	if _, err := loader.LoadConsistentFacts(ctx, frozen.ID, domain.TargetMihomo, domain.NowUTC()); err != nil {
		t.Fatalf("frozen source graph read today's damaged source: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM policy_revision_snapshots WHERE revision_id=?`, frozen.ID); err != nil {
		t.Fatal(err)
	}
	_, err := loader.LoadConsistentFacts(ctx, frozen.ID, domain.TargetMihomo, domain.NowUTC())
	var de *domain.DomainError
	if !errors.As(err, &de) || de.Code != "revision_snapshot_unavailable" {
		t.Fatalf("missing historical sources fell back to the current graph: %v", err)
	}
}
