package sqlite_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestProbeFilteredItemsUseExactObservationAndRetainMixedPlatformVerdicts(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	nodes := sqlite.NewNodeRepository(db)
	targets := []domain.Node{{LogicalID: "node-a", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}, {LogicalID: "node-b", Protocol: domain.ProtocolSS, Server: "192.0.2.2", Port: 8388, Active: true}}
	if err := nodes.UpsertBatch(ctx, targets); err != nil {
		t.Fatal(err)
	}
	for i := range targets {
		node, err := nodes.GetByLogicalID(ctx, targets[i].LogicalID)
		if err != nil {
			t.Fatal(err)
		}
		targets[i] = *node
	}
	runs := sqlite.NewProbeRunRepository(db)
	run := &domain.ProbeRun{ID: "mixed-platform-run", IdempotencyKey: "mixed-platform-run", ActorScope: "test", State: domain.ProbeRunStateRunning, DeadlineAt: time.Now().Add(time.Minute)}
	if err := runs.(domain.ProbePlannedRunRepository).CreatePlanned(ctx, run, targets, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindAI}); err != nil {
		t.Fatal(err)
	}
	ledger := runs.(domain.ProbeItemRepository)
	id := domain.ProbeItemID(run.ID, "node-a", domain.ProbeKindAI)
	for _, state := range []string{"queued", "running"} {
		if err := ledger.TransitionItem(ctx, id, state, ""); err != nil {
			t.Fatal(err)
		}
	}
	revision := targets[0].ConnectionRevision
	observation := &domain.ProbeObservation{ID: "exact-platform-evidence", ProbeRunID: run.ID, NodeLogicalID: "node-a", Kind: domain.ProbeKindAI, Verdict: domain.VerdictAvailable, ConnectionRevision: &revision, ObservedAt: time.Now().UTC(), Attempt: &domain.ProbeAttemptEvidence{Executed: true, Reason: "contract_matched"}, Platforms: map[string]domain.PlatformCapability{"openai": {Verdict: domain.VerdictAvailable, Reason: "contract_matched"}, "claude": {Verdict: domain.VerdictRestricted, Reason: "access_restricted"}}}
	if err := sqlite.NewProbeObservationRepository(db).Create(ctx, observation); err != nil {
		t.Fatal(err)
	}
	if err := runs.(domain.ProbeRunOutcomeRepository).UpdateOutcome(ctx, run.ID, domain.ProbeRunStateFailed, "execution_failed"); err != nil {
		t.Fatal(err)
	}
	filtered := runs.(domain.ProbeFilteredItemRepository)
	items, total, err := filtered.ListItemsForNodes(ctx, run.ID, []string{"node-a"}, 1, 1)
	if err != nil || total != 2 || len(items) != 1 || items[0].NodeLogicalID != "node-a" {
		t.Fatalf("filtered page=%+v total=%d %v", items, total, err)
	}
	items, total, err = filtered.ListItemsForNodes(ctx, run.ID, []string{"node-a"}, 2, 1)
	if err != nil || total != 2 || len(items) != 1 {
		t.Fatalf("second page=%+v total=%d %v", items, total, err)
	}
	item := items[0]
	if item.ID != id || item.State != "completed" || item.ObservationID == nil || *item.ObservationID != observation.ID || item.ObservationReason != "contract_matched" || item.Platforms["openai"].Verdict != domain.VerdictAvailable || item.Platforms["claude"].Verdict != domain.VerdictRestricted {
		t.Fatalf("run failure or aggregate verdict erased item/platform scope: %+v", item)
	}
	items, total, err = filtered.ListItemsForNodes(ctx, run.ID, []string{"absent"}, 1, 100)
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("empty target filter fell back to fleet: %+v total=%d %v", items, total, err)
	}
}
