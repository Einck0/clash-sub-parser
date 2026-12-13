package queue

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type deterministicClock struct {
	mu  sync.Mutex
	now time.Time
}

func newDeterministicClock(start time.Time) *deterministicClock {
	return &deterministicClock{now: start}
}
func (c *deterministicClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *deterministicClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}
func (c *deterministicClock) Set(t time.Time) { c.mu.Lock(); defer c.mu.Unlock(); c.now = t }

func TestDeterministicClockDoesNotSuppressAcceptedPlans(t *testing.T) {
	clock := newDeterministicClock(time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC))
	s, err := NewScheduler(Config{Concurrency: 2, Clock: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var calls atomic.Int32
	for gen := 0; gen < 10; gen++ {
		if err := s.Submit(Task{RunID: fmt.Sprint(gen), LogicalID: "same", Execute: func(context.Context) error { calls.Add(1); return nil }}); err != nil {
			t.Fatal(err)
		}
		s.Wait()
	}
	if calls.Load() != 10 || !s.SnapshotNodePool().ObservedAt.Equal(clock.Now()) {
		t.Fatal("clock suppressed work or changed snapshot time")
	}
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRepeatedCloseAndDrainIdempotence(t *testing.T) {
	s := newLifecycleScheduler(t)
	var completed atomic.Int32
	for i := 0; i < 5; i++ {
		if err := s.Submit(Task{LogicalID: fmt.Sprint(i), OnComplete: func(error) { completed.Add(1) }}); err != nil {
			t.Fatal(err)
		}
	}
	s.Wait()
	for i := 0; i < 5; i++ {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if err := s.Drain(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := s.Drain(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if completed.Load() != 5 {
		t.Fatalf("callbacks=%d", completed.Load())
	}
}

func TestCallbackReenteringWaitAndCloseWithDeterministicClock(t *testing.T) {
	clock := newDeterministicClock(time.Now())
	s, err := NewScheduler(Config{Concurrency: 2, Clock: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := s.Submit(Task{LogicalID: "reentrant", OnComplete: func(error) { s.Wait(); _ = s.Close(); close(done) }}); err != nil {
		t.Fatal(err)
	}
	await(t, done)
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}
