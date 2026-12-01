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

func TestProducerStopCauseInterruptsDNSAdmissionBeforeSubmit(t *testing.T) {
	for _, action := range []string{"cancel-run", "close-scheduler", "cancel-parent", "shutdown-service"} {
		t.Run(action, func(t *testing.T) {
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
			parent, cancelParent := context.WithCancel(context.Background())
			defer cancelParent()
			service := NewService(runs, WithRunner(runner), WithScheduler(scheduler))
			done := make(chan error, 1)
			go func() {
				if action == "shutdown-service" {
					done <- service.TriggerRun(parent, run.ID, []string{"waiting-dns"}, []domain.ProbeKind{domain.ProbeKindBaseline}, nil)
					return
				}
				done <- runner.Run(parent, run, []string{"waiting-dns"}, []domain.ProbeKind{domain.ProbeKindBaseline})
			}()
			<-entered
			wantError, wantState, wantReason := error(context.Canceled), domain.ProbeRunStateCancelled, "cancelled"
			switch action {
			case "cancel-run":
				// A direct periodic producer has no Service controller or task yet.
				scheduler.CancelRun(run.ID)
			case "close-scheduler":
				_ = scheduler.Close()
				wantError, wantState, wantReason = queue.ErrSchedulerClosed, domain.ProbeRunStateFailed, "scheduler_closed"
			case "cancel-parent":
				cancelParent()
				_ = scheduler.Close() // later closure must not replace explicit cancel
			case "shutdown-service":
				stopCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
				defer stop()
				if err := service.Shutdown(stopCtx); err != nil {
					t.Fatal(err)
				}
				_ = scheduler.Close()
			}
			select {
			case err := <-done:
				if !errors.Is(err, wantError) {
					t.Fatalf("producer result=%v, want %v", err, wantError)
				}
				if action == "close-scheduler" && errors.Is(err, context.Canceled) {
					t.Fatal("scheduler loss was relabeled as explicit cancellation")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("DNS admission outlived producer stop")
			}
			stored, err := runs.GetByID(context.Background(), run.ID)
			if err != nil || stored.State != wantState {
				t.Fatalf("stored run=%+v err=%v, want %s", stored, err, wantState)
			}
			baseline := latestDNSObservation(t, observations, "waiting-dns")
			if baseline.Attempt == nil || baseline.Attempt.Executed || baseline.Attempt.Reason != wantReason {
				t.Fatalf("wrong unexecuted evidence: %+v", baseline.Attempt)
			}
		})
	}
}
