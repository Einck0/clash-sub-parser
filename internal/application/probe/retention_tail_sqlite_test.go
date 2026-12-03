package probe_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/queue"
)

// Force retirement while a real accepted producer still owns its persistence
// tail. The DNS snapshot barrier starts no worker/network and is event-driven.
func TestCancelledProducerPersistsCurrentResultAfterHistoryRetirement(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct_periodic=%t", direct), func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("retired-tail"))
			node, err := f.nodes.GetByLogicalID(f.ctx, "retired-tail")
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			accepted := now.Add(-2 * time.Hour)
			if err := f.observations.Create(f.ctx, &domain.ProbeObservation{ID: "prior-success", ProbeRunID: "prior-retired", NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ConnectionRevision: &node.ConnectionRevision, ObservedAt: now.Add(-3 * time.Hour), LatencyMS: 77}); err != nil {
				t.Fatal(err)
			}
			scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer scheduler.Drain(context.Background())
			manager := dnsruntime.NewManager(dnsruntime.LaunchOptions{})
			defer manager.Close(context.Background())
			entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs,
				probe.WithNodeScope(domain.NodeScopeAllAssets),
				probe.WithDNSRuntime(manager, func(ctx context.Context) (dnsruntime.Snapshot, error) {
					close(entered)
					<-ctx.Done()
					close(cancelled)
					<-release
					return dnsruntime.Snapshot{}, ctx.Err()
				}))
			service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler), probe.WithClock(func() time.Time { return accepted }))
			defer service.Shutdown(context.Background())
			command := probe.CreateRunCommand{Target: "selected", IdempotencyKey: "retired-tail", NodeLogicalIDs: []string{node.LogicalID}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Deadline: now.Add(time.Hour)}
			var run *domain.ProbeRun
			if direct {
				run = &domain.ProbeRun{ID: "retired-direct", IdempotencyKey: "retired-tail", ActorScope: "system:periodic-probe", State: domain.ProbeRunStateQueued, CreatedAt: accepted, UpdatedAt: accepted, DeadlineAt: command.Deadline}
				err = f.runs.Create(f.ctx, run)
			} else {
				run, err = service.Create(f.ctx, command)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
				scheduler.CancelRun(run.ID)
			}()
			done := make(chan error, 1)
			go func() {
				if direct {
					done <- runner.Run(f.ctx, run, command.NodeLogicalIDs, command.Kinds)
				} else {
					done <- service.TriggerRun(f.ctx, run.ID, nil, nil, nil)
				}
			}()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("producer never entered: %v", err)
			case <-f.ctx.Done():
				t.Fatal(f.ctx.Err())
			}
			for i := 0; i < 12; i++ {
				id := fmt.Sprintf("newer-%02d", i)
				stamp := now.Add(-time.Hour + time.Duration(i)*time.Second)
				if err := f.runs.Create(f.ctx, &domain.ProbeRun{ID: id, IdempotencyKey: id, ActorScope: "churn", State: domain.ProbeRunStateRunning, CreatedAt: stamp, UpdatedAt: stamp, DeadlineAt: command.Deadline}); err != nil {
					t.Fatal(err)
				}
				if err := f.runs.UpdateState(f.ctx, id, domain.ProbeRunStateSucceeded); err != nil {
					t.Fatal(err)
				}
			}
			cancelDone := make(chan error, 1)
			go func() { cancelDone <- service.Cancel(f.ctx, run.ID) }()
			select {
			case <-cancelled:
			case <-f.ctx.Done():
				t.Fatal("producer not cancelled")
			}
			if direct {
				// Foreign cancellation commits before its producer exits, and
				// therefore actually retires the child ledger at this barrier.
				var count int
				if err := f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM probe_run_items WHERE run_id=?`, run.ID).Scan(&count); err != nil || count != 0 {
					t.Fatalf("fixture did not retire item ledger: %d %v", count, err)
				}
			}
			close(release)
			select {
			case err := <-cancelDone:
				if err != nil {
					t.Fatalf("successful cancellation reported failure: %v", err)
				}
			case <-f.ctx.Done():
				t.Fatal("cancel did not join")
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) || errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("producer tail failed: %v", err)
				}
			case <-f.ctx.Done():
				t.Fatal("producer did not finish")
			}
			var headers, items int
			if err := f.db.QueryRowContext(f.ctx, `SELECT (SELECT COUNT(*) FROM probe_runs),(SELECT COUNT(*) FROM probe_run_items WHERE run_id=?)`, run.ID).Scan(&headers, &items); err != nil || headers != 10 || items != 0 {
				t.Fatalf("history cap/retired items=%d/%d %v", headers, items, err)
			}
			if _, err := f.runs.GetByID(f.ctx, run.ID); err == nil {
				t.Fatal("old full header was retained")
			}
			receipt, err := f.runs.GetByIdempotencyKey(f.ctx, run.ActorScope, run.IdempotencyKey)
			if err != nil || receipt.ID != run.ID || receipt.State != domain.ProbeRunStateCancelled || receipt.ProgressAvailable {
				t.Fatalf("missing terminal receipt: %+v %v", receipt, err)
			}
			latest, err := f.observations.ListLatestByNodes(f.ctx, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline})
			if err != nil {
				t.Fatal(err)
			}
			baseline := latest[node.LogicalID][domain.ProbeKindBaseline]
			health, latency := domain.EvaluateBaselineHealth(&baseline, node.ConnectionRevision, now, 0)
			if baseline.ProbeRunID != run.ID || baseline.Verdict != domain.VerdictSkipped || baseline.Attempt == nil || baseline.Attempt.Executed || baseline.Attempt.Reason != "cancelled" || health != domain.BaselineUnknown || latency {
				t.Fatalf("lost nonexecution/current result: %+v health=%s latency=%t", baseline, health, latency)
			}
			if !direct {
				replay, err := service.Create(f.ctx, command)
				if err != nil || replay.ID != run.ID || replay.State != domain.ProbeRunStateCancelled {
					t.Fatalf("cancel replay=%+v %v", replay, err)
				}
			}
		})
	}
}
