package probe

import (
	"context"
	"reflect"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

// Exercise the real SQLite observation/terminal-activity readers and automatic
// coordinator, not just the interval resolver. No provider or network is used.
func TestPeriodicIndependentKindCyclesDispatchOnlyDueTasks(t *testing.T) {
	ctx := context.Background()
	db := periodicTerminalDB(t)
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	now := start
	node := domain.Node{LogicalID: "two-cycles", DisplayName: "Two cycles", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, ConnectionRevision: 1, CreatedAt: start, UpdatedAt: start}
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	runs := sqlite.NewProbeRunRepository(db)
	seedRun := &domain.ProbeRun{ID: domain.MustNewUUIDv7(), IdempotencyKey: "kind-cycle-fixture", ActorScope: "test", State: domain.ProbeRunStateSucceeded, CreatedAt: start.Add(-36 * time.Hour), DeadlineAt: start}
	if err := runs.Create(ctx, seedRun); err != nil {
		t.Fatal(err)
	}
	schedules := sqlite.NewProbeScheduleRepository(db)
	schedule := domain.DefaultProbeSchedule()
	schedule.Enabled = true
	schedule.Kinds = []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindIPRisk}
	schedule.KindIntervalsSeconds[domain.ProbeKindBaseline] = 172800
	schedule.NextDueAt = &now
	schedule.Generation = 1
	if err := schedules.Update(ctx, &schedule); err != nil {
		t.Fatal(err)
	}
	observations := sqlite.NewProbeObservationRepository(db)
	for _, kind := range schedule.Kinds {
		if err := observations.Create(ctx, &domain.ProbeObservation{
			ID: domain.MustNewUUIDv7(), ProbeRunID: seedRun.ID, NodeLogicalID: node.LogicalID, Kind: kind,
			Verdict: domain.VerdictAvailable, ObservedAt: start.Add(-36 * time.Hour), ConnectionRevision: &node.ConnectionRevision,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var dispatched [][]domain.ProbeKind
	runner := periodicTerminalRunner(func(ctx context.Context, run *domain.ProbeRun, ids []string, kinds []domain.ProbeKind) error {
		if !reflect.DeepEqual(ids, []string{node.LogicalID}) {
			t.Fatalf("wrong target: %v", ids)
		}
		dispatched = append(dispatched, append([]domain.ProbeKind(nil), kinds...))
		for _, kind := range kinds {
			// Deliberately finish without evidence: the per-kind cycle must
			// still throttle the attempt but never fabricate an observation.
			if err := runs.(domain.ProbeItemRepository).TransitionItem(ctx, domain.ProbeItemID(run.ID, node.LogicalID, kind), "skipped", "provider_not_ready"); err != nil {
				return err
			}
		}
		if err := runs.UpdateState(ctx, run.ID, domain.ProbeRunStateSucceeded); err != nil {
			return err
		}
		_, err := db.ExecContext(ctx, `UPDATE probe_run_items SET finished_at=?,updated_at=? WHERE run_id=?`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), run.ID)
		return err
	})
	coordinator := func() *PeriodicCoordinator {
		return NewPeriodicCoordinator(sqlite.NewProbeScheduleRepository(db), &memoryNodeRepo{nodes: []domain.Node{node}}, runs, runner, WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorObservations(observations))
	}
	if err := coordinator().TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if want := [][]domain.ProbeKind{{domain.ProbeKindBaseline, domain.ProbeKindIPRisk}}; !reflect.DeepEqual(dispatched, want) {
		t.Fatalf("36h activity should dispatch fresh baseline plus one-day risk, got %v", dispatched)
	}
	// Reconstruct the coordinator/repository as on restart, not an in-memory
	// per-kind timer. Recent skipped activity must suppress immediate retry.
	now = start.Add(time.Minute)
	if err := coordinator().TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if len(dispatched) != 1 {
		t.Fatalf("terminal without observation was redispatched: %v", dispatched)
	}
	// The risk run also attempted a fresh baseline at start. That persisted
	// activity resets baseline's own two-day cycle, even without an observation;
	// the original observation reaching 48h must not dispatch it again.
	now = start.Add(12 * time.Hour)
	if err := coordinator().TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if len(dispatched) != 1 {
		t.Fatalf("ignored fresh prerequisite activity: %v", dispatched)
	}
	// Risk's one-day cycle expires first again. Its prerequisite is still
	// required exactly once, while no other downstream kind is added.
	now = start.Add(24 * time.Hour)
	if err := coordinator().TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	if want := [][]domain.ProbeKind{{domain.ProbeKindBaseline, domain.ProbeKindIPRisk}, {domain.ProbeKindBaseline, domain.ProbeKindIPRisk}}; !reflect.DeepEqual(dispatched, want) {
		t.Fatalf("different cycle boundary dispatch=%v want=%v", dispatched, want)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_observations`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("invented/removed observations: count=%d err=%v", count, err)
	}
}

func TestIndependentKindCyclesPartialUpdatesAndSwitch(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	repo := newMemoryScheduleRepo(domain.DefaultProbeSchedule())
	service := NewService(&memoryRuns{items: make(map[string]domain.ProbeRun)}, WithScheduleRepository(repo), WithClock(func() time.Time { return now }))
	update := func(req domain.UpdateProbeScheduleRequest) *domain.ProbeSchedule {
		t.Helper()
		schedule, err := service.UpdateSchedule(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return schedule
	}
	update(domain.UpdateProbeScheduleRequest{KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindBaseline: 172800}})
	updated := update(domain.UpdateProbeScheduleRequest{KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindIPRisk: 3600}})
	if updated.KindIntervalsSeconds[domain.ProbeKindBaseline] != 172800 || updated.KindIntervalsSeconds[domain.ProbeKindIPRisk] != 3600 || updated.KindIntervalsSeconds[domain.ProbeKindGeo] != 86400 {
		t.Fatalf("partial patch replaced other kind cycles: %v", updated.KindIntervalsSeconds)
	}
	before := *updated
	before.KindIntervalsSeconds = updated.CompleteIntervals()
	for _, invalid := range []map[domain.ProbeKind]int{
		{domain.ProbeKindIPRisk: 0}, {domain.ProbeKindIPRisk: 59}, {domain.ProbeKindIPRisk: 604801}, {"unknown": 86400},
	} {
		if _, err := service.UpdateSchedule(ctx, domain.UpdateProbeScheduleRequest{KindIntervalsSeconds: invalid}); err == nil {
			t.Fatalf("accepted invalid kind interval %v", invalid)
		}
		after, _ := repo.Get(ctx)
		if !reflect.DeepEqual(*after, before) {
			t.Fatalf("invalid patch mutated saved schedule: before=%+v after=%+v", before, after)
		}
	}
	enabled := true
	updated = update(domain.UpdateProbeScheduleRequest{Enabled: &enabled})
	if updated.NextDueAt == nil || !updated.NextDueAt.Equal(now) {
		t.Fatalf("enable did not arm immediate sweep: %+v", updated)
	}
	enabled = false
	updated = update(domain.UpdateProbeScheduleRequest{Enabled: &enabled})
	if updated.NextDueAt != nil || updated.KindIntervalsSeconds[domain.ProbeKindBaseline] != 172800 {
		t.Fatalf("disable lost cycles or left a due window: %+v", updated)
	}
	enabled = true
	updated = update(domain.UpdateProbeScheduleRequest{Enabled: &enabled})
	if updated.NextDueAt == nil || updated.KindIntervalsSeconds[domain.ProbeKindIPRisk] != 3600 {
		t.Fatalf("re-enable lost cycles: %+v", updated)
	}
}

func TestIndependentKindCyclesResolveEachValidSource(t *testing.T) {
	ctx := context.Background()
	custom := 129600 // 36h, between the global one-day and two-day cycles.
	schedule := domain.DefaultProbeSchedule()
	schedule.KindIntervalsSeconds[domain.ProbeKindBaseline] = 172800
	nodes := []domain.Node{{LogicalID: "multi"}, {LogicalID: "inherit"}, {LogicalID: "stopped"}, {LogicalID: "disabled"}, {LogicalID: "manual"}, {LogicalID: "orphan"}}
	subs := &memorySubRepo{items: map[string]domain.Subscription{
		"inherit":  {ID: "inherit", Enabled: true},
		"custom":   {ID: "custom", Enabled: true, Config: domain.SubscriptionConfig{ProbePolicy: &domain.SubscriptionProbePolicy{Mode: domain.ProbePolicyModeCustom, IntervalSeconds: &custom}}},
		"stopped":  {ID: "stopped", Enabled: false},
		"disabled": {ID: "disabled", Enabled: true, Config: domain.SubscriptionConfig{ProbePolicy: &domain.SubscriptionProbePolicy{Mode: domain.ProbePolicyModeDisabled}}},
	}}
	sources := &memoryNodeSourceRepo{sources: map[string][]domain.NodeSource{
		"multi":    {{SubscriptionID: "inherit"}, {SubscriptionID: "custom"}},
		"inherit":  {{SubscriptionID: "inherit"}},
		"stopped":  {{SubscriptionID: "stopped"}},
		"disabled": {{SubscriptionID: "disabled"}},
	}}
	history := &memoryHistoryRepo{histories: map[string][]domain.NodeSourceHistory{"manual": {{Cause: domain.CauseManualConfirmed}}}}
	coordinator := NewPeriodicCoordinator(nil, nil, nil, nil, WithCoordinatorSubscriptions(subs), WithCoordinatorNodeSources(sources), WithCoordinatorSourceHistory(history))
	policies, err := coordinator.resolveNodePolicies(ctx, nodes, &schedule)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"multi", "inherit", "manual"} {
		if !policies[id].participates || policies[id].intervals[domain.ProbeKindIPRisk] != 24*time.Hour {
			t.Fatalf("%s did not inherit one-day risk: %+v", id, policies[id])
		}
	}
	if policies["multi"].intervals[domain.ProbeKindBaseline] != 36*time.Hour || policies["inherit"].intervals[domain.ProbeKindBaseline] != 48*time.Hour || policies["manual"].intervals[domain.ProbeKindBaseline] != 48*time.Hour {
		t.Fatalf("per-kind source override/minimum failed: %+v", policies)
	}
	for _, id := range []string{"stopped", "disabled", "orphan"} {
		if policies[id].participates {
			t.Fatalf("ineligible source revived %s", id)
		}
	}
}
