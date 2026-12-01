package probe

import (
	"context"
	"errors"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/queue"
)

func TestDirectProducerCancellationInterruptsDNSAdmissionBeforeSubmit(t *testing.T) {
	runs := &memoryRuns{items: map[string]domain.ProbeRun{}}
	nodes := &memoryNodeRepo{nodes: []domain.Node{{LogicalID: "waiting-dns", Protocol: domain.ProtocolHTTP, Server: "fixture.invalid", Port: 8080, Active: true, ConnectionRevision: 1}}}
	observations := newMemoryObsRepo()
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Drain(context.Background())
	manager := dnsruntime.NewManager(dnsruntime.LaunchOptions{})
	defer manager.Close(context.Background())
	entered := make(chan struct{})
	runner := NewDefaultRunner(nodes, observations, scheduler, runs, WithDNSRuntime(manager, func(ctx context.Context) (dnsruntime.Snapshot, error) {
		close(entered)
		<-ctx.Done()
		return dnsruntime.Snapshot{}, ctx.Err()
	}))
	run := &domain.ProbeRun{ID: "direct-periodic-dns", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
	if err := runs.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(context.Background(), run, []string{"waiting-dns"}, []domain.ProbeKind{domain.ProbeKindBaseline})
	}()
	<-entered
	// A periodic/direct producer has no Service runController. Queue cancellation
	// must still interrupt the real producer before any task has been submitted.
	scheduler.CancelRun(run.ID)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DNS admission outlived cancellation")
	}
	baseline := latestDNSObservation(t, observations, "waiting-dns")
	if baseline.Attempt == nil || baseline.Attempt.Executed || baseline.Attempt.Reason != "cancelled" {
		t.Fatal("cancelled admission fabricated execution")
	}
}
