package queue

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSchedulerParentCancellationClosesAdmissionAndJoinsTails(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := NewScheduler(Config{Context: parent, Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	producer, releaseProducer := s.ProducerContext(context.Background(), "producer")
	defer releaseProducer()
	started, cleanupEntered, releaseCleanup := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCleanup) }) }
	defer release()
	var finalized, completed atomic.Int32
	if err := s.Submit(Task{RunID: "active", LogicalID: "active", Execute: func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}, Finalize: func(error) error {
		close(cleanupEntered)
		<-releaseCleanup
		finalized.Add(1)
		return nil
	}, OnComplete: func(error) { completed.Add(1) }}); err != nil {
		t.Fatal(err)
	}
	await(t, started)
	if err := s.Submit(Task{RunID: "queued", LogicalID: "queued", Execute: func(context.Context) error {
		t.Error("queued plan executed after parent cancellation")
		return nil
	}, Finalize: func(error) error { finalized.Add(1); return nil }, OnComplete: func(error) { completed.Add(1) }}); err != nil {
		t.Fatal(err)
	}
	cancel()
	await(t, cleanupEntered)
	await(t, producer.Done())
	if !errors.Is(context.Cause(producer), ErrSchedulerClosed) {
		t.Fatalf("producer lost scheduler-close cause: %v", context.Cause(producer))
	}
	if err := s.Submit(Task{RunID: "late"}); !errors.Is(err, ErrSchedulerClosed) {
		t.Fatalf("parent cancellation left admission open: %v", err)
	}
	if s.ActiveCount() != 1 {
		t.Fatal("parent cancellation released node before its cleanup")
	}
	drainCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- s.Drain(drainCtx) }()
	select {
	case err := <-done:
		t.Fatalf("Drain skipped cleanup: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if finalized.Load() != 2 || completed.Load() != 2 {
		t.Fatalf("tails finalized=%d completed=%d", finalized.Load(), completed.Load())
	}
	if snapshot := s.SnapshotNodePool(); !snapshot.Closed || snapshot.ActiveTaskCount+snapshot.QueuedTaskCount+snapshot.CallbackCount != 0 {
		t.Fatalf("parent shutdown did not drain: %+v", snapshot)
	}
}

func TestSchedulerCancelledParentRejectsBeforeAdmission(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	s, err := NewScheduler(Config{Context: parent, Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Submit(Task{OnAdmit: func() error { t.Error("pre-cancelled parent admitted writes"); return nil }}); !errors.Is(err, ErrSchedulerClosed) {
		t.Fatalf("pre-cancelled parent: %v", err)
	}
}

func TestSchedulerParentCancellationDuringAdmissionHasNoOwnedCallback(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := NewScheduler(Config{Context: parent, Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.Submit(Task{RunID: "partial-plan", OnAdmit: func() error { cancel(); return nil },
		Execute:    func(context.Context) error { t.Error("cancelled admission executed"); return nil },
		OnComplete: func(error) { t.Error("rejected admission invoked completion") }})
	if !errors.Is(err, ErrSchedulerClosed) {
		t.Fatalf("cancelled during admission: %v", err)
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := s.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if snapshot := s.SnapshotNodePool(); snapshot.ActiveTaskCount+snapshot.QueuedTaskCount+snapshot.CallbackCount != 0 {
		t.Fatalf("rejected admission retained ownership: %+v", snapshot)
	}
}
