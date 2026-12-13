package queue

import (
	"clash-sub-parser/internal/domain"
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestSchedulerRunFairnessAndPerRunLimit(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 4, RunConcurrency: 1, QueueSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	entered := make(chan string, 8)
	release := make(chan struct{})
	var completed atomic.Int32
	for _, run := range []string{"bulk", "other"} {
		for i := 0; i < 4; i++ {
			run := run
			if err := s.Submit(Task{RunID: run, LogicalID: fmt.Sprintf("%s-%d", run, i), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Execute: func(ctx context.Context) error {
				entered <- run
				select {
				case <-release:
				case <-ctx.Done():
				}
				completed.Add(1)
				return nil
			}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	first := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case run := <-entered:
			first[run] = true
		case <-time.After(time.Second):
			t.Fatal("competing run starved")
		}
	}
	if !first["bulk"] || !first["other"] || s.ActiveCount() != 2 {
		t.Fatalf("run shares=%v snapshot=%+v", first, s.SnapshotNodePool())
	}
	close(release)
	s.Wait()
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if completed.Load() != 8 {
		t.Fatalf("active run completion=%d", completed.Load())
	}
}

func TestSchedulerIdleWorkConservingAndMultiRunFairness(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 4, QueueSize: 32})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	started := make(chan string, 32)
	releases := make(chan struct{}, 32)
	submit := func(run string, i int) {
		t.Helper()
		if err := s.Submit(Task{RunID: run, LogicalID: fmt.Sprintf("%s-%d", run, i), Execute: func(ctx context.Context) error {
			started <- run
			select {
			case <-releases:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 8; i++ {
		submit("bulk", i)
	}
	for i := 0; i < 4; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("single run did not fill C")
		}
	}
	if s.ActiveCount() != 4 {
		t.Fatal("idle capacity withheld")
	}
	for i := 0; i < 3; i++ {
		submit("other", i)
	}
	// Free the original four slots. RR must give the late run a turn while
	// existing bulk plans remain, without preempting those already executing.
	for i := 0; i < 4; i++ {
		releases <- struct{}{}
	}
	seenOther := false
	for i := 0; i < 4; i++ {
		select {
		case run := <-started:
			seenOther = seenOther || run == "other"
		case <-time.After(time.Second):
			t.Fatal("released capacity not reused")
		}
	}
	if !seenOther {
		t.Fatal("late run starved behind bulk backlog")
	}
	for i := 0; i < 16; i++ {
		releases <- struct{}{}
	}
	s.Wait()
	if s.PeakActiveCount() != 4 {
		t.Fatal("node bound not respected")
	}
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulerNodeReservationsAreReleasedWithoutHistory(t *testing.T) {
	s := newLifecycleScheduler(t)
	for i := 0; i < 40; i++ {
		if err := s.SubmitWithContext(context.Background(), Task{LogicalID: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	s.Wait()
	snap := s.SnapshotNodePool()
	if snap.ActiveTaskCount != 0 || snap.QueuedTaskCount != 0 || snap.QueueNodesCount != 0 || len(snap.Tasks) != 0 {
		t.Fatalf("completed identities retained: %+v", snap)
	}
}

func TestCompletionCallbackMayReenterWaitAndClose(t *testing.T) {
	s := newLifecycleScheduler(t)
	done := make(chan struct{})
	if err := s.Submit(Task{RunID: "reenter", LogicalID: "node", OnComplete: func(error) { s.Wait(); _ = s.Close(); close(done) }}); err != nil {
		t.Fatal(err)
	}
	await(t, done)
}

func TestCancelRunCompletesQueuedTasksExactlyOnce(t *testing.T) {
	s, err := NewScheduler(Config{Concurrency: 1, QueueSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	started := make(chan struct{})
	var completed atomic.Int32
	for i := 0; i < 3; i++ {
		i := i
		if err := s.Submit(Task{RunID: "cancel", LogicalID: fmt.Sprint(i), Execute: func(ctx context.Context) error {
			if i == 0 {
				close(started)
				<-ctx.Done()
			}
			return ctx.Err()
		}, OnComplete: func(error) { completed.Add(1) }}); err != nil {
			t.Fatal(err)
		}
	}
	await(t, started)
	s.CancelRun("cancel")
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if completed.Load() != 3 || s.ActiveCount() != 0 || s.QueuedCount() != 0 {
		t.Fatalf("callbacks=%d pool=%+v", completed.Load(), s.SnapshotNodePool())
	}
}
