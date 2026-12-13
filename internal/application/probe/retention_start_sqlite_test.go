package probe

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
)

type oneShotRetiredStart struct {
	domain.ProbeRunRepository
	domain.ProbePlannedRunRepository
	failed     atomic.Bool
	startErr   error
	outcomeErr error
}

func (r *oneShotRetiredStart) UpdateState(ctx context.Context, id string, state domain.ProbeRunState) error {
	if state == domain.ProbeRunStateRunning && r.failed.CompareAndSwap(false, true) {
		return r.startErr
	}
	return r.ProbeRunRepository.UpdateState(ctx, id, state)
}
func (r *oneShotRetiredStart) UpdateOutcome(ctx context.Context, id string, state domain.ProbeRunState, reason string) error {
	if r.outcomeErr != nil {
		return r.outcomeErr
	}
	return r.ProbeRunRepository.(domain.ProbeRunOutcomeRepository).UpdateOutcome(ctx, id, state, reason)
}

func TestRetiredStartFailureReleasesOnlyConfirmedTerminalController(t *testing.T) {
	for _, persistUnavailable := range []bool{false, true} {
		t.Run(fmt.Sprintf("persistence_unavailable=%t", persistUnavailable), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			db := periodicTerminalDB(t)
			runs := sqlite.NewProbeRunRepository(db)
			nodes := sqlite.NewNodeRepository(db)
			node := domain.Node{LogicalID: "start-target", DisplayName: "Synthetic", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
			if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
				t.Fatal(err)
			}
			startErr := errors.New("one-shot running write failure")
			repo := &oneShotRetiredStart{ProbeRunRepository: runs, ProbePlannedRunRepository: runs.(domain.ProbePlannedRunRepository), startErr: startErr}
			if persistUnavailable {
				repo.outcomeErr = errors.New("terminal write unavailable")
			}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()
			now := time.Now().UTC()
			runner := NewDefaultRunner(nodes, sqlite.NewProbeObservationRepository(db), sched, repo, WithNodeScope(domain.NodeScopeAllAssets))
			service := NewService(repo, WithRunner(runner), WithScheduler(sched), WithClock(func() time.Time { return now.Add(-2 * time.Hour) }))
			run, err := service.Create(ctx, CreateRunCommand{IdempotencyKey: "old-start", Target: "selected", NodeLogicalIDs: []string{node.LogicalID}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Deadline: now.Add(time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 12; i++ {
				id := fmt.Sprintf("later-start-%02d", i)
				stamp := now.Add(-time.Hour + time.Duration(i)*time.Second)
				if err := runs.Create(ctx, &domain.ProbeRun{ID: id, IdempotencyKey: id, State: domain.ProbeRunStateRunning, CreatedAt: stamp, UpdatedAt: stamp, DeadlineAt: now.Add(time.Hour)}); err != nil {
					t.Fatal(err)
				}
				if err := runs.UpdateState(ctx, id, domain.ProbeRunStateSucceeded); err != nil {
					t.Fatal(err)
				}
			}
			sched.CancelRun(run.ID)
			err = service.StartRun(ctx, run.ID, nil, nil)
			problem, ok := domain.AsDomainError(err)
			if !ok || problem.Code != "execution_start_failed" || !errors.Is(err, startErr) {
				t.Fatalf("lost admission failure: %v", err)
			}
			service.mu.RLock()
			controllers := len(service.active)
			ctrl := service.active[run.ID]
			service.mu.RUnlock()
			if persistUnavailable {
				if controllers != 1 || ctrl == nil || !ctrl.startFailed || !errors.Is(err, repo.outcomeErr) {
					t.Fatalf("unconfirmed failure lost sole snapshot/errors: controllers=%d err=%v", controllers, err)
				}
				repo.outcomeErr = nil
			} else {
				if controllers != 0 || len(sched.SnapshotNodePool().DrainingRunIDs) != 0 {
					t.Fatalf("confirmed terminal retained controller/admission: %d %+v", controllers, sched.SnapshotNodePool())
				}
				if _, err := runs.GetByID(ctx, run.ID); err == nil {
					t.Fatal("fixture failed to retire old full header")
				}
				receipt, err := runs.GetByIdempotencyKey(ctx, run.ActorScope, run.IdempotencyKey)
				if err != nil || receipt.State != domain.ProbeRunStateFailed || receipt.FailureReason != "execution_start_failed" {
					t.Fatalf("receipt=%+v err=%v", receipt, err)
				}
			}
			if err := service.Shutdown(ctx); err != nil {
				t.Fatalf("shutdown followed a retired controller: %v", err)
			}
		})
	}
}
