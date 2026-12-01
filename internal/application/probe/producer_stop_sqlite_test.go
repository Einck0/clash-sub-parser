package probe_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/queue"
)

// Run cancellation owns its terminal items; scheduler loss without that action
// is an execution failure. Exercise the real service, ledger and terminal writes
// while DNS admission is blocked before any worker/network/task is started.
func TestProducerStopCausePreservesSQLiteRunAndItemOwnership(t *testing.T) {
	for _, explicitCancel := range []bool{false, true} {
		name := "scheduler-lost"
		if explicitCancel {
			name = "user-cancel-before-scheduler-close"
		}
		t.Run(name, func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("stop-cause-node"))
			scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer scheduler.Drain(context.Background())
			manager := dnsruntime.NewManager(dnsruntime.LaunchOptions{})
			defer manager.Close(context.Background())
			entered := make(chan struct{})
			runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs,
				probe.WithNodeScope(domain.NodeScopeAllAssets),
				probe.WithDNSRuntime(manager, func(ctx context.Context) (dnsruntime.Snapshot, error) {
					close(entered)
					<-ctx.Done()
					return dnsruntime.Snapshot{}, ctx.Err()
				}))
			service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
			defer service.Shutdown(context.Background())
			run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "stop-cause", NodeLogicalIDs: []string{"stop-cause-node"}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}})
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- service.TriggerRun(f.ctx, run.ID, nil, nil, nil) }()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("producer did not reach DNS admission: %v", err)
			case <-f.ctx.Done():
				t.Fatal(f.ctx.Err())
			}
			if explicitCancel {
				if err := service.Cancel(f.ctx, run.ID); err != nil {
					t.Fatal(err)
				}
			}
			_ = scheduler.Close()
			wantErr, wantRun, wantItem, wantReason := error(queue.ErrSchedulerClosed), domain.ProbeRunStateFailed, "skipped", "scheduler_closed"
			if explicitCancel {
				wantErr, wantRun, wantItem, wantReason = context.Canceled, domain.ProbeRunStateCancelled, "cancelled", "cancelled"
			}
			select {
			case err := <-done:
				if !errors.Is(err, wantErr) {
					t.Fatalf("producer result=%v want %v", err, wantErr)
				}
				if !explicitCancel && errors.Is(err, context.Canceled) {
					t.Fatal("lost scheduler was disguised as user cancellation")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("producer did not stop")
			}
			stored, err := f.runs.GetByID(f.ctx, run.ID)
			if err != nil || stored.State != wantRun {
				t.Fatalf("run=%+v err=%v want %s", stored, err, wantRun)
			}
			if !explicitCancel && stored.FailureReason != "scheduler_closed" {
				t.Fatalf("lost execution failure reason: %+v", stored)
			}
			items, count, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 10)
			if err != nil || count != 1 || len(items) != 1 || items[0].State != wantItem || items[0].Reason != wantReason || items[0].ObservationID != nil {
				t.Fatalf("terminal item ownership changed: %+v err=%v", items, err)
			}
			observations, err := f.observations.ListByRun(f.ctx, run.ID)
			if err != nil || len(observations) != 1 || observations[0].Attempt == nil || observations[0].Attempt.Executed || observations[0].Attempt.Reason != wantReason {
				t.Fatalf("missing honest non-executed baseline: %+v err=%v", observations, err)
			}
		})
	}
}
