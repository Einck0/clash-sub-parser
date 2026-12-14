package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestSchedulerBoundsConcurrencyAndSerializesNodePlans(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 2, QueueSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := make(chan int, 3)
	release := make(chan struct{})
	var active, peak atomic.Int32
	for i := 0; i < 3; i++ {
		i := i
		if err := s.Submit(Task{ID: fmt.Sprint(i), RunID: fmt.Sprint(i), LogicalID: "same", Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Execute: func(ctx context.Context) error {
			n := active.Add(1)
			for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
			}
			defer active.Add(-1)
			started <- i
			if i == 0 {
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if s.ActiveCount() != 1 || s.QueuedCount() != 2 {
		t.Fatalf("identity occupied extra slots: %+v", s.SnapshotNodePool())
	}
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	s.Wait()
	if peak.Load() != 1 {
		t.Fatalf("same node peak=%d", peak.Load())
	}
	if err := s.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulerReportsCapacityWithoutUnboundedQueue(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 1, QueueSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	if err := s.Submit(Task{LogicalID: "held", Execute: func(ctx context.Context) error {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	await(t, entered)
	for i := 0; i < 2; i++ {
		if err := s.Submit(Task{LogicalID: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Submit(Task{LogicalID: "overflow"}); !errors.Is(err, ErrCapacityExceeded) {
		t.Fatalf("overflow=%v", err)
	}
	if s.PeakQueuedCount() > 2 || s.PeakActiveCount() > 1 {
		t.Fatal("capacity exceeded")
	}
}

func TestSubmitWithContextWaitsCancelsAndRecoversCapacity(t *testing.T) {
	for _, stop := range []string{"context", "close"} {
		t.Run(stop, func(t *testing.T) {
			s, err := NewScheduler(Config{Concurrency: 1, QueueSize: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			entered := make(chan struct{})
			release := make(chan struct{})
			releaseOnce := sync.OnceFunc(func() { close(release) })
			defer releaseOnce()
			if err := s.Submit(Task{LogicalID: "held", Execute: func(ctx context.Context) error {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
				return nil
			}}); err != nil {
				t.Fatal(err)
			}
			await(t, entered)
			if err := s.Submit(Task{LogicalID: "queued"}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.SubmitWithContext(ctx, Task{LogicalID: "waiter"}) }()
			want := context.Canceled
			if stop == "context" {
				cancel()
			} else {
				want = ErrSchedulerClosed
				_ = s.Close()
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Fatalf("submit=%v want=%v", err, want)
				}
			case <-time.After(time.Second):
				t.Fatal("blocked submit did not wake")
			}
			if s.IsNodeInPool("waiter") {
				t.Fatal("rejected waiter leaked")
			}
			releaseOnce()
			if stop == "context" {
				if err := s.SubmitWithContext(context.Background(), Task{LogicalID: "recovered"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Drain(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSubmitWithContextPreCancelledNeverEnqueues(t *testing.T) {
	s := newLifecycleScheduler(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.SubmitWithContext(ctx, Task{LogicalID: "never"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if s.QueuedCount() != 0 {
		t.Fatal("cancelled admission enqueued")
	}
}

func TestSchedulerPropagatesTaskAndRunCancellation(t *testing.T) {
	for _, source := range []string{"task", "run"} {
		t.Run(source, func(t *testing.T) {
			s := newLifecycleScheduler(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered := make(chan struct{})
			done := make(chan error, 1)
			if err := s.Submit(Task{RunID: "run", LogicalID: "node", Context: ctx, Execute: func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() }, OnComplete: func(err error) { done <- err }}); err != nil {
				t.Fatal(err)
			}
			await(t, entered)
			if source == "task" {
				cancel()
			} else {
				s.CancelRun("run")
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("cancel not propagated")
			}
		})
	}
}

func TestSchedulerConfigRejectsUnsafeConcurrency(t *testing.T) {
	for _, c := range []int{-1, MaxConcurrency + 1} {
		if _, err := NewScheduler(Config{Concurrency: c}); !errors.Is(err, ErrInvalidConcurrency) {
			t.Fatalf("C=%d error=%v", c, err)
		}
	}
	for _, c := range []int{0, MinConcurrency, 16, DefaultConcurrency, MaxConcurrency} {
		s, err := NewScheduler(Config{Concurrency: c})
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Drain(context.Background())
	}
}

// Scheduling expiry belongs to producers, never a stale scheduler TTL. Even
// identical selected kinds in a later accepted run must actually execute.
func TestSchedulerCompletedIdentityCanRunAgainImmediately(t *testing.T) {
	s := newLifecycleScheduler(t)
	var calls atomic.Int32
	for i := 0; i < 10; i++ {
		if err := s.Submit(Task{ID: fmt.Sprint(i), RunID: fmt.Sprint(i), LogicalID: "same", Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Execute: func(context.Context) error { calls.Add(1); return nil }}); err != nil {
			t.Fatal(err)
		}
		s.Wait()
	}
	if calls.Load() != 10 {
		t.Fatalf("lost plans=%d", calls.Load())
	}
}

func TestQueuedIdentitySurvivesPartialCancellationAndClearsOnDispatchAndClose(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 1, QueueSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	started, release := make(chan struct{}), make(chan struct{})
	if err := s.Submit(Task{RunID: "held", LogicalID: "held", Execute: func(ctx context.Context) error {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	await(t, started)
	for _, run := range []string{"first", "second"} {
		if err := s.Submit(Task{RunID: run, LogicalID: "shared"}); err != nil {
			t.Fatal(err)
		}
	}
	s.CancelRun("first")
	if got := s.GetNodePoolState("shared"); got != "queued" {
		t.Fatalf("lost second waiter: %s", got)
	}
	if err := s.Submit(Task{RunID: "last", LogicalID: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	s.CancelRun("last")
	if s.IsNodeInPool("cancelled") {
		t.Fatal("cancelled identity remained in pool")
	}
	close(release)
	s.Wait()
	if s.IsNodeInPool("shared") {
		t.Fatal("completed identity remained in pool")
	}
	started = make(chan struct{})
	if err := s.Submit(Task{RunID: "running", LogicalID: "running", Execute: func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}); err != nil {
		t.Fatal(err)
	}
	await(t, started)
	if err := s.Submit(Task{RunID: "pending", LogicalID: "pending"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Drain(context.Background()); err != nil || s.IsNodeInPool("pending") {
		t.Fatalf("queue membership after drain: %+v, %v", s.SnapshotNodePool(), err)
	}
}

func TestSchedulerManualAndAutomaticBothRetainAcceptedPlans(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 1, QueueSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan string, 4)
	if err := s.Submit(Task{RunID: "held", LogicalID: "held", Execute: func(ctx context.Context) error {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	await(t, entered)
	for _, run := range []string{"periodic", "manual"} {
		for i := 0; i < 2; i++ {
			run := run
			i := i
			mode := EnqueueAutomatic
			if run == "manual" {
				mode = EnqueueManual
			}
			if err := s.Submit(Task{ID: fmt.Sprintf("%s-%d", run, i), RunID: run, LogicalID: fmt.Sprint(i), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Mode: mode, Execute: func(context.Context) error { done <- run; return nil }}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if snap := s.SnapshotNodePool(); snap.QueuedTaskCount != 4 || snap.QueuedWaitingCount != 2 || snap.Unit != "node_lifecycle" {
		t.Fatalf("plan/node units=%+v", snap)
	}
	close(release)
	var order []string
	for i := 0; i < 4; i++ {
		select {
		case run := <-done:
			order = append(order, run)
		case <-time.After(time.Second):
			t.Fatal("accepted plan lost")
		}
	}
	if order[0] == order[1] {
		t.Fatalf("one source starved the other: %v", order)
	}
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}
