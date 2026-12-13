package dnsruntime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
)

func TestManagerCancelledInitializationRetainsReapReservation(t *testing.T) {
	m := NewManager(LaunchOptions{})
	entered, cancelled, reaped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m.start = func(ctx context.Context, _ dnsplan.Plan, _ LaunchOptions) (*Generation, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-reaped
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	var reapOnce sync.Once
	finishReap := func() { reapOnce.Do(func() { close(reaped) }) }
	t.Cleanup(func() { cancel(); finishReap(); _ = m.Close(context.Background()) })
	result := make(chan error, 1)
	go func() {
		_, err := m.Acquire(ctx, func(context.Context) (Snapshot, error) {
			return Snapshot{Plan: dnsplan.Compile(domain.DefaultDNSSettings(), dnsplan.Options{})}, nil
		})
		result <- err
	}()
	<-entered
	cancel()
	<-cancelled
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("caller cancellation waited for owned cleanup")
	}
	m.mu.Lock()
	live := len(m.entries)
	m.mu.Unlock()
	if live != 1 {
		t.Fatal("unreaped worker lost its reservation")
	}
	closedCtx, stop := context.WithCancel(context.Background())
	stop()
	if err := m.Close(closedCtx); !errors.Is(err, context.Canceled) {
		t.Fatal("shutdown fabricated reap completion")
	}
	finishReap()
	deadline, finish := context.WithTimeout(context.Background(), time.Second)
	defer finish()
	if err := m.Close(deadline); err != nil {
		t.Fatal(err)
	}
}
