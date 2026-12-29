package inventory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

type mutateAfterNodeSelection struct {
	domain.NodeRepository
	after func()
}

func (r *mutateAfterNodeSelection) ListReadModel(ctx context.Context, filter domain.NodeFilter) ([]domain.NodeReadModel, int, error) {
	models, total, err := r.NodeRepository.ListReadModel(ctx, filter)
	if err == nil && r.after != nil {
		r.after()
		r.after = nil
	}
	return models, total, err
}

func TestSortedNodePageRejectsChangedSelectedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, sortBy string
		kind         domain.ProbeKind
	}{
		{name: "latency", sortBy: "latency_ms", kind: domain.ProbeKindBaseline},
		{name: "speed", sortBy: "speed_kib_s", kind: domain.ProbeKindSpeed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, subscriptions, fetches, nodes, sources := setupTestEnv(t)
			base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			asOf := base.Add(time.Second)
			if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: "sort-change", DisplayName: "Sort change", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
				t.Fatal(err)
			}
			node, err := nodes.GetByLogicalID(ctx, "sort-change")
			if err != nil {
				t.Fatal(err)
			}
			runs := sqlite.NewProbeRunRepository(db)
			if err := runs.Create(ctx, &domain.ProbeRun{ID: "sort-selected-run", IdempotencyKey: "sort-selected-run", State: domain.ProbeRunStateSucceeded, DeadlineAt: asOf}); err != nil {
				t.Fatal(err)
			}
			observations := sqlite.NewProbeObservationRepository(db)
			throughput := 25.0
			if err := observations.Create(ctx, &domain.ProbeObservation{ID: "a-sort-selected-evidence", ProbeRunID: "sort-selected-run", NodeLogicalID: node.LogicalID, Kind: tc.kind, Verdict: domain.VerdictAvailable, ConnectionRevision: &node.ConnectionRevision, ObservedAt: base, LatencyMS: 25, Throughput: &throughput}); err != nil {
				t.Fatal(err)
			}
			selected := &mutateAfterNodeSelection{NodeRepository: nodes, after: func() {
				if err := runs.Create(ctx, &domain.ProbeRun{ID: "sort-new-failure-run", IdempotencyKey: "sort-new-failure-run", State: domain.ProbeRunStateSucceeded, DeadlineAt: asOf}); err != nil {
					t.Fatalf("create concurrent probe run: %v", err)
				}
				if err := observations.Create(ctx, &domain.ProbeObservation{ID: "z-sort-new-failure", ProbeRunID: "sort-new-failure-run", NodeLogicalID: node.LogicalID, Kind: tc.kind, Verdict: domain.VerdictError, ConnectionRevision: &node.ConnectionRevision, ObservedAt: base}); err != nil {
					t.Fatalf("insert concurrent evidence: %v", err)
				}
			}}
			svc := inventory.NewService(db, subscriptions, fetches, selected, sources, nil,
				inventory.WithProbeObservationRepository(observations), inventory.WithClock(func() time.Time { return asOf }))
			views, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Scope: domain.NodeScopeAllAssets, SortBy: tc.sortBy, SortOrder: "asc", Now: &asOf, Pagination: domain.Pagination{Page: 1, PageSize: 1}})
			var domainErr *domain.DomainError
			if !errors.As(err, &domainErr) || domainErr.Code != "node_sort_evidence_changed" {
				t.Fatalf("want node_sort_evidence_changed, got views=%+v total=%d err=%v", views, total, err)
			}
			if views != nil || total != 0 {
				t.Fatalf("changed sort evidence returned partial/stale page: views=%+v total=%d", views, total)
			}
		})
	}
}
