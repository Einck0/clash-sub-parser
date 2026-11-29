package probe

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

type lifecycleRunner func(context.Context, *domain.ProbeRun) error

func (f lifecycleRunner) Run(ctx context.Context, run *domain.ProbeRun, _ []string, _ []domain.ProbeKind) error {
	return f(ctx, run)
}

func TestTriggerRunSharesCancellationAdmissionAndReleasesController(t *testing.T) {
	repo := &memoryRuns{items: map[string]domain.ProbeRun{}}
	entered := make(chan struct{})
	var calls atomic.Int32
	hook := make(chan struct{}, 1)
	svc := NewService(repo, WithRunner(lifecycleRunner(func(ctx context.Context, run *domain.ProbeRun) error {
		calls.Add(1)
		if run.State != domain.ProbeRunStateRunning {
			t.Errorf("runner state=%s", run.State)
		}
		notifyTasksEnqueued(ctx)
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	})))
	run, err := svc.Create(context.Background(), CreateRunCommand{IdempotencyKey: "cancel-real-entry"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	ctx := WithTasksEnqueuedHook(context.Background(), func() { hook <- struct{}{} })
	go func() { done <- svc.TriggerRun(ctx, run.ID, nil, nil, nil) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("runner did not start")
	}
	select {
	case <-hook:
	default:
		t.Fatal("caller enqueue hook lost")
	}
	if err := svc.TriggerRun(ctx, run.ID, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate producer started")
	}
	if err := svc.Cancel(context.Background(), run.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("TriggerRun did not receive cancellation")
	}
	current, _ := repo.GetByID(context.Background(), run.ID)
	if current.State != domain.ProbeRunStateCancelled {
		t.Fatalf("state=%s", current.State)
	}
	svc.mu.RLock()
	controllers := len(svc.active)
	svc.mu.RUnlock()
	if controllers != 0 {
		t.Fatalf("retained controllers=%d", controllers)
	}
	if err := svc.TriggerRun(ctx, run.ID, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("terminal run restarted")
	}
}

func TestTriggerRunRetainsPersistedTerminalAndCleansSuccess(t *testing.T) {
	for _, state := range []domain.ProbeRunState{domain.ProbeRunStateSucceeded, domain.ProbeRunStateExpired} {
		t.Run(string(state), func(t *testing.T) {
			repo := &memoryRuns{items: map[string]domain.ProbeRun{}}
			svc := NewService(repo, WithRunner(lifecycleRunner(func(ctx context.Context, run *domain.ProbeRun) error {
				return repo.UpdateState(ctx, run.ID, state)
			})))
			run, err := svc.Create(context.Background(), CreateRunCommand{IdempotencyKey: string(state)})
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.TriggerRun(context.Background(), run.ID, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			got, _ := repo.GetByID(context.Background(), run.ID)
			if got.State != state {
				t.Fatalf("state=%s want %s", got.State, state)
			}
			if len(svc.active) != 0 {
				t.Fatal("terminal controller retained")
			}
		})
	}
}

func TestExecutePersistsAfterCallerCancellationEvenWhenWorkReturnsNil(t *testing.T) {
	repo := &memoryRuns{items: map[string]domain.ProbeRun{}}
	svc := NewService(repo)
	run, err := svc.Create(context.Background(), CreateRunCommand{IdempotencyKey: "caller-cancel"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Execute(ctx, run.ID, func(work context.Context) error { cancel(); <-work.Done(); return nil }); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.GetByID(context.Background(), run.ID)
	if got.State != domain.ProbeRunStateCancelled {
		t.Fatalf("state=%s", got.State)
	}
}
