package probe_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

func TestSubmissionHistoryCountCannotShortenIdempotencyWindow(t *testing.T) {
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode("retained"))
	now := time.Now().UTC()
	clock := now.Add(-23 * time.Hour)
	runner := probe.NewDefaultRunner(f.nodes, f.observations, nil, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets))
	service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithClock(func() time.Time { return clock }))
	command := probe.CreateRunCommand{IdempotencyKey: "within-24h", Target: "selected", NodeLogicalIDs: []string{"retained"}, Deadline: now.Add(time.Hour)}
	first, err := service.Create(f.ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Execute(f.ctx, first.ID, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	clock = now
	for i := 0; i < 15; i++ {
		later := command
		later.IdempotencyKey = fmt.Sprintf("later-%03d", i)
		run, err := service.Create(f.ctx, later)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Execute(f.ctx, run.ID, func(context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.runs.PruneHistory(f.ctx, domain.DefaultProbeHistoryLimit); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.GetByID(f.ctx, first.ID); err == nil {
		t.Fatal("same-day full history was not pruned")
	}
	var headers, receipts int
	if err := f.db.QueryRowContext(f.ctx, `SELECT (SELECT COUNT(*) FROM probe_runs),(SELECT COUNT(*) FROM probe_run_receipts)`).Scan(&headers, &receipts); err != nil || headers != 10 || receipts != 6 {
		t.Fatalf("history/identity counts=%d/%d err=%v", headers, receipts, err)
	}
	// Recreate the Service so the proof depends on SQLite, not an in-memory key.
	restarted := probe.NewService(f.runs, probe.WithRunner(runner))
	replay, err := restarted.Create(f.ctx, command)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("24h identity lost: %+v %v", replay, err)
	}
	changed := command
	changed.Kinds = []domain.ProbeKind{domain.ProbeKindGeo}
	_, err = restarted.Create(f.ctx, changed)
	requireSubmissionError(t, err, "idempotency_payload_conflict")
	if replay.ProgressAvailable || replay.Progress != nil || !replay.IsTerminal() {
		t.Fatalf("receipt invented a plan or active work: %+v", replay)
	}
	// A receipt also closes the database-level competing-acceptor path.
	duplicate := *first
	duplicate.ID = "competing-replay"
	requireSubmissionError(t, f.runs.Create(f.ctx, &duplicate), "probe_run_exists")
	// Expire the bounded identity, not the already-retired execution header.
	if _, err := f.db.ExecContext(f.ctx, `UPDATE probe_run_receipts SET created_at=?,updated_at=? WHERE id=?`, now.Add(-25*time.Hour).Format(time.RFC3339Nano), now.Add(-25*time.Hour).Format(time.RFC3339Nano), first.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.PruneHistory(f.ctx, domain.DefaultProbeHistoryLimit); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.GetByIdempotencyKey(f.ctx, "default", command.IdempotencyKey); err == nil {
		t.Fatal("expired submission receipt was not pruned")
	}
}

type semanticFailingObservations struct {
	domain.ProbeObservationRepository
}

func (r semanticFailingObservations) Create(ctx context.Context, observation *domain.ProbeObservation) error {
	if observation.Kind == domain.ProbeKindGeo {
		return errors.New("synthetic storage failure")
	}
	return r.ProbeObservationRepository.Create(ctx, observation)
}

func TestAcceptedRunDistinguishesMeasurementFromExecutionFailure(t *testing.T) {
	for _, storageFailure := range []bool{false, true} {
		t.Run(fmt.Sprintf("storageFailure=%t", storageFailure), func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("healthy"), submissionNode("unreachable"))
			scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 2, QueueSize: 4})
			if err != nil {
				t.Fatal(err)
			}
			defer scheduler.Close()
			observations := f.observations
			if storageFailure {
				observations = semanticFailingObservations{observations}
			}
			runner := probe.NewDefaultRunner(f.nodes, observations, scheduler, f.runs,
				probe.WithNodeScope(domain.NodeScopeAllAssets),
				probe.WithNodeDialer(func(_ context.Context, n domain.Node) (*http.Client, func() error, error) {
					if n.LogicalID == "unreachable" {
						return mockHTTPClient(0, "", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}), nil, nil
					}
					return mockHTTPClient(http.StatusNoContent, "", nil), nil, nil
				}))
			service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
			command := probe.CreateRunCommand{Target: "selected", IdempotencyKey: "semantics", NodeLogicalIDs: []string{"healthy", "unreachable"}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}}
			if storageFailure {
				command.NodeLogicalIDs = []string{"healthy"}
				command.Kinds = append(command.Kinds, domain.ProbeKindGeo)
			}
			run, err := service.Create(f.ctx, command)
			if err != nil {
				t.Fatal(err)
			}
			err = service.TriggerRun(f.ctx, run.ID, nil, nil, nil)
			if (err != nil) != storageFailure {
				t.Fatalf("execution error=%v storageFailure=%t", err, storageFailure)
			}
			got, err := service.Get(f.ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			items, total, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
			if err != nil || total != 2 {
				t.Fatalf("items=%+v total=%d err=%v", items, total, err)
			}
			for _, item := range items {
				if item.Kind == domain.ProbeKindBaseline && item.NodeLogicalID == "healthy" && (item.State != "completed" || item.Verdict == nil || *item.Verdict != domain.VerdictAvailable || item.ObservationID == nil) {
					t.Fatalf("healthy result overwritten: %+v", item)
				}
				if !storageFailure && item.NodeLogicalID == "unreachable" && (item.State != "completed" || item.Verdict == nil || *item.Verdict != domain.VerdictError || item.ObservationReason != "connection_refused") {
					t.Fatalf("unavailable measurement became execution failure: %+v", item)
				}
				if storageFailure && item.Kind == domain.ProbeKindGeo && (item.State != "failed" || item.Reason != "observation_save_failed" || item.ObservationID != nil) {
					t.Fatalf("lost save failure reason: %+v", item)
				}
			}
			if storageFailure {
				if got.State != domain.ProbeRunStateFailed || got.FailureReason != "observation_save_failed" || got.Progress.Completed != 1 || got.Progress.Failed != 1 {
					t.Fatalf("partial failure=%+v", got)
				}
				// A terminal retry cannot erase its specific reason.
				if err := f.runs.UpdateState(f.ctx, run.ID, domain.ProbeRunStateFailed); err != nil {
					t.Fatal(err)
				}
				reloaded, err := probe.NewService(f.runs).Get(f.ctx, run.ID)
				if err != nil || reloaded.FailureReason != got.FailureReason {
					t.Fatalf("restart lost reason: %+v %v", reloaded, err)
				}
			} else if got.State != domain.ProbeRunStateSucceeded || got.Progress.Completed != 2 || got.FailureReason != "" {
				t.Fatalf("measurement should complete successfully: %+v", got)
			}
		})
	}
}
