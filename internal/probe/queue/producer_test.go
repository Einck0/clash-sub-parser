package queue

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestProducerCancellationCoversPreSubmitAndLateAdmission(t *testing.T) {
	s := newLifecycleScheduler(t)
	first, done := s.ProducerContext(context.Background(), "run")
	other, otherDone := s.ProducerContext(context.Background(), "other")
	defer otherDone()
	s.CancelRun("run")
	if !errors.Is(first.Err(), context.Canceled) || other.Err() != nil {
		t.Fatal("producer cancellation lost or crossed run boundary")
	}
	late, lateDone := s.ProducerContext(context.Background(), "run")
	if !errors.Is(late.Err(), context.Canceled) {
		t.Fatal("cancel tombstone admitted late producer")
	}
	lateDone()
	done()
	s.ReleaseRun("run")
	next, nextDone := s.ProducerContext(context.Background(), "run")
	defer nextDone()
	if next.Err() != nil {
		t.Fatal("completed producer did not release admission")
	}
	s.Close()
	if !errors.Is(other.Err(), context.Canceled) || !errors.Is(next.Err(), context.Canceled) {
		t.Fatal("scheduler close failed to cancel producers")
	}
	if !errors.Is(context.Cause(other), ErrSchedulerClosed) || !errors.Is(context.Cause(next), ErrSchedulerClosed) {
		t.Fatal("scheduler closure lost its distinct admission failure cause")
	}
}

func TestProducerCausePrecedesTaskCancellation(t *testing.T) {
	for _, action := range []string{"cancel", "close"} {
		t.Run(action, func(t *testing.T) {
			s := newLifecycleScheduler(t)
			producer, release := s.ProducerContext(context.Background(), "run")
			defer release()
			started := make(chan struct{})
			finalized := make(chan error, 1)
			// An independent task context makes the scheduler's direct cancel
			// observable, rather than relying on parent-context propagation.
			if err := s.Submit(Task{RunID: "run", Execute: func(ctx context.Context) error {
				close(started)
				<-ctx.Done()
				return ctx.Err()
			}, Finalize: func(error) error {
				finalized <- context.Cause(producer)
				return nil
			}}); err != nil {
				t.Fatal(err)
			}
			await(t, started)
			var causeAtCancel error
			var cancelCalls int
			s.mu.Lock()
			// Producers must not share this unordered worker registry. Check
			// that invariant as well as cause visibility at the real callback.
			if count := len(s.runCancels["run"]); count != 1 {
				s.mu.Unlock()
				t.Fatalf("worker cancellation entries=%d want 1", count)
			}
			for id, cancel := range s.runCancels["run"] {
				s.runCancels["run"][id] = func() {
					cancelCalls++
					causeAtCancel = context.Cause(producer)
					cancel()
				}
			}
			s.mu.Unlock()
			want := error(context.Canceled)
			if action == "close" {
				want = ErrSchedulerClosed
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				s.CancelRun("run")
			}
			if cancelCalls != 1 || !errors.Is(causeAtCancel, want) {
				t.Fatalf("worker cancel calls=%d producer cause=%v want %v", cancelCalls, causeAtCancel, want)
			}
			select {
			case cause := <-finalized:
				if !errors.Is(cause, want) {
					t.Fatalf("finalizer saw producer cause=%v want %v", cause, want)
				}
			case <-time.After(time.Second):
				t.Fatal("cancelled worker did not finalize")
			}
		})
	}
}

func TestProducerContextRetainsFirstCausalStop(t *testing.T) {
	for _, scenario := range []string{"close-before-entry", "cancel-before-entry", "run-cancel-then-close", "parent-cancel-then-close", "deadline-then-close", "close-then-run-cancel"} {
		t.Run(scenario, func(t *testing.T) {
			s := newLifecycleScheduler(t)
			parent, cancelParent := context.WithCancel(context.Background())
			defer cancelParent()
			want := error(context.Canceled)
			switch scenario {
			case "close-before-entry":
				_ = s.Close()
				want = ErrSchedulerClosed
			case "cancel-before-entry":
				s.CancelRun("run")
				_ = s.Close()
			case "deadline-then-close":
				var cancelDeadline context.CancelFunc
				parent, cancelDeadline = context.WithDeadline(context.Background(), time.Unix(1, 0))
				defer cancelDeadline()
				want = context.DeadlineExceeded
			}
			producer, release := s.ProducerContext(parent, "run")
			defer release()
			switch scenario {
			case "run-cancel-then-close":
				s.CancelRun("run")
			case "parent-cancel-then-close":
				cancelParent()
			case "close-then-run-cancel":
				_ = s.Close()
				s.CancelRun("run")
				want = ErrSchedulerClosed
			}
			_ = s.Close()
			if !errors.Is(context.Cause(producer), want) {
				t.Fatalf("first stop cause=%v, want %v", context.Cause(producer), want)
			}
		})
	}
}
