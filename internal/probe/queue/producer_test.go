package queue

import (
	"context"
	"errors"
	"testing"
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
}
