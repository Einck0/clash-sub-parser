package probe

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestPeriodicDuePlanAddsOneFreshBaselineAndPreservesIntervals(t *testing.T) {
	for _, due := range [][]domain.ProbeKind{
		{domain.ProbeKindGeo},
		{domain.ProbeKindGeo, domain.ProbeKindAI},
		{domain.ProbeKindBaseline},
		{domain.ProbeKindBaseline, domain.ProbeKindGeo, domain.ProbeKindAI},
	} {
		t.Run(fmt.Sprint(due), func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Second)
			kinds := []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo, domain.ProbeKindAI, domain.ProbeKindStreaming, domain.ProbeKindSpeed, domain.ProbeKindIPRisk}
			intervals := testKindIntervals(7200)
			schedules := newMemoryScheduleRepo(domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: intervals, Kinds: kinds, NextDueAt: &now, Generation: 1, UpdatedAt: now})
			node := domain.Node{LogicalID: "periodic-fresh", Active: true, ConnectionRevision: 1}
			observations := newMemoryObsRepo()
			dueSet := make(map[domain.ProbeKind]bool)
			for _, kind := range due {
				dueSet[kind] = true
			}
			for _, kind := range kinds {
				observed := now.Add(-time.Hour)
				if dueSet[kind] {
					observed = now.Add(-3 * time.Hour)
				}
				observations.SetObservation(node.LogicalID, kind, domain.ProbeObservation{NodeLogicalID: node.LogicalID, Kind: kind, Verdict: domain.VerdictAvailable, ConnectionRevision: &node.ConnectionRevision, ObservedAt: observed})
			}
			wantKinds := []domain.ProbeKind{domain.ProbeKindBaseline}
			for _, kind := range kinds[1:] {
				if dueSet[kind] {
					wantKinds = append(wantKinds, kind)
				}
			}
			calls := 0
			runner := &mockRunner{runFn: func(ctx context.Context, _ *domain.ProbeRun, ids []string, got []domain.ProbeKind) error {
				calls++
				if !reflect.DeepEqual(ids, []string{node.LogicalID}) || !reflect.DeepEqual(got, wantKinds) {
					return fmt.Errorf("scheduled IDs=%v kinds=%v, want %v", ids, got, wantKinds)
				}
				plan, _ := ctx.Value(submissionPlanKey{}).(*submissionPlan)
				if plan == nil || !reflect.DeepEqual(plan.kinds, wantKinds) || len(plan.nodes) != 1 || plan.nodes[0].ConnectionRevision != node.ConnectionRevision {
					return fmt.Errorf("execution snapshot does not match due plan: %+v", plan)
				}
				return nil
			}}
			coordinator := NewPeriodicCoordinator(schedules, &memoryNodeRepo{nodes: []domain.Node{node}}, &memoryRuns{items: map[string]domain.ProbeRun{}}, runner,
				WithCoordinatorObservations(observations), WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorMaxTasks(len(wantKinds)))
			if err := coordinator.TriggerWindow(); err != nil {
				t.Fatal(err)
			}
			batches, _, err := schedules.ListBatches(context.Background(), 1, 10)
			if err != nil || len(batches) != 1 || batches[0].State != domain.ProbeBatchStateSucceeded || calls != 1 {
				t.Fatalf("due plan not executed once: batches=%+v calls=%d err=%v", batches, calls, err)
			}
			stored, err := schedules.Get(context.Background())
			if err != nil || !reflect.DeepEqual(stored.KindIntervalsSeconds, testKindIntervals(7200)) {
				t.Fatalf("effective 7200s intervals changed: %+v %v", stored, err)
			}
		})
	}
}

func TestPeriodicQuotaAdmitsCompleteNodeWorkUnits(t *testing.T) {
	for _, tc := range []struct {
		name             string
		quota, runBudget int
		wantNodes        int
		wantError        bool
	}{
		{name: "odd remainder", quota: 3, runBudget: 2, wantNodes: 1},
		{name: "both complete nodes", quota: 4, runBudget: 2, wantNodes: 2},
		{name: "quota cannot fit one unit", quota: 1, runBudget: 2, wantError: true},
		{name: "run cannot fit one unit", quota: 4, runBudget: 1, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Second)
			schedules := newMemoryScheduleRepo(domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(7200), Kinds: []domain.ProbeKind{domain.ProbeKindGeo}, NextDueAt: &now, Generation: 1, UpdatedAt: now})
			nodes := &memoryNodeRepo{nodes: []domain.Node{{LogicalID: "one", Active: true}, {LogicalID: "two", Active: true}}}
			runs := &memoryRuns{items: map[string]domain.ProbeRun{}}
			scheduledNodes := 0
			runner := &mockRunner{runFn: func(_ context.Context, _ *domain.ProbeRun, ids []string, kinds []domain.ProbeKind) error {
				if len(ids) != 1 || !reflect.DeepEqual(kinds, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}) {
					return fmt.Errorf("partial node work admitted: ids=%v kinds=%v", ids, kinds)
				}
				scheduledNodes += len(ids)
				return nil
			}}
			coordinator := NewPeriodicCoordinator(schedules, nodes, runs, runner, WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorSweepQuota(tc.quota), WithCoordinatorMaxTasks(tc.runBudget))
			err := coordinator.TriggerWindow()
			if tc.wantError {
				de, ok := domain.AsDomainError(err)
				if !ok || de.Code != "probe_plan_too_large" {
					t.Fatalf("cannot-fit plan should fail explicitly, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			batches, _, err := schedules.ListBatches(context.Background(), 1, 10)
			wantState := domain.ProbeBatchStateSucceeded
			if tc.wantError {
				wantState = domain.ProbeBatchStateFailed
			}
			if err != nil || len(batches) != 1 || batches[0].State != wantState || scheduledNodes != tc.wantNodes || len(runs.items) != tc.wantNodes {
				t.Fatalf("budget admitted incomplete work: batches=%+v nodes=%d runs=%d err=%v", batches, scheduledNodes, len(runs.items), err)
			}
		})
	}
}
