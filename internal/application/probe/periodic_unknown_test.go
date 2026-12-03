package probe

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

// A future sample is retained for history but is not current health or a valid
// scheduling clock. Exercise inventory -> due -> persisted plan/item -> new
// observation with the actual SQLite readers, without performing any network I/O.
func TestPeriodicFutureObservationDoesNotStrandUnknownNode(t *testing.T) {
	ctx := context.Background()
	db := periodicTerminalDB(t)
	nodes := sqlite.NewNodeRepository(db)
	node := domain.Node{LogicalID: "node_0123456789abcdef", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, DisplayName: "controlled clock"}
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	stored, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil {
		t.Fatal(err)
	}
	node = *stored
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	// Native manual-confirmed eligibility needs no subscription payload. Keep
	// all schema/sealed-payload/FK guards intact instead of inventing a source.
	if _, err := db.ExecContext(ctx, `INSERT INTO node_source_history(id,node_logical_id,source_identity,source_label,relation_state,cause,evidence_kind,evidence_key,created_at) VALUES ('manual-clock',?,'manual','manual','verified','manual_confirmed','fixture','manual-clock',?)`, node.LogicalID, now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	eligible, err := nodes.ListAll(ctx, domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, ActiveOnly: true, ExcludeNotices: true})
	if err != nil || len(eligible) != 1 || eligible[0].LogicalID != node.LogicalID {
		t.Fatalf("fixture not eligible before due evaluation: nodes=%v err=%v", eligible, err)
	}
	runs := sqlite.NewProbeRunRepository(db)
	observations := sqlite.NewProbeObservationRepository(db)
	ledger := runs.(domain.ProbeItemRepository)
	previous := &domain.ProbeRun{ID: "future-observation", IdempotencyKey: "future-observation", ActorScope: "admin", State: domain.ProbeRunStateQueued, CreatedAt: now.Add(-10 * time.Minute), DeadlineAt: now.Add(time.Hour)}
	kinds := []domain.ProbeKind{domain.ProbeKindBaseline}
	if err := runs.(domain.ProbePlannedRunRepository).CreatePlanned(ctx, previous, []domain.Node{node}, kinds); err != nil {
		t.Fatal(err)
	}
	complete := func(run *domain.ProbeRun, obsID string, observed, attempted time.Time) {
		t.Helper()
		id := domain.ProbeItemID(run.ID, node.LogicalID, domain.ProbeKindBaseline)
		if err := ledger.TransitionItem(ctx, id, "queued", ""); err != nil {
			t.Fatal(err)
		}
		if err := ledger.TransitionItem(ctx, id, "running", ""); err != nil {
			t.Fatal(err)
		}
		obs := &domain.ProbeObservation{ID: obsID, ProbeRunID: run.ID, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ObservedAt: observed, ConnectionRevision: &node.ConnectionRevision, LatencyMS: 5, Attempt: &domain.ProbeAttemptEvidence{Executed: true, StartedAt: attempted, FinishedAt: observed, Category: "available"}}
		if err := observations.Create(ctx, obs); err != nil {
			t.Fatal(err)
		}
		if err := runs.UpdateState(ctx, run.ID, domain.ProbeRunStateSucceeded); err != nil {
			t.Fatal(err)
		}
	}
	complete(previous, "future-sample", now.Add(time.Hour), now.Add(-10*time.Minute))
	latest := func() domain.ProbeObservation {
		t.Helper()
		rows, err := observations.ListLatestByNodes(ctx, []string{node.LogicalID}, kinds)
		if err != nil {
			t.Fatal(err)
		}
		return rows[node.LogicalID][domain.ProbeKindBaseline]
	}
	before := latest()
	if health, _ := domain.EvaluateBaselineHealth(&before, node.ConnectionRevision, now, 0); health != domain.BaselineUnknown {
		t.Fatalf("future observation established current health: %s", health)
	}
	calls := 0
	var dispatchedRun string
	runner := periodicTerminalRunner(func(ctx context.Context, run *domain.ProbeRun, ids []string, gotKinds []domain.ProbeKind) error {
		calls++
		if len(ids) != 1 || ids[0] != node.LogicalID || len(gotKinds) != 1 || gotKinds[0] != domain.ProbeKindBaseline {
			t.Fatalf("wrong due plan: ids=%v kinds=%v", ids, gotKinds)
		}
		dispatchedRun = run.ID
		complete(run, "current-sample", now, now)
		return nil
	})
	schedule := domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(7200), Kinds: kinds, NextDueAt: &now, Generation: 1}
	coordinator := NewPeriodicCoordinator(newMemoryScheduleRepo(schedule), nodes, runs, runner,
		WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorObservations(observations),
		WithCoordinatorSubscriptions(sqlite.NewSubscriptionRepository(db)),
		WithCoordinatorNodeSources(sqlite.NewNodeSourceRepository(db)),
		WithCoordinatorSourceHistory(sqlite.NewNodeSourceHistoryRepository(db)))
	if err := coordinator.TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("eligible unknown node stranded by future observed_at: dispatches=%d", calls)
	}
	items, total, err := ledger.ListItems(ctx, dispatchedRun, 1, 100)
	if err != nil || total != 1 || len(items) != 1 || items[0].State != "completed" || items[0].ObservationID == nil || *items[0].ObservationID != "current-sample" || items[0].ConnectionRevision == nil || *items[0].ConnectionRevision != node.ConnectionRevision {
		t.Fatalf("due->plan->item->observation not linked: items=%+v total=%d err=%v", items, total, err)
	}
	after := latest()
	if health, _ := domain.EvaluateBaselineHealth(&after, node.ConnectionRevision, now, 0); health != domain.BaselineHealthy || after.ID != "current-sample" {
		t.Fatalf("new actual observation not consumed: health=%s obs=%+v", health, after)
	}
	// Keep the rejected-time sample: scheduling must not rewrite evidence to
	// make health look valid. The newer attempt, not old-score fallback, wins.
	old, err := observations.GetByID(ctx, "future-sample")
	if err != nil || old == nil || !old.ObservedAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("future history altered: %+v %v", old, err)
	}
	now = now.Add(time.Minute)
	if err := coordinator.TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("fix bypassed the configured interval after a valid result")
	}
	fk, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer fk.Close()
	if fk.Next() {
		t.Fatal("fixture violated a foreign key")
	}
	if err := fk.Err(); err != nil {
		t.Fatal(err)
	}
}

// Mirror the actual production reason: a revision mismatch makes health unknown,
// but an explicitly disabled source policy must still prevent automatic probing.
func TestPeriodicUnknownRevisionDoesNotOverrideDisabledSourcePolicy(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	node := domain.Node{LogicalID: "node_0123456789abcdef", Active: true, ConnectionRevision: 2}
	oldRevision := int64(1)
	obs := domain.ProbeObservation{NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictError, ObservedAt: now.Add(-24 * time.Hour), ConnectionRevision: &oldRevision, Attempt: &domain.ProbeAttemptEvidence{Executed: true, Category: "fail", Reason: "outbound_dial_failed"}}
	if health, _ := domain.EvaluateBaselineHealth(&obs, node.ConnectionRevision, now, 0); health != domain.BaselineUnknown {
		t.Fatal("old connection was treated as current")
	}
	observations := newMemoryObsRepo()
	observations.SetObservation(node.LogicalID, domain.ProbeKindBaseline, obs)
	subscriptions := &memorySubRepo{items: map[string]domain.Subscription{"current-source": {ID: "current-source", Enabled: true, Config: domain.SubscriptionConfig{ProbePolicy: &domain.SubscriptionProbePolicy{Mode: domain.ProbePolicyModeDisabled}}}}}
	sources := &memoryNodeSourceRepo{sources: map[string][]domain.NodeSource{node.LogicalID: {{SubscriptionID: "current-source", NodeLogicalID: node.LogicalID}}}}
	runner := &mockRunner{}
	schedule := domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(7200), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, NextDueAt: &now, Generation: 1}
	coordinator := NewPeriodicCoordinator(newMemoryScheduleRepo(schedule), &memoryNodeRepo{nodes: []domain.Node{node}}, &memoryRuns{items: map[string]domain.ProbeRun{}}, runner,
		WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorObservations(observations), WithCoordinatorSubscriptions(subscriptions), WithCoordinatorNodeSources(sources))
	if err := coordinator.TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if len(runner.executedRuns) != 0 {
		t.Fatal("unknown health bypassed explicitly disabled automatic policy")
	}
	// Once policy is explicitly enabled, the same unknown current connection
	// is due regardless of the old connection's result; no global force-retest.
	sub := subscriptions.items["current-source"]
	sub.Config.ProbePolicy.Mode = domain.ProbePolicyModeInherit
	subscriptions.items["current-source"] = sub
	now = now.Add(time.Minute)
	if err := coordinator.TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if len(runner.executedRuns) != 1 {
		t.Fatal("enabled due revision did not enter the runner")
	}
}
