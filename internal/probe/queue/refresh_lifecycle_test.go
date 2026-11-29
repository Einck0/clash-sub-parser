package queue

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestCancelledQueuedTaskDoesNotExecuteAndRunAdmissionIsReleased(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 1, RunConcurrency: 1, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := s.Drain(ctx); err != nil {
			t.Error(err)
		}
	})
	entered, release := make(chan struct{}), make(chan struct{})
	var executed atomic.Int32
	if err := s.Submit(Task{RunID: "blocker", LogicalID: "one", Execute: func(ctx context.Context) error {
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
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	if err := s.Submit(Task{RunID: "queued", LogicalID: "two", Context: ctx, Execute: func(context.Context) error { executed.Add(1); return nil }, OnComplete: func(err error) { done <- err }}); err != nil {
		t.Fatal(err)
	}
	cancel()
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("callback=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("callback stalled")
	}
	if executed.Load() != 0 {
		t.Fatal("cancelled task executed")
	}
	s.Wait()
	s.CancelRun("queued")
	if err := s.Submit(Task{RunID: "queued", LogicalID: "late"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("late producer accepted: %v", err)
	}
	s.ReleaseRun("queued")
	s.mu.Lock()
	tombstones := len(s.cancelledRuns)
	s.mu.Unlock()
	if tombstones != 0 {
		t.Fatalf("tombstones=%d", tombstones)
	}
	if snapshot := s.SnapshotNodePool(); snapshot.QueueNodesCount != 0 {
		t.Fatalf("pool not drained: %+v", snapshot)
	}
}

func TestAlreadyCancelledTaskRejectedBeforeAdmission(t *testing.T) {
	s := newLifecycleScheduler(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var callbacks atomic.Int32
	if err := s.Submit(Task{RunID: "cancelled", Context: ctx, OnComplete: func(error) { callbacks.Add(1) }}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
	if callbacks.Load() != 0 || s.QueuedCount() != 0 || s.ActiveCount() != 0 {
		t.Fatal("rejected task acquired pool resources")
	}
}
