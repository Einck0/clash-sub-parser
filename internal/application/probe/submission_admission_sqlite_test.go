package probe_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
)

type failingStartRepository struct {
	domain.ProbeRunRepository
	domain.ProbePlannedRunRepository
	domain.ProbeItemRepository
	failStart   atomic.Bool
	failOutcome atomic.Bool
}

func (r *failingStartRepository) UpdateState(ctx context.Context, id string, state domain.ProbeRunState) error {
	if state == domain.ProbeRunStateRunning && r.failStart.Load() {
		return errors.New("synthetic start write failure")
	}
	return r.ProbeRunRepository.UpdateState(ctx, id, state)
}
func (r *failingStartRepository) UpdateOutcome(ctx context.Context, id string, state domain.ProbeRunState, reason string) error {
	if r.failOutcome.Load() {
		return errors.New("synthetic outcome write failure")
	}
	return r.ProbeRunRepository.(domain.ProbeRunOutcomeRepository).UpdateOutcome(ctx, id, state, reason)
}

func TestAdmissionStartWriteFailureIsVisibleAndRetainsSnapshotUntilTerminal(t *testing.T) {
	for _, persistUnavailable := range []bool{false, true} {
		t.Run(map[bool]string{false: "failure saved", true: "storage remains unavailable"}[persistUnavailable], func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("a"))
			repo := &failingStartRepository{ProbeRunRepository: f.runs, ProbePlannedRunRepository: f.runs.(domain.ProbePlannedRunRepository), ProbeItemRepository: f.runs.(domain.ProbeItemRepository)}
			repo.failStart.Store(true)
			repo.failOutcome.Store(persistUnavailable)
			scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1, QueueSize: 2})
			if err != nil {
				t.Fatal(err)
			}
			defer scheduler.Close()
			var dials atomic.Int32
			runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, repo, probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
				dials.Add(1)
				return mockHTTPClient(http.StatusNoContent, "", nil), nil, nil
			}))
			service := probe.NewService(repo, probe.WithRunner(runner), probe.WithScheduler(scheduler))
			run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "start-fails", NodeLogicalIDs: []string{"a"}})
			if err != nil {
				t.Fatal(err)
			}
			err = service.StartRun(f.ctx, run.ID, nil, nil)
			requireSubmissionError(t, err, "execution_start_failed")
			problem, _ := domain.AsDomainError(err)
			if problem.Details["run_id"] != run.ID || dials.Load() != 0 {
				t.Fatalf("failure lost request identity or executed: %+v dials=%d", problem, dials.Load())
			}
			got, err := service.Get(f.ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !persistUnavailable {
				if got.State != domain.ProbeRunStateFailed || got.FailureReason != "execution_start_failed" || got.Progress.Failed != 1 {
					t.Fatalf("start failure not persisted: %+v", got)
				}
			} else {
				if got.State != domain.ProbeRunStateQueued || got.ExecutionNote != "execution_start_failed" {
					t.Fatalf("unconfirmed start should retain a queryable local diagnosis: %+v", got)
				}
				repo.failStart.Store(false)
				repo.failOutcome.Store(false)
				if err := service.TriggerRun(f.ctx, run.ID, nil, nil, nil); err != nil {
					t.Fatalf("sole accepted snapshot was lost: %v", err)
				}
				if dials.Load() != 1 {
					t.Fatalf("retry dials=%d", dials.Load())
				}
			}
		})
	}
}

func TestForeignCancellationBeforeStartReleasesOnlyKnownLocalController(t *testing.T) {
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode("a"))
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets))
	owner := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	foreign := probe.NewService(f.runs, probe.WithScheduler(scheduler))
	run, err := owner.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "foreign-cancel", NodeLogicalIDs: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := foreign.Cancel(f.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := owner.StartRun(f.ctx, run.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if snapshot := scheduler.SnapshotNodePool(); len(snapshot.DrainingRunIDs) != 0 {
		t.Fatalf("unstarted local controller leaked cancellation admission: %+v", snapshot)
	}
	got, err := owner.Get(f.ctx, run.ID)
	if err != nil || got.State != domain.ProbeRunStateCancelled {
		t.Fatalf("foreign terminal was reopened: %+v %v", got, err)
	}
}

func TestNormalizedRiskSaveFailureRemainsBoundToItsCompletedItem(t *testing.T) {
	const nodeA = "node_aaaaaaaaaaaaaaaa"
	const nodeB = "node_bbbbbbbbbbbbbbbb"
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode(nodeA), submissionNode(nodeB))
	seedProviderSettings(t, f.db, "scamalytics", "v1")
	riskRepo := sqlite.NewIPRiskObservationRepository(f.db)
	const saveFailure = "synthetic normalized risk write failure for b"
	if _, err := f.db.ExecContext(f.ctx, `CREATE TRIGGER reject_normalized_risk_b BEFORE INSERT ON ip_risk_observations
		WHEN NEW.node_logical_id='node_bbbbbbbbbbbbbbbb'
		BEGIN SELECT RAISE(ABORT, 'synthetic normalized risk write failure for b'); END;`); err != nil {
		t.Fatal(err)
	}
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 2, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets),
		probe.WithIPRiskProviderSettingsRepository(sqlite.NewIPRiskProviderSettingsRepository(f.db)),
		probe.WithIPRiskObservationRepository(riskRepo))
	service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "all", IdempotencyKey: "risk-save", Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk}})
	if err != nil {
		t.Fatal(err)
	}
	// Enter the real append boundary with controlled scored observations. This
	// fixture executes no provider; a settings seed satisfies only the FK.
	if err := f.runs.UpdateState(f.ctx, run.ID, domain.ProbeRunStateRunning); err != nil {
		t.Fatal(err)
	}
	ledger := f.runs.(domain.ProbeItemRepository)
	var runErr error
	for _, nodeID := range []string{nodeA, nodeB} {
		for _, state := range []string{"queued", "running"} {
			if err := ledger.TransitionItem(f.ctx, domain.ProbeItemID(run.ID, nodeID, domain.ProbeKindIPRisk), state, ""); err != nil {
				t.Fatal(err)
			}
		}
		node, err := f.nodes.GetByLogicalID(f.ctx, nodeID)
		if err != nil {
			t.Fatal(err)
		}
		obs := controlledRiskObservation(run, *node, domain.VerdictAvailable, "15% low", "scamalytics_scored")
		runErr = errors.Join(runErr, probe.PersistObservationForTest(runner, f.ctx, obs))
	}
	if runErr == nil || !strings.Contains(runErr.Error(), saveFailure) || probe.ExecutionFailureReasonForTest(runErr) != "risk_result_save_failed" {
		t.Fatalf("normalized risk save failure for b was hidden: %v", runErr)
	}
	items, total, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
	if err != nil || total != 4 {
		t.Fatalf("items=%+v total=%d %v", items, total, err)
	}
	var riskItems, baselineItems int
	for _, item := range items {
		if item.Kind == domain.ProbeKindBaseline {
			// This test enters the append boundary directly; it never runs the
			// pipeline. Admission's prerequisite must remain untouched and
			// must not inherit another kind's result or storage error.
			baselineItems++
			if item.State != "pending" || item.ObservationID != nil || item.Verdict != nil || item.ResultError != "" {
				t.Fatalf("direct risk append changed prerequisite: %+v", item)
			}
			continue
		}
		if item.Kind != domain.ProbeKindIPRisk {
			t.Fatalf("unexpected planned kind: %+v", item)
		}
		riskItems++
		if item.State != "completed" || item.ObservationID == nil || item.Verdict == nil || *item.Verdict != domain.VerdictAvailable || item.ObservationReason != "scamalytics_scored" {
			t.Fatalf("successful risk observation was lost: %+v; execution error=%v", item, runErr)
		}
		if item.NodeLogicalID == nodeB && item.ResultError != "risk_result_save_failed" || item.NodeLogicalID == nodeA && item.ResultError != "" {
			t.Fatalf("risk failure attributed to the wrong node: %+v; execution error=%v", item, runErr)
		}
	}
	if riskItems != 2 || baselineItems != 2 {
		t.Fatalf("wrong per-kind item population: risk=%d baseline=%d", riskItems, baselineItems)
	}
	persisted, count, err := riskRepo.List(f.ctx, domain.IPRiskObservationFilter{})
	if err != nil || count != 1 || len(persisted) != 1 || persisted[0].NodeLogicalID != nodeA || persisted[0].Status != domain.IPRiskStatusAvailable || persisted[0].Score == nil || *persisted[0].Score != 15 {
		t.Fatalf("a-side real normalized save did not succeed: rows=%+v count=%d read error=%v execution error=%v", persisted, count, err, runErr)
	}
}
