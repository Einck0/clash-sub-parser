package probe_test

import (
	"context"
	"errors"
	"fmt"
	"io"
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

type oneNodeRiskSaveFailure struct {
	domain.IPRiskObservationRepository
	failure error
	nodeID  string
}

func (r oneNodeRiskSaveFailure) Create(ctx context.Context, observation *domain.IPRiskObservation) error {
	if observation.NodeLogicalID == r.nodeID {
		return r.failure
	}
	return r.IPRiskObservationRepository.Create(ctx, observation)
}

func TestNormalizedRiskSaveFailureRemainsBoundToItsCompletedItem(t *testing.T) {
	const nodeA = "node_aaaaaaaaaaaaaaaa"
	const nodeB = "node_bbbbbbbbbbbbbbbb"
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode(nodeA), submissionNode(nodeB))
	seedProviderSettings(t, f.db, "scamalytics", "v1")
	riskRepo := sqlite.NewIPRiskObservationRepository(f.db)
	saveErr := errors.New("synthetic normalized risk write failure for b")
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 2, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets),
		probe.WithIPRiskObservationRepository(oneNodeRiskSaveFailure{IPRiskObservationRepository: riskRepo, failure: saveErr, nodeID: nodeB}),
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			return &http.Client{Transport: probeMockRoundTripper(func(req *http.Request) (*http.Response, error) {
				var body string
				switch req.URL.Host + req.URL.Path {
				case "cloudflare.com/cdn-cgi/trace":
					body = "ip=198.51.100.1\nloc=HK\ncolo=HKG\n"
				case "scamalytics.com/ip/198.51.100.1":
					body = "<html>IP Fraud Risk API\nLine 1\nLine 2\nLine 3\n\"score\": \"15\",\n\"risk\": \"low\"\n</html>"
				default:
					return nil, fmt.Errorf("unexpected risk fixture request: %s", req.URL)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}, nil, nil
		}))
	service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "all", IdempotencyKey: "risk-save", Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk}})
	if err != nil {
		t.Fatal(err)
	}
	runErr := service.TriggerRun(f.ctx, run.ID, nil, nil, nil)
	if !errors.Is(runErr, saveErr) {
		t.Fatalf("normalized risk save failure for b was hidden: %v", runErr)
	}
	items, total, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
	if err != nil || total != 2 {
		t.Fatalf("items=%+v total=%d %v", items, total, err)
	}
	for _, item := range items {
		if item.State != "completed" || item.ObservationID == nil || item.Verdict == nil || *item.Verdict != domain.VerdictAvailable || item.ObservationReason != "scamalytics_scored" {
			t.Fatalf("successful risk observation was lost: %+v; execution error=%v", item, runErr)
		}
		if item.NodeLogicalID == nodeB && item.ResultError != "risk_result_save_failed" || item.NodeLogicalID == nodeA && item.ResultError != "" {
			t.Fatalf("risk failure attributed to the wrong node: %+v; execution error=%v", item, runErr)
		}
	}
	persisted, count, err := riskRepo.List(f.ctx, domain.IPRiskObservationFilter{})
	if err != nil || count != 1 || len(persisted) != 1 || persisted[0].NodeLogicalID != nodeA || persisted[0].Status != domain.IPRiskStatusAvailable || persisted[0].Score == nil || *persisted[0].Score != 15 {
		t.Fatalf("a-side real normalized save did not succeed: rows=%+v count=%d read error=%v execution error=%v", persisted, count, err, runErr)
	}
}
