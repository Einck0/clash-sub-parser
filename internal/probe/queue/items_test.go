package queue

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestLedgerAdmissionFailureOwnsNoResources(t *testing.T) {
	s := newLifecycleScheduler(t)
	rejected := errors.New("synthetic persistence failure")
	for _, mode := range []EnqueueMode{EnqueueAutomatic, EnqueueManual} {
		called := false
		err := s.Submit(Task{ID: "item", RunID: "run", LogicalID: "node", Mode: mode, OnAdmit: func() error { return rejected }, Execute: func(context.Context) error { called = true; return nil }})
		if !errors.Is(err, rejected) || called {
			t.Fatalf("admission err=%v executed=%v", err, called)
		}
		snap := s.SnapshotNodePool()
		if snap.ActiveTaskCount != 0 || snap.QueuedTaskCount != 0 || snap.CallbackCount != 0 {
			t.Fatalf("failed admission leaked %+v", snap)
		}
	}
}

func TestDrainingIncludesOutstandingCallbackAndKeepsTombstone(t *testing.T) {
	s := newLifecycleScheduler(t)
	entered, finish, callback, release := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	if err := s.Submit(Task{ID: "item", RunID: "run", LogicalID: "node", Execute: func(ctx context.Context) error {
		close(entered)
		select {
		case <-finish:
		case <-ctx.Done():
		}
		return nil
	}, OnComplete: func(error) { close(callback); <-release }}); err != nil {
		t.Fatal(err)
	}
	await(t, entered)
	s.CancelRun("run")
	close(finish)
	await(t, callback)
	s.ReleaseRun("run")
	snap := s.SnapshotNodePool()
	if snap.ActiveTaskCount != 0 || snap.QueuedTaskCount != 0 || snap.CallbackCount != 1 || len(snap.DrainingRunIDs) != 1 || snap.DrainingRunIDs[0] != "run" {
		t.Fatalf("callback not represented: %+v", snap)
	}
	if err := s.Submit(Task{RunID: "run", LogicalID: "late"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("producer reopened while callback drains: %v", err)
	}
}

func TestAutomaticWaiterIsAdmittedWithoutReplacingActivePlan(t *testing.T) {
	s := newLifecycleScheduler(t)
	entered, release := make(chan struct{}), make(chan struct{})
	releaseFirst := sync.OnceFunc(func() { close(release) })
	defer releaseFirst()
	if err := s.Submit(Task{RunID: "first", LogicalID: "node", Execute: func(ctx context.Context) error {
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
	var admitted bool
	completed := make(chan error, 1)
	if err := s.Submit(Task{RunID: "periodic", LogicalID: "node", Mode: EnqueueAutomatic, OnAdmit: func() error { admitted = true; return nil }, OnComplete: func(err error) { completed <- err }}); err != nil {
		t.Fatal(err)
	}
	if !admitted || s.QueuedCount() != 1 || s.ActiveCount() != 1 {
		t.Fatalf("same identity was not queued without consuming capacity: %+v", s.SnapshotNodePool())
	}
	select {
	case <-completed:
		t.Fatal("waiter completed before active plan released")
	default:
	}
	releaseFirst()
	select {
	case err := <-completed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("missing queued-plan completion")
	}
}
