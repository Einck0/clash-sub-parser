package probe

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

type periodicTerminalRunner func(context.Context, *domain.ProbeRun, []string, []domain.ProbeKind) error

func (f periodicTerminalRunner) Run(ctx context.Context, run *domain.ProbeRun, nodes []string, kinds []domain.ProbeKind) error {
	return f(ctx, run, nodes, kinds)
}

func periodicTerminalDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(sqlite.DefaultConfig(filepath.Join(t.TempDir(), "periodic.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := sqlite.NewMigrationRunner(db, migrations.FS).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db
}

func seedSkippedPeriodicRun(t *testing.T, db *sql.DB, node domain.Node, id string, finished time.Time) {
	t.Helper()
	ctx := context.Background()
	runs := sqlite.NewProbeRunRepository(db)
	run := &domain.ProbeRun{ID: id, IdempotencyKey: id, ActorScope: "system:periodic-probe", State: domain.ProbeRunStateQueued, CreatedAt: finished, DeadlineAt: finished.Add(time.Hour)}
	if err := runs.(domain.ProbePlannedRunRepository).CreatePlanned(ctx, run, []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline}); err != nil {
		t.Fatal(err)
	}
	if err := runs.UpdateState(ctx, run.ID, domain.ProbeRunStateSucceeded); err != nil {
		t.Fatal(err)
	}
	stamp := finished.Format(time.RFC3339Nano)
	if _, err := db.ExecContext(ctx, `UPDATE probe_run_items SET finished_at=?,updated_at=? WHERE run_id=?`, stamp, stamp, run.ID); err != nil {
		t.Fatal(err)
	}
}

// Real plans and terminal ledger writes, deliberately without an observation.
// A one-node quota rotates complete fresh-baseline + downstream work units,
// rather than taking a partial kind from a node or starving the next node.
func TestPeriodicTerminalWithoutObservationRotatesQuotaAndExpires(t *testing.T) {
	ctx := context.Background()
	db := periodicTerminalDB(t)
	runs := sqlite.NewProbeRunRepository(db)
	ledger := runs.(domain.ProbeItemRepository)
	start := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	now := start
	schedule := domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(120), Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk, domain.ProbeKindStreaming}, NextDueAt: &now, Generation: 1}
	schedules := newMemoryScheduleRepo(schedule)
	nodes := &memoryNodeRepo{nodes: []domain.Node{{LogicalID: "node-a", Active: true, ConnectionRevision: 1}, {LogicalID: "node-b", Active: true, ConnectionRevision: 1}}}
	var dispatched []string
	wantKinds := []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindIPRisk, domain.ProbeKindStreaming}
	runner := periodicTerminalRunner(func(ctx context.Context, run *domain.ProbeRun, ids []string, kinds []domain.ProbeKind) error {
		if len(ids) != 1 || !reflect.DeepEqual(kinds, wantKinds) {
			t.Fatalf("quota/targets changed: nodes=%v kinds=%v", ids, kinds)
		}
		dispatched = append(dispatched, ids[0])
		for _, kind := range kinds {
			if err := ledger.TransitionItem(ctx, domain.ProbeItemID(run.ID, ids[0], kind), "skipped", "provider_not_ready"); err != nil {
				return err
			}
		}
		if err := runs.UpdateState(ctx, run.ID, domain.ProbeRunStateSucceeded); err != nil {
			return err
		}
		// The repository clock is wall time; normalize only fixture timestamps
		// to the coordinator's controlled clock, not states or observations.
		_, err := db.ExecContext(ctx, `UPDATE probe_run_items SET finished_at=?,updated_at=? WHERE run_id=?`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), run.ID)
		return err
	})
	coordinator := NewPeriodicCoordinator(schedules, nodes, runs, runner, WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorSweepQuota(len(wantKinds)), WithCoordinatorObservations(sqlite.NewProbeObservationRepository(db)))
	for tick := 0; tick < 3; tick++ {
		now = start.Add(time.Duration(tick) * time.Minute)
		if err := coordinator.TriggerWindow(); err != nil {
			t.Fatalf("tick %d: %v", tick, err)
		}
	}
	want := []string{"node-a", "node-b", "node-a"}
	if !reflect.DeepEqual(dispatched, want) {
		t.Fatalf("dispatch=%v want=%v", dispatched, want)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_observations`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("terminal activity fabricated observations: count=%d err=%v", count, err)
	}
	items, err := runs.(domain.ProbePeriodicItemRepository).ListLatestPeriodicItems(ctx, nodes.nodes, schedule.Kinds, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range nodes.nodes {
		if len(items[node.LogicalID]) != 2 || items[node.LogicalID][domain.ProbeKindIPRisk].State != "skipped" || items[node.LogicalID][domain.ProbeKindStreaming].State != "skipped" {
			t.Fatalf("persisted terminal activity=%+v err=%v", items, err)
		}
	}
	// Manual admission does not consult the automatic terminal throttle and
	// must not postpone the automatic schedule.
	before, _ := schedules.Get(ctx)
	now = now.Add(time.Second)
	if err := coordinator.TriggerImmediate(ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := schedules.Get(ctx)
	if len(dispatched) != 4 || dispatched[3] != "node-a" || !before.NextDueAt.Equal(*after.NextDueAt) {
		t.Fatalf("manual blocked or postponed automatic sweep: dispatch=%v before=%v after=%v", dispatched, before.NextDueAt, after.NextDueAt)
	}
}

func TestPeriodicTerminalCombinesCurrentActivityAndFailureCooldown(t *testing.T) {
	const interval = 2 * time.Minute
	for _, tc := range []struct {
		name           string
		itemAge        time.Duration
		itemRevision   int64
		observationAge time.Duration
		obsRevision    int64
		verdict        domain.ProbeVerdict
		zeroObservedAt bool
		wantDue        bool
	}{
		{name: "first dispatch", wantDue: true},
		{name: "future success cannot delay due work", observationAge: -time.Hour, obsRevision: 1, verdict: domain.VerdictAvailable, wantDue: true},
		{name: "future failure cannot start cooldown", observationAge: -time.Hour, obsRevision: 1, verdict: domain.VerdictError, wantDue: true},
		{name: "future unknown cannot start cooldown", observationAge: -time.Hour, obsRevision: 1, verdict: domain.VerdictUnknown, wantDue: true},
		{name: "valid terminal still delays future observation", itemAge: time.Minute, itemRevision: 1, observationAge: -time.Hour, obsRevision: 1, verdict: domain.VerdictError},
		{name: "future terminal and observation cannot delay", itemAge: -time.Hour, itemRevision: 1, observationAge: -time.Hour, obsRevision: 1, verdict: domain.VerdictAvailable, wantDue: true},
		{name: "zero observation time is not activity", zeroObservedAt: true, obsRevision: 1, verdict: domain.VerdictError, wantDue: true},
		{name: "terminal only", itemAge: time.Minute, itemRevision: 1},
		{name: "exact interval", itemAge: interval, itemRevision: 1, wantDue: true},
		{name: "new terminal overrides old observation", itemAge: time.Minute, itemRevision: 1, observationAge: time.Hour, obsRevision: 1, verdict: domain.VerdictAvailable},
		{name: "new observation overrides old terminal", itemAge: time.Hour, itemRevision: 1, observationAge: time.Minute, obsRevision: 1, verdict: domain.VerdictAvailable},
		{name: "old connection terminal", itemAge: time.Minute, itemRevision: 2, wantDue: true},
		{name: "unknown terminal cannot delay known connection", itemAge: time.Minute, wantDue: true},
		{name: "old failure cannot cool down new connection", itemAge: time.Hour, itemRevision: 2, observationAge: time.Second, obsRevision: 2, verdict: domain.VerdictError, wantDue: true},
		{name: "current terminal overrides old connection observation", itemAge: time.Minute, itemRevision: 1, observationAge: time.Second, obsRevision: 2, verdict: domain.VerdictError},
		{name: "real failure cooldown outlasts interval", itemAge: interval, itemRevision: 1, observationAge: 3 * time.Minute, obsRevision: 1, verdict: domain.VerdictError},
		{name: "unknown verdict cooldown", observationAge: 3 * time.Minute, obsRevision: 1, verdict: domain.VerdictUnknown},
		{name: "cooldown expires exactly", itemAge: interval, itemRevision: 1, observationAge: 5 * time.Minute, obsRevision: 1, verdict: domain.VerdictError, wantDue: true},
		{name: "recent terminal outlasts old failure cooldown", itemAge: time.Minute, itemRevision: 1, observationAge: 5 * time.Minute, obsRevision: 1, verdict: domain.VerdictError},
		{name: "ordinary successful observation", observationAge: time.Minute, obsRevision: 1, verdict: domain.VerdictAvailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := periodicTerminalDB(t)
			runs := sqlite.NewProbeRunRepository(db)
			now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
			node := domain.Node{LogicalID: "node", Active: true, ConnectionRevision: 1}
			if tc.itemAge != 0 {
				historical := node
				historical.ConnectionRevision = tc.itemRevision
				seedSkippedPeriodicRun(t, db, historical, "previous", now.Add(-tc.itemAge))
			}
			observations := newMemoryObsRepo()
			if tc.observationAge != 0 || tc.zeroObservedAt {
				observedAt := now.Add(-tc.observationAge)
				if tc.zeroObservedAt {
					observedAt = time.Time{}
				}
				observations.SetObservation(node.LogicalID, domain.ProbeKindBaseline, domain.ProbeObservation{NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: tc.verdict, ObservedAt: observedAt, ConnectionRevision: &tc.obsRevision})
			}
			schedule := domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(int(interval / time.Second)), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, NextDueAt: &now, Generation: 1}
			runner := &mockRunner{}
			coordinator := NewPeriodicCoordinator(newMemoryScheduleRepo(schedule), &memoryNodeRepo{nodes: []domain.Node{node}}, runs, runner, WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorObservations(observations))
			if err := coordinator.TriggerWindow(); err != nil {
				t.Fatal(err)
			}
			if got := len(runner.executedRuns) == 1; got != tc.wantDue {
				t.Fatalf("due=%t want=%t (runs=%v)", got, tc.wantDue, runner.executedRuns)
			}
		})
	}
}

func TestPeriodicTerminalDoesNotRegainFirstDispatchPriority(t *testing.T) {
	for _, tc := range []struct {
		name       string
		secondSeen bool
	}{
		{name: "genuinely unobserved kind first"},
		{name: "oldest terminal activity first", secondSeen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := periodicTerminalDB(t)
			now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
			nodes := []domain.Node{{LogicalID: "a-recently-tried", Active: true, ConnectionRevision: 1}, {LogicalID: "z-next", Active: true, ConnectionRevision: 1}}
			seedSkippedPeriodicRun(t, db, nodes[0], "recent", now.Add(-3*time.Minute))
			if tc.secondSeen {
				seedSkippedPeriodicRun(t, db, nodes[1], "older", now.Add(-4*time.Minute))
			}
			schedule := domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(120), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, NextDueAt: &now, Generation: 1}
			runner := &mockRunner{}
			coordinator := NewPeriodicCoordinator(newMemoryScheduleRepo(schedule), &memoryNodeRepo{nodes: nodes}, sqlite.NewProbeRunRepository(db), runner, WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorSweepQuota(1))
			if err := coordinator.TriggerWindow(); err != nil {
				t.Fatal(err)
			}
			if len(runner.executedRuns) != 1 || !reflect.DeepEqual(runner.executedNodeIDs[runner.executedRuns[0].ID], []string{"z-next"}) {
				t.Fatalf("terminal item regained first-dispatch priority: runs=%v targets=%v", runner.executedRuns, runner.executedNodeIDs)
			}
		})
	}
}

func TestPeriodicTerminalUsesEffectiveSourceInterval(t *testing.T) {
	db := periodicTerminalDB(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	nodes := []domain.Node{{LogicalID: "custom", Active: true, ConnectionRevision: 1}, {LogicalID: "inherit", Active: true, ConnectionRevision: 1}, {LogicalID: "disabled", Active: true, ConnectionRevision: 1}}
	for _, node := range nodes {
		seedSkippedPeriodicRun(t, db, node, node.LogicalID, now.Add(-time.Minute))
	}
	customInterval := 60
	subscriptions := &memorySubRepo{items: map[string]domain.Subscription{
		"custom":   {ID: "custom", Enabled: true, Config: domain.SubscriptionConfig{ProbePolicy: &domain.SubscriptionProbePolicy{Mode: domain.ProbePolicyModeCustom, IntervalSeconds: &customInterval}}},
		"inherit":  {ID: "inherit", Enabled: true},
		"disabled": {ID: "disabled", Enabled: true, Config: domain.SubscriptionConfig{ProbePolicy: &domain.SubscriptionProbePolicy{Mode: domain.ProbePolicyModeDisabled}}},
	}}
	sources := &memoryNodeSourceRepo{sources: make(map[string][]domain.NodeSource)}
	for _, node := range nodes {
		sources.sources[node.LogicalID] = []domain.NodeSource{{NodeLogicalID: node.LogicalID, SubscriptionID: node.LogicalID}}
	}
	schedule := domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(3600), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, NextDueAt: &now, Generation: 1}
	runner := &mockRunner{}
	coordinator := NewPeriodicCoordinator(newMemoryScheduleRepo(schedule), &memoryNodeRepo{nodes: nodes}, sqlite.NewProbeRunRepository(db), runner, WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorSubscriptions(subscriptions), WithCoordinatorNodeSources(sources))
	if err := coordinator.TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if len(runner.executedRuns) != 1 || !reflect.DeepEqual(runner.executedNodeIDs[runner.executedRuns[0].ID], []string{"custom"}) {
		t.Fatalf("terminal schedule ignored effective interval/source participation: runs=%v targets=%v", runner.executedRuns, runner.executedNodeIDs)
	}
}

type failingPeriodicReader struct {
	domain.ProbeRunRepository
	calls int
	err   error
}

func (r *failingPeriodicReader) ListLatestPeriodicItems(context.Context, []domain.Node, []domain.ProbeKind, time.Time) (map[string]map[domain.ProbeKind]domain.ProbeItem, error) {
	r.calls++
	return nil, r.err
}

func TestPeriodicTerminalReadFailureDoesNotDispatchOrBlockManual(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	schedule := domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(3600), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, NextDueAt: &now, Generation: 1}
	schedules := newMemoryScheduleRepo(schedule)
	failure := errors.New("periodic storage unavailable")
	runs := &failingPeriodicReader{ProbeRunRepository: &memoryRuns{items: make(map[string]domain.ProbeRun)}, err: failure}
	runner := &mockRunner{}
	coordinator := NewPeriodicCoordinator(schedules, &memoryNodeRepo{nodes: []domain.Node{{LogicalID: "node", Active: true}}}, runs, runner, WithCoordinatorClock(func() time.Time { return now }))
	if err := coordinator.TriggerWindow(); !errors.Is(err, failure) || len(runner.executedRuns) != 0 || runs.calls != 1 {
		t.Fatalf("read failure did not stop dispatch: err=%v runs=%v calls=%d", err, runner.executedRuns, runs.calls)
	}
	batches, _, err := schedules.ListBatches(context.Background(), 1, 10)
	if err != nil || len(batches) != 1 || batches[0].State != domain.ProbeBatchStateFailed || batches[0].Owner != "" {
		t.Fatalf("failed batch/lease=%+v err=%v", batches, err)
	}
	if err := coordinator.TriggerImmediate(context.Background()); err != nil || len(runner.executedRuns) != 1 || runs.calls != 1 {
		t.Fatalf("manual consulted automatic throttle: err=%v runs=%v calls=%d", err, runner.executedRuns, runs.calls)
	}
}
