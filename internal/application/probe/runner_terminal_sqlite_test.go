package probe_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

// A real SQL hook snapshots items immediately before the run terminal update.
// This detects reasons lost to probe_run_finish_items, even if a later write
// were to disguise the final ledger. Only outbound HTTP is substituted.
func TestRunnerPersistsDependencyItemsBeforeRunTerminal(t *testing.T) {
	for _, scenario := range []string{"manual", "periodic", "cancel", "deadline"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("good"), submissionNode("bad"))
			if _, err := f.db.ExecContext(f.ctx, `
				CREATE TABLE terminal_item_snapshot (id TEXT, state TEXT, reason TEXT);
				CREATE TRIGGER snapshot_items_before_run_terminal BEFORE UPDATE OF state ON probe_runs
				WHEN NEW.state IN ('succeeded','failed','cancelled','expired')
				BEGIN
				 INSERT INTO terminal_item_snapshot SELECT id,state,reason FROM probe_run_items WHERE run_id=NEW.id;
				END;`); err != nil {
				t.Fatal(err)
			}
			scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 2, QueueSize: 4})
			if err != nil {
				t.Fatal(err)
			}
			defer scheduler.Drain(f.ctx)
			geoEntered := make(chan struct{})
			var geoOnce sync.Once
			interrupted := scenario == "cancel" || scenario == "deadline"
			runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs,
				probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithPlatforms([]string{"claude"}),
				probe.WithNodeDialer(func(_ context.Context, node domain.Node) (*http.Client, func() error, error) {
					if node.LogicalID == "bad" {
						return mockHTTPClient(0, "", context.DeadlineExceeded), nil, nil
					}
					return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						status, body := http.StatusNoContent, ""
						if req.URL.Host == "api.ip.sb" {
							geoOnce.Do(func() { close(geoEntered) })
							if interrupted {
								<-req.Context().Done()
								return nil, req.Context().Err()
							}
							status, body = http.StatusOK, `{"ip":"203.0.113.1","country_code":"US"}`
						} else if req.URL.Host == "claude.ai" {
							status = http.StatusForbidden
						}
						return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
					})}, nil, nil
				}))
			ids := []string{"good", "bad"}
			kinds := []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo, domain.ProbeKindAI}
			run := &domain.ProbeRun{ID: "terminal-order", IdempotencyKey: "terminal-order", ActorScope: "system:periodic-probe", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
			execute := func() error { return runner.Run(f.ctx, run, ids, kinds) }
			if scenario == "manual" {
				service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
				defer service.Shutdown(context.Background())
				run, err = service.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "terminal-order", NodeLogicalIDs: ids, Kinds: kinds})
				if err != nil {
					t.Fatal(err)
				}
				execute = func() error { return service.TriggerRun(f.ctx, run.ID, nil, nil, nil) }
			} else {
				if scenario == "deadline" {
					run.DeadlineAt = time.Now().Add(2 * time.Second)
				}
				if err := f.runs.Create(f.ctx, run); err != nil {
					t.Fatal(err)
				}
			}
			done, producerDone := make(chan error, 1), make(chan struct{})
			go func() {
				defer close(producerDone)
				done <- execute()
			}()
			defer func() {
				_ = scheduler.Close()
				cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				select {
				case <-producerDone:
				case <-cleanupCtx.Done():
					t.Error("producer did not finish its persistence tail during cleanup")
				}
			}()
			select {
			case <-geoEntered:
			case <-f.ctx.Done():
				t.Fatal("healthy node did not advance past both baselines:", f.ctx.Err())
			}
			if scenario == "cancel" {
				// Cancel the live producer through the real scheduler, without an
				// external DB terminal write taking ownership of pending items.
				scheduler.CancelRun(run.ID)
			}
			wantRun, wantPending, wantReason := domain.ProbeRunStateSucceeded, "completed", ""
			var wantErr error
			if scenario == "cancel" {
				wantRun, wantPending, wantReason, wantErr = domain.ProbeRunStateCancelled, "cancelled", "cancelled", context.Canceled
			} else if scenario == "deadline" {
				wantRun, wantPending, wantReason, wantErr = domain.ProbeRunStateExpired, "expired", "deadline_exceeded", context.DeadlineExceeded
			}
			select {
			case err := <-done:
				if wantErr == nil && err != nil || wantErr != nil && !errors.Is(err, wantErr) {
					t.Fatalf("Run error=%v want %v", err, wantErr)
				}
			case <-f.ctx.Done():
				t.Fatal(f.ctx.Err())
			}
			if err := scheduler.Drain(f.ctx); err != nil {
				t.Fatal(err)
			}
			stored, err := f.runs.GetByID(f.ctx, run.ID)
			if err != nil || stored.State != wantRun || stored.Progress == nil {
				t.Fatalf("run=%+v err=%v want %s", stored, err, wantRun)
			}
			wantProgress := domain.ProbeProgress{Total: 6, Completed: 4, Skipped: 2}
			if scenario == "cancel" {
				wantProgress.Completed, wantProgress.Cancelled = 3, 1
			} else if scenario == "deadline" {
				wantProgress.Completed, wantProgress.Expired = 3, 1
			}
			if *stored.Progress != wantProgress {
				t.Fatalf("progress=%+v want %+v", stored.Progress, wantProgress)
			}
			ledger := f.runs.(domain.ProbeItemRepository)
			items, count, err := ledger.ListItems(f.ctx, run.ID, 1, 10)
			if err != nil || count != 6 || len(items) != 6 {
				t.Fatalf("items=%+v count=%d err=%v", items, count, err)
			}
			var snapshotCount int
			if err := f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM terminal_item_snapshot`).Scan(&snapshotCount); err != nil || snapshotCount != 6 {
				t.Fatalf("terminal write snapshots=%d want 6 err=%v", snapshotCount, err)
			}
			for _, item := range items {
				wantState, reason := "completed", ""
				if item.NodeLogicalID == "bad" && item.Kind != domain.ProbeKindBaseline {
					wantState, reason = "skipped", "dependency_skipped"
				} else if item.NodeLogicalID == "good" && item.Kind == domain.ProbeKindAI {
					wantState, reason = wantPending, wantReason
				}
				var beforeState, beforeReason string
				if err := f.db.QueryRowContext(f.ctx, `SELECT state,reason FROM terminal_item_snapshot WHERE id=?`, item.ID).Scan(&beforeState, &beforeReason); err != nil {
					t.Fatal(err)
				}
				if item.State != wantState || item.Reason != reason || beforeState != wantState || beforeReason != reason {
					t.Fatalf("item=%+v before terminal=%s/%s want %s/%s", item, beforeState, beforeReason, wantState, reason)
				}
				if wantState != "completed" {
					if item.ObservationID != nil || item.Verdict != nil || item.StartedAt != nil {
						t.Fatalf("unexecuted dependency or pending task fabricated evidence: %+v", item)
					}
					continue
				}
				if item.ObservationID == nil || item.Verdict == nil {
					t.Fatalf("executed item lost its observation: %+v", item)
				}
				obs, err := f.observations.GetByID(f.ctx, *item.ObservationID)
				if err != nil || obs.Attempt == nil || !obs.Attempt.Executed || obs.NodeLogicalID != item.NodeLogicalID || obs.Kind != item.Kind {
					t.Fatalf("observation=%+v item=%+v err=%v", obs, item, err)
				}
				if item.Kind == domain.ProbeKindBaseline {
					wantVerdict := domain.VerdictAvailable
					if item.NodeLogicalID == "bad" {
						wantVerdict = domain.VerdictError
					}
					if obs.Verdict != wantVerdict {
						t.Fatalf("baseline outcome was replaced: %+v", obs)
					}
				}
			}
			observations, err := f.observations.ListByRun(f.ctx, run.ID)
			if err != nil || len(observations) != wantProgress.Completed {
				t.Fatalf("observations=%+v err=%v want %d executed records", observations, err, wantProgress.Completed)
			}
			// Neither the repository nor SQL permits a late cancellation to
			// relabel completed evidence or a known dependency skip.
			for _, item := range items {
				if item.State == "completed" || item.Reason == "dependency_skipped" {
					requireSubmissionError(t, ledger.TransitionItem(f.ctx, item.ID, "cancelled", "cancelled"), "item_terminal_or_out_of_order")
					if _, err := f.db.ExecContext(f.ctx, `UPDATE probe_run_items SET state='cancelled',reason='cancelled' WHERE id=?`, item.ID); err == nil {
						t.Fatalf("SQL terminal guard allowed relabel: %+v", item)
					}
				}
			}
			if err := f.runs.UpdateState(f.ctx, run.ID, domain.ProbeRunStateRunning); err == nil {
				t.Fatal("terminal run was reopened")
			}
		})
	}
}

func TestRunnerSurfacesDependencyItemWriteFailure(t *testing.T) {
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode("bad"))
	// Fail at the real ledger write, after the failed baseline observation has
	// committed. Terminal reconciliation must not turn this into success.
	if _, err := f.db.ExecContext(f.ctx, `CREATE TRIGGER reject_dependency_item BEFORE UPDATE ON probe_run_items
		WHEN NEW.reason='dependency_skipped'
		BEGIN SELECT RAISE(ABORT, 'synthetic dependency item write failure'); END;`); err != nil {
		t.Fatal(err)
	}
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Drain(f.ctx)
	runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs,
		probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			return mockHTTPClient(0, "", context.DeadlineExceeded), nil, nil
		}))
	run := &domain.ProbeRun{ID: "dependency-write-failure", IdempotencyKey: "dependency-write-failure", ActorScope: "system:periodic-probe", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
	if err := f.runs.Create(f.ctx, run); err != nil {
		t.Fatal(err)
	}
	err = runner.Run(f.ctx, run, []string{"bad"}, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo})
	if err == nil || !strings.Contains(err.Error(), "synthetic dependency item write failure") {
		t.Fatalf("dependency write failure was hidden: %v", err)
	}
	stored, err := f.runs.GetByID(f.ctx, run.ID)
	if err != nil || stored.State != domain.ProbeRunStateFailed || stored.Progress == nil || *stored.Progress != (domain.ProbeProgress{Total: 2, Completed: 1, Failed: 1}) {
		t.Fatalf("failed persistence reported success or lost baseline: %+v err=%v", stored, err)
	}
	observations, err := f.observations.ListByRun(f.ctx, run.ID)
	if err != nil || len(observations) != 1 || observations[0].Kind != domain.ProbeKindBaseline || observations[0].Verdict != domain.VerdictError || observations[0].Attempt == nil || !observations[0].Attempt.Executed {
		t.Fatalf("baseline evidence replaced by failed cleanup: %+v err=%v", observations, err)
	}
}
