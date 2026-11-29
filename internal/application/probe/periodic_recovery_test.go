package probe

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

type recoveryScanResult struct {
	count int64
	err   error
}
type recoveryScanReceipts struct {
	domain.ProbeRunRepository
	recovery domain.ProbeRunRecovery
	scans    chan recoveryScanResult
}

func (r *recoveryScanReceipts) RecoverExpiredRuns(ctx context.Context, now time.Time) (int64, error) {
	count, err := r.recovery.RecoverExpiredRuns(ctx, now)
	select {
	case r.scans <- recoveryScanResult{count, err}:
	case <-ctx.Done():
	}
	return count, err
}

func TestCoordinatorRecoversOrphanWhilePeriodicRunnerHeld(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := sqlite.OpenAndMigrate(ctx, sqlite.DefaultConfig(filepath.Join(t.TempDir(), "recovery.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	runs := sqlite.NewProbeRunRepository(db)
	ledger := runs.(domain.ProbeItemRepository)
	observed := &recoveryScanReceipts{ProbeRunRepository: runs, recovery: runs.(domain.ProbeRunRecovery), scans: make(chan recoveryScanResult, 4)}
	schedules := sqlite.NewProbeScheduleRepository(db)
	base := domain.NowUTC().Truncate(time.Second)
	now := base
	var clockMu sync.Mutex
	clock := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	sched := domain.DefaultProbeSchedule()
	sched.Enabled = true
	sched.NextDueAt = &base
	sched.Kinds = []domain.ProbeKind{domain.ProbeKindBaseline}
	if err := schedules.Update(ctx, &sched); err != nil {
		t.Fatal(err)
	}
	node := domain.Node{LogicalID: "held-target", Active: true, ConnectionRevision: 1}
	entered := make(chan string, 1)
	runnerDone := make(chan struct{})
	runner := &mockRunner{runFn: func(workCtx context.Context, run *domain.ProbeRun, ids []string, kinds []domain.ProbeKind) error {
		defer close(runnerDone)
		if err := runs.UpdateState(workCtx, run.ID, domain.ProbeRunStateRunning); err != nil {
			return err
		}
		if err := ledger.PlanItems(workCtx, run.ID, "periodic", []domain.Node{node}, kinds); err != nil {
			return err
		}
		entered <- run.ID
		<-workCtx.Done()
		return workCtx.Err()
	}}
	tick := make(chan time.Time, 1)
	waiting := make(chan struct{}, 2)
	never := make(chan time.Time)
	coord := NewPeriodicCoordinator(schedules, &memoryNodeRepo{nodes: []domain.Node{node}}, observed, runner,
		WithCoordinatorClock(clock), WithCoordinatorLeaseDuration(time.Hour), WithCoordinatorOwner("held-owner"),
		WithCoordinatorSleep(func(d time.Duration) <-chan time.Time {
			if d == defaultRecoveryInterval {
				waiting <- struct{}{}
				return tick
			}
			return never
		}))
	coord.Start(ctx)
	defer coord.Stop()
	var heldID string
	select {
	case heldID = <-entered:
	case <-ctx.Done():
		t.Fatal("periodic runner did not start: ", ctx.Err())
	}
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("independent recovery not armed")
	}
	select {
	case receipt := <-observed.scans:
		if receipt.err != nil {
			t.Fatal(receipt.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	deadline := base.Add(10 * time.Second)
	orphan := &domain.ProbeRun{ID: "orphan", IdempotencyKey: "orphan", ActorScope: "manual", State: domain.ProbeRunStateRunning, CreatedAt: base, DeadlineAt: deadline}
	if err := runs.Create(ctx, orphan); err != nil {
		t.Fatal(err)
	}
	if err := ledger.PlanItems(ctx, orphan.ID, "manual", []domain.Node{{LogicalID: "orphan-target", ConnectionRevision: 2}}, []domain.ProbeKind{domain.ProbeKindBaseline}); err != nil {
		t.Fatal(err)
	}
	// Both deadlines elapse; only the leased periodic run must remain protected.
	if _, err := db.ExecContext(ctx, `UPDATE probe_runs SET deadline_at=? WHERE id=?`, deadline.Format(time.RFC3339), heldID); err != nil {
		t.Fatal(err)
	}
	clockMu.Lock()
	now = base.Add(20 * time.Second)
	clockMu.Unlock()
	tick <- clock()
	select {
	case result := <-observed.scans:
		if result.err != nil || result.count != 1 {
			t.Fatalf("held-run recovery count=%d err=%v", result.count, result.err)
		}
	case <-ctx.Done():
		t.Fatal("scan blocked by runner")
	}
	recovered, err := runs.GetByID(ctx, orphan.ID)
	if err != nil || recovered.State != domain.ProbeRunStateExpired || recovered.Progress == nil || recovered.Progress.Expired != 1 {
		t.Fatalf("orphan not recovered %+v err=%v", recovered, err)
	}
	held, err := runs.GetByID(ctx, heldID)
	if err != nil || held.State != domain.ProbeRunStateRunning || held.Progress == nil || held.Progress.Pending != 1 {
		t.Fatalf("live lease stolen %+v err=%v", held, err)
	}
	select {
	case <-runnerDone:
		t.Fatal("proof did not retain held periodic runner")
	default:
	}
}
