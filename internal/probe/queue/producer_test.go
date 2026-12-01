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
