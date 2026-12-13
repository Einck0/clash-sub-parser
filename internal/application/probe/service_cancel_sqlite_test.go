package probe_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

type cancelBaselineBarrier struct {
	domain.ProbeObservationRepository
	persisted chan struct{}
	once      sync.Once
}

func (r *cancelBaselineBarrier) Create(ctx context.Context, obs *domain.ProbeObservation) error {
	if err := r.ProbeObservationRepository.Create(ctx, obs); err != nil {
		return err
	}
	if obs.NodeLogicalID == "bad" && obs.Kind == domain.ProbeKindBaseline {
		r.once.Do(func() { close(r.persisted) })
	}
	return nil
}

// Unlike direct scheduler cancellation, Service.Cancel used to seal the run
// first. The SQL trigger would then erase established dependency reasons. Use
// both real service execution entries and capture items before that terminal SQL.
func TestServiceCancelJoinsItemPersistenceBeforeRunTerminal(t *testing.T) {
	for _, entry := range []string{"TriggerRun", "StartRun"} {
		for _, outcome := range []string{"failed-response", "client-build-failure", "no-conclusion"} {
			t.Run(entry+"/"+outcome, func(t *testing.T) {
				f := newSubmissionFixture(t)
				f.seed(t, submissionNode("good"), submissionNode("bad"))
				if _, err := f.db.ExecContext(f.ctx, `
					CREATE TABLE service_terminal_items (id TEXT, state TEXT, reason TEXT);
					CREATE TRIGGER snapshot_service_items BEFORE UPDATE OF state ON probe_runs
					WHEN NEW.state IN ('succeeded','failed','cancelled','expired')
					BEGIN
					 INSERT INTO service_terminal_items SELECT id,state,reason FROM probe_run_items WHERE run_id=NEW.id;
					END;`); err != nil {
					t.Fatal(err)
				}
				scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 2, QueueSize: 4})
				if err != nil {
					t.Fatal(err)
				}
				entered := make(chan struct{})
				var enterOnce sync.Once
				var goodBaseline, badBaseline, goodGeo, forbidden atomic.Int32
				barrier := &cancelBaselineBarrier{ProbeObservationRepository: f.observations, persisted: make(chan struct{})}
				runner := probe.NewDefaultRunner(f.nodes, barrier, scheduler, f.runs,
					probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithPlatforms([]string{"claude"}),
					probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
						if node.LogicalID == "bad" {
							if outcome == "client-build-failure" {
								return nil, nil, probe.ErrClientBuildFailed
							}
							if outcome == "no-conclusion" {
								enterOnce.Do(func() { close(entered) })
								<-ctx.Done()
								return nil, nil, ctx.Err()
							}
						}
						return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
							if req.URL.Path == "/generate_204" {
								code := http.StatusNoContent
								if node.LogicalID == "bad" {
									badBaseline.Add(1)
									code = http.StatusServiceUnavailable
								} else {
									goodBaseline.Add(1)
								}
								return &http.Response{StatusCode: code, Header: make(http.Header), Body: http.NoBody, Request: req}, nil
							}
							if node.LogicalID == "good" && req.URL.Host == "api.ip.sb" {
								goodGeo.Add(1)
								// Cross-node barriers no longer exist in production. Wait on
								// this test's actual saved bad-baseline evidence instead.
								select {
								case <-barrier.persisted:
								case <-req.Context().Done():
									return nil, req.Context().Err()
								}
								enterOnce.Do(func() { close(entered) })
								<-req.Context().Done()
								return nil, req.Context().Err()
							}
							forbidden.Add(1)
							t.Errorf("unexpected dependent request: node=%s host=%s", node.LogicalID, req.URL.Host)
							return nil, errors.New("unexpected dependent request")
						})}, nil, nil
					}))
				service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
				t.Cleanup(func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := service.Shutdown(ctx); err != nil {
						t.Error("producer cleanup:", err)
					}
					if err := scheduler.Drain(ctx); err != nil {
						t.Error("scheduler cleanup:", err)
					}
				})
				ids := []string{"good", "bad"}
				if outcome == "no-conclusion" {
					ids = []string{"bad"}
				}
				run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "service-cancel", NodeLogicalIDs: ids, Kinds: []domain.ProbeKind{domain.ProbeKindGeo, domain.ProbeKindAI}})
				if err != nil {
					t.Fatal(err)
				}
				var executionDone chan error
				if entry == "StartRun" {
					if err := service.StartRun(f.ctx, run.ID, nil, nil); err != nil {
						t.Fatal(err)
					}
				} else {
					executionDone = make(chan error, 1)
					go func() { executionDone <- service.TriggerRun(f.ctx, run.ID, nil, nil, nil) }()
				}
				select {
				case <-entered:
				case <-f.ctx.Done():
					t.Fatal("producer did not reach controlled cancellation point:", f.ctx.Err())
				}
				if outcome != "no-conclusion" {
					// The test transport joins bad-baseline persistence explicitly;
					// good Geo no longer implies a production-wide baseline barrier.
					items, _, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
					if err != nil {
						t.Fatal(err)
					}
					foundFailure := false
					for _, item := range items {
						if item.NodeLogicalID == "bad" && item.Kind == domain.ProbeKindBaseline {
							foundFailure = item.State == "completed" && item.Verdict != nil && *item.Verdict == domain.VerdictError && item.ObservationID != nil
						}
					}
					if !foundFailure {
						t.Fatalf("fixture has no persisted failed baseline: %+v", items)
					}
				}
				if err := service.Cancel(f.ctx, run.ID); err != nil {
					t.Fatal(err)
				}
				if executionDone != nil {
					select {
					case err := <-executionDone:
						if !errors.Is(err, context.Canceled) {
							t.Fatalf("TriggerRun result=%v, want actual cancellation", err)
						}
					case <-f.ctx.Done():
						t.Fatal("TriggerRun producer still alive after Cancel returned")
					}
				}
				stored, err := service.Get(f.ctx, run.ID)
				wantProgress := domain.ProbeProgress{Total: 6, Completed: 3, Skipped: 2, Cancelled: 1}
				if outcome == "no-conclusion" {
					wantProgress = domain.ProbeProgress{Total: 3, Cancelled: 3}
				}
				if err != nil || stored.State != domain.ProbeRunStateCancelled || stored.Progress == nil || *stored.Progress != wantProgress {
					t.Fatalf("cancelled run lost item attribution: %+v error=%v want=%+v", stored, err, wantProgress)
				}
				items, total, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
				if err != nil || total != wantProgress.Total || len(items) != wantProgress.Total {
					t.Fatalf("items=%+v total=%d error=%v", items, total, err)
				}
				var snapshotCount int
				if err := f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM service_terminal_items`).Scan(&snapshotCount); err != nil || snapshotCount != wantProgress.Total {
					t.Fatalf("terminal snapshots=%d want=%d error=%v", snapshotCount, wantProgress.Total, err)
				}
				for _, item := range items {
					state, reason := "completed", ""
					if outcome == "no-conclusion" || item.NodeLogicalID == "good" && item.Kind == domain.ProbeKindAI {
						state, reason = "cancelled", "cancelled"
					} else if item.NodeLogicalID == "bad" && item.Kind != domain.ProbeKindBaseline {
						state, reason = "skipped", "dependency_skipped"
					}
					var beforeState, beforeReason string
					if err := f.db.QueryRowContext(f.ctx, `SELECT state,reason FROM service_terminal_items WHERE id=?`, item.ID).Scan(&beforeState, &beforeReason); err != nil {
						t.Fatal(err)
					}
					if item.State != state || item.Reason != reason || beforeState != state || beforeReason != reason {
						t.Fatalf("item=%+v before terminal=%s/%s want=%s/%s", item, beforeState, beforeReason, state, reason)
					}
					if state != "completed" && (item.ObservationID != nil || item.Verdict != nil) {
						t.Fatalf("unexecuted item invented response evidence: %+v", item)
					}
					if reason == "dependency_skipped" {
						requireSubmissionError(t, f.runs.(domain.ProbeItemRepository).TransitionItem(f.ctx, item.ID, "cancelled", "cancelled"), "item_terminal_or_out_of_order")
						if _, err := f.db.ExecContext(f.ctx, `UPDATE probe_run_items SET state='cancelled',reason='cancelled' WHERE id=?`, item.ID); err == nil {
							t.Fatalf("SQL terminal guard permitted dependency rewrite: %+v", item)
						}
					}
				}
				rows, err := f.observations.ListByRun(f.ctx, run.ID)
				wantRows := 3 // two baselines and the actually interrupted Geo request
				if outcome == "no-conclusion" {
					wantRows = 1 // explicit unexecuted baseline, no invented dependencies
				}
				if err != nil || len(rows) != wantRows {
					t.Fatalf("observations=%+v error=%v want=%d", rows, err, wantRows)
				}
				for _, row := range rows {
					if row.Kind == domain.ProbeKindGeo && (row.Attempt == nil || row.Attempt.Reason != "cancelled") {
						t.Fatalf("interrupted Geo lost its real cancellation evidence: %+v", row)
					}
					if outcome == "no-conclusion" && (row.Kind != domain.ProbeKindBaseline || row.Attempt == nil || row.Attempt.Executed || row.Attempt.Reason != "cancelled") {
						t.Fatalf("control stop invented failed baseline conclusion: %+v", row)
					}
				}
				if forbidden.Load() != 0 || outcome == "no-conclusion" && (goodBaseline.Load()+badBaseline.Load()+goodGeo.Load() != 0) || outcome != "no-conclusion" && (goodBaseline.Load() != 1 || goodGeo.Load() != 1) {
					t.Fatalf("unexpected calls: good baseline=%d bad baseline=%d geo=%d forbidden=%d", goodBaseline.Load(), badBaseline.Load(), goodGeo.Load(), forbidden.Load())
				}
				wantBadBaseline := int32(0)
				if outcome == "failed-response" {
					wantBadBaseline = 1
				}
				if badBaseline.Load() != wantBadBaseline {
					t.Fatalf("bad-node HTTP baseline calls=%d want=%d", badBaseline.Load(), wantBadBaseline)
				}
				if err := service.Cancel(f.ctx, run.ID); err != nil {
					t.Fatalf("cancel retry lost idempotency: %v", err)
				}
				if err := service.Shutdown(f.ctx); err != nil {
					t.Fatal("service still owns a live producer:", err)
				}
				if err := scheduler.Drain(f.ctx); err != nil {
					t.Fatal(err)
				}
				if snapshot := scheduler.SnapshotNodePool(); snapshot.QueueNodesCount != 0 || snapshot.ActiveTaskCount != 0 || snapshot.QueuedTaskCount != 0 {
					t.Fatalf("cancelled producer/queue leaked resources: %+v", snapshot)
				}
			})
		}
	}
}
