package queue

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func TestFailedManualAdmissionPreservesAcceptedPeriodicVictim(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 1, RunConcurrency: 1, QueueSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Drain(context.Background()) })
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	if err := s.Submit(Task{ID: "held", RunID: "held", LogicalID: "held", Execute: func(ctx context.Context) error {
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
	var executed, discarded, completed atomic.Int32
	victimDone := make(chan struct{})
	if err := s.Submit(Task{ID: "victim", RunID: "periodic", LogicalID: "target", Mode: EnqueuePeriodicDedupe, Execute: func(context.Context) error { executed.Add(1); return nil }, OnDiscard: func(string) error { discarded.Add(1); return nil }, OnComplete: func(error) { completed.Add(1); close(victimDone) }}); err != nil {
		t.Fatal(err)
	}
	before := s.SnapshotNodePool()
	failed := errors.New("synthetic ledger admission failure")
	if err := s.Submit(Task{ID: "replacement", RunID: "manual", LogicalID: "target", Mode: EnqueueManualPreemptFront, OnAdmit: func() error { return failed }}); !errors.Is(err, failed) {
		t.Fatalf("admission result %v", err)
	}
	after := s.SnapshotNodePool()
	if after.QueuedTaskCount != before.QueuedTaskCount || after.CallbackCount != before.CallbackCount || len(after.Tasks) != 2 || discarded.Load() != 0 || completed.Load() != 0 {
		t.Fatalf("failed admission changed accepted ownership before=%+v after=%+v discarded=%d completed=%d", before, after, discarded.Load(), completed.Load())
	}
	s.mu.Lock()
	queued := s.queues["periodic"]
	preserved := len(queued) == 1 && queued[0].ID == "victim" && queued[0].Mode == EnqueuePeriodicDedupe
	s.mu.Unlock()
	if !preserved {
		t.Fatal("victim queue/order/mode was changed")
	}
	// Release the held worker without closing the channel twice in deferred cleanup.
	s.CancelRun("held")
	await(t, victimDone)
	if executed.Load() != 1 || completed.Load() != 1 || discarded.Load() != 0 {
		t.Fatalf("victim execution=%d completion=%d discard=%d", executed.Load(), completed.Load(), discarded.Load())
	}
}
