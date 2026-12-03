package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestNodePlansSerializeIdentityWithoutDiscardOrSlotWait(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 2, QueueSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	defer s.Close()
	started := make(chan string, 3)
	firstRelease, otherRelease := make(chan struct{}), make(chan struct{})
	submit := func(run, node string, kinds []domain.ProbeKind, hold <-chan struct{}) {
		t.Helper()
		err := s.Submit(Task{ID: run, RunID: run, LogicalID: node, Kinds: kinds, Mode: EnqueueAutomatic, Context: ctx,
			Execute: func(ctx context.Context) error {
				started <- run
				if hold != nil {
					select {
					case <-hold:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			}})
		if err != nil {
			t.Fatal(err)
		}
	}
	await := func(want string) {
		t.Helper()
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("started %s, want %s", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	submit("first", "same", []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}, firstRelease)
	await("first")
	submit("second", "same", []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindAI}, nil)
	submit("other", "other", []domain.ProbeKind{domain.ProbeKindBaseline}, otherRelease)
	await("other")
	if s.ActiveCount() != 2 || s.QueuedCount() != 1 {
		t.Fatalf("busy identity consumed a slot: %+v", s.SnapshotNodePool())
	}
	close(firstRelease)
	await("second")
	close(otherRelease)
	if err := s.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if snapshot := s.SnapshotNodePool(); snapshot.ActiveTaskCount+snapshot.QueuedTaskCount+snapshot.CallbackCount != 0 {
		t.Fatalf("not drained: %+v", snapshot)
	}
}

func TestSameIdentityQueuedCancellationPreservesActiveOwner(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 2, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	if err := s.Submit(Task{ID: "owner", RunID: "owner", LogicalID: "same", Execute: func(ctx context.Context) error {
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
	completed := make(chan error, 1)
	if err := s.Submit(Task{ID: "waiting", RunID: "waiting", LogicalID: "same", Kinds: []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindAI}, Execute: func(context.Context) error { t.Error("cancelled same-identity waiter executed"); return nil }, OnComplete: func(err error) { completed <- err }}); err != nil {
		t.Fatal(err)
	}
	s.CancelRun("waiting")
	select {
	case err := <-completed:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("queued cancellation failed to join")
	}
	if s.ActiveCount() != 1 || s.GetNodePoolState("same") != "probing" {
		t.Fatalf("waiter cancellation released foreign owner: %+v", s.SnapshotNodePool())
	}
}

func TestNodeSlotIncludesPersistenceAndCleanupTail(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	defer s.Close()
	tail := make(chan struct{})
	tailEntered := make(chan struct{})
	second := make(chan struct{})
	err = s.Submit(Task{ID: "first", RunID: "first", LogicalID: "first", Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Context: ctx, Execute: func(ctx context.Context) error {
		close(tailEntered)
		select {
		case <-tail:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-tailEntered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := s.Submit(Task{ID: "second", RunID: "second", LogicalID: "second", Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Context: ctx, Execute: func(context.Context) error { close(second); return nil }}); err != nil {
		t.Fatal(err)
	}
	if s.ActiveCount() != 1 || s.QueuedCount() != 1 {
		t.Fatal("tail did not retain slot")
	}
	select {
	case <-second:
		t.Fatal("second node entered before cleanup")
	default:
	}
	close(tail)
	select {
	case <-second:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := s.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}
