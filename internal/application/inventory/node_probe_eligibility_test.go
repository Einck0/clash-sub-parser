package inventory_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
)

type eligibilityNodeRepository struct {
	domain.NodeRepository
	filters []domain.NodeFilter
	err     error
}

func (r *eligibilityNodeRepository) ListAll(ctx context.Context, filter domain.NodeFilter) ([]domain.Node, error) {
	r.filters = append(r.filters, filter)
	if r.err != nil {
		return nil, r.err
	}
	return r.NodeRepository.ListAll(ctx, filter)
}

func TestProbeEligibilityBatchIsPageScopedAndReadOnly(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	fixtures := []domain.Node{}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		fixtures = append(fixtures, domain.Node{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.10", Port: 8388, Active: true})
	}
	if err := nodes.UpsertBatch(ctx, fixtures); err != nil {
		t.Fatal(err)
	}
	recording := &eligibilityNodeRepository{NodeRepository: nodes}
	svc := inventory.NewService(db, subs, fetches, recording, sources, nil)
	changes := func() int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, "SELECT total_changes()").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := changes()
	views, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{
		Scope: domain.NodeScopeAllAssets, Pagination: domain.Pagination{Page: 2, PageSize: 2}, SortBy: "display_name", SortOrder: "asc",
	})
	if err != nil || len(views) != 2 || total != 5 {
		t.Fatalf("page: views=%+v total=%d err=%v", views, total, err)
	}
	assertBatch := func(index int, ids []string) {
		t.Helper()
		if len(recording.filters) != index+1 {
			t.Fatalf("expected one canonical query per nonempty read, got %+v", recording.filters)
		}
		want := domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, ActiveOnly: true, LogicalIDs: ids, ExcludeNotices: true}
		if !reflect.DeepEqual(recording.filters[index], want) {
			t.Fatalf("canonical query: got %+v want %+v", recording.filters[index], want)
		}
	}
	assertBatch(0, []string{"c", "d"})
	for _, view := range views {
		if view.ProbeEligibility != (inventory.NodeProbeEligibility{Reason: "out_of_inventory"}) {
			t.Fatalf("unconfirmed orphan became eligible: %+v", view)
		}
	}
	detail, err := svc.GetNodeDetail(ctx, "a")
	if err != nil || detail == nil || detail.ToNodeView().ProbeEligibility.Reason != "out_of_inventory" {
		t.Fatalf("detail: %+v err=%v", detail, err)
	}
	assertBatch(1, []string{"a"})
	views, total, err = svc.ListNodesReadModel(ctx, domain.NodeFilter{Scope: domain.NodeScopeAllAssets, Pagination: domain.Pagination{Page: 4, PageSize: 2}})
	if err != nil || len(views) != 0 || total != 5 || len(recording.filters) != 2 {
		t.Fatalf("empty page must not query eligibility: views=%v total=%d filters=%v err=%v", views, total, recording.filters, err)
	}
	if after := changes(); after != before {
		t.Fatalf("eligibility reads wrote data: before=%d after=%d", before, after)
	}
}

func TestProbeEligibilityReadFailureReturnsNoPartialViews(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: "eligibility-error", DisplayName: "Error", Protocol: domain.ProtocolSS, Server: "192.0.2.11", Port: 8388, Active: true}}); err != nil {
		t.Fatal(err)
	}
	recording := &eligibilityNodeRepository{NodeRepository: nodes, err: errors.New("synthetic canonical query failure")}
	svc := inventory.NewService(db, subs, fetches, recording, sources, nil)
	views, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Scope: domain.NodeScopeAllAssets})
	assertNodeEvidenceUnavailable(t, err)
	if views != nil || total != 0 {
		t.Fatalf("failed eligibility read returned a page: %+v %d", views, total)
	}
	detail, err := svc.GetNodeDetail(ctx, "eligibility-error")
	assertNodeEvidenceUnavailable(t, err)
	if detail != nil {
		t.Fatalf("failed eligibility read returned detail: %+v", detail)
	}
}
