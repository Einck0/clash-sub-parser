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
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/queue"
)

type countingProbeSettings struct {
	domain.SettingsRepository
	reads   atomic.Int32
	seconds atomic.Int32
}

func (s *countingProbeSettings) Get(context.Context) (*domain.Settings, error) {
	s.reads.Add(1)
	return &domain.Settings{ProbeTimeoutSeconds: int(s.seconds.Load())}, nil
}

func TestRunnerFreezesTimeoutOncePerRun(t *testing.T) {
	runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("node-%d", i)
		nodes.items[id] = domain.Node{LogicalID: id, Protocol: domain.ProtocolSS, Active: true}
	}
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	settings := &countingProbeSettings{}
	settings.seconds.Store(4)
	var requests atomic.Int32
	runner := probe.NewDefaultRunner(nodes, observations, sched, runs, probe.WithSettingsRepository(settings), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
		// A construction-time timeout must not cap the run's frozen setting.
		return &http.Client{Timeout: time.Second, Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			requests.Add(1)
			// Changing the setting while requests execute only affects the next run.
			settings.seconds.Store(9)
			deadline, ok := req.Context().Deadline()
			remaining := time.Until(deadline)
			want := 4 * time.Second
			if settings.reads.Load() == 2 {
				want = 9 * time.Second
			}
			if !ok || remaining > want || remaining < want-time.Second {
				t.Errorf("task timeout=%s want approximately %s", remaining, want)
			}
			status, body := http.StatusOK, ""
			if req.URL.Path == "/generate_204" {
				status = http.StatusNoContent
			} else if strings.Contains(req.URL.Path, "geoip") {
				body = `{"ip":"203.0.113.1","country_code":"US"}`
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		})}, nil, nil
	}))
	for i := 0; i < 2; i++ {
		run := stageRun(fmt.Sprintf("timeout-%d", i))
		run.IdempotencyKey = run.ID
		if err := runs.Create(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		if err := runner.Run(context.Background(), run, nil, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}); err != nil {
			t.Fatal(err)
		}
		if got := settings.reads.Load(); got != int32(i+1) {
			t.Fatalf("settings reads=%d, runs=%d", got, i+1)
		}
	}
	if requests.Load() != 32 {
		t.Fatalf("requests=%d want 32", requests.Load())
	}
	t.Logf("settings_reads=%d tasks=%d", settings.reads.Load(), requests.Load())
}

type failingEvidenceRepository struct {
	*memoryObservations
	failKind domain.ProbeKind
	err      error
	calls    atomic.Int32
}

func (r *failingEvidenceRepository) Create(ctx context.Context, obs *domain.ProbeObservation) error {
	if obs.Kind == r.failKind {
		r.calls.Add(1)
		return r.err
	}
	return r.memoryObservations.Create(ctx, obs)
}

type failingRiskEvidence struct {
	domain.IPRiskObservationRepository
	err error
}

func (r *failingRiskEvidence) Create(context.Context, *domain.IPRiskObservation) error { return r.err }

func TestRunnerDoesNotSucceedWhenEvidenceCannotBeSaved(t *testing.T) {
	for _, scenario := range []string{"executed", "dependency_skipped", "risk_prerequisite"} {
		t.Run(scenario, func(t *testing.T) {
			runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
			nodes.items["node"] = domain.Node{LogicalID: "node", Protocol: domain.ProtocolSS, Active: true}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: 4})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()
			saveErr := errors.New("synthetic evidence write failure")
			failed := &failingEvidenceRepository{memoryObservations: observations, failKind: domain.ProbeKindBaseline, err: saveErr}
			var repo domain.ProbeObservationRepository = failed
			kinds := []domain.ProbeKind{domain.ProbeKindBaseline}
			opts := []probe.DefaultRunnerOption{probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
				return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Path != "/generate_204" {
						t.Errorf("unexpected dependent request to %s", req.URL)
						return nil, errors.New("unexpected dependent request")
					}
					code := http.StatusNoContent
					if scenario == "dependency_skipped" {
						code = http.StatusServiceUnavailable
					}
					return &http.Response{StatusCode: code, Body: http.NoBody, Request: req}, nil
				})}, nil, nil
			})}
			if scenario == "dependency_skipped" {
				failed.failKind = domain.ProbeKindAI
				kinds = append(kinds, domain.ProbeKindAI)
			}
			if scenario == "risk_prerequisite" {
				failed.failKind = domain.ProbeKindIPRisk
				kinds = []domain.ProbeKind{domain.ProbeKindIPRisk}
			}
			runner := probe.NewDefaultRunner(nodes, repo, sched, runs, opts...)
			run := stageRun("write-failure")
			if err := runs.Create(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			if err := runner.Run(context.Background(), run, []string{"node"}, kinds); !errors.Is(err, saveErr) {
				t.Fatalf("Run error=%v want persistence failure", err)
			}
			stored, err := runs.GetByID(context.Background(), run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.State != domain.ProbeRunStateFailed {
				t.Fatalf("persisted run state=%s", stored.State)
			}
			if scenario == "executed" && failed.calls.Load() != 1 {
				t.Fatalf("executed result was replaced with synthetic skipped evidence: writes=%d", failed.calls.Load())
			}
			if scenario == "risk_prerequisite" {
				rows, err := observations.ListByRun(context.Background(), run.ID)
				if err != nil || len(rows) != 1 {
					t.Fatalf("expected only saved baseline evidence, got %+v: %v", rows, err)
				}
				baseline := requireFixtureObservationByKind(t, rows, domain.ProbeKindBaseline)
				// The original prerequisite write and both missing-item tails
				// retry the failed unexecuted evidence. No failed write is marked
				// saved; the executed branch above must still write exactly once.
				if baseline.Verdict != domain.VerdictAvailable || failed.calls.Load() != 3 {
					t.Fatalf("risk prerequisite persistence attempts: baseline=%+v writes=%d want=3", baseline, failed.calls.Load())
				}
			}
		})
	}
}

func TestNormalizedRiskPersistenceFailureRetainsSavedObservation(t *testing.T) {
	ctx := context.Background()
	runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
	saveErr := errors.New("synthetic normalized risk write failure")
	runner := probe.NewDefaultRunner(nodes, observations, nil, runs,
		probe.WithIPRiskObservationRepository(&failingRiskEvidence{err: saveErr}))
	run := stageRun("normalized-risk-write-failure")
	obs := controlledRiskObservation(run, domain.Node{LogicalID: "node_aaaaaaaaaaaaaaaa"}, domain.VerdictAvailable, "15% low", "scamalytics_scored")
	err := probe.PersistObservationForTest(runner, ctx, obs)
	if !errors.Is(err, saveErr) || probe.ExecutionFailureReasonForTest(err) != "risk_result_save_failed" {
		t.Fatalf("normalized failure lost: %v", err)
	}
	rows, err := observations.ListByRun(ctx, run.ID)
	if err != nil || len(rows) != 1 || rows[0].ID != obs.ID || rows[0].Verdict != domain.VerdictAvailable {
		t.Fatalf("independent successful observation lost: %+v %v", rows, err)
	}
}

type closedEvidenceBody struct {
	io.Reader
	closed chan struct{}
}

func (b *closedEvidenceBody) Close() error { close(b.closed); return nil }

func TestRunnerPreservesCompletedPlatformEvidenceOnSiblingInterruption(t *testing.T) {
	for _, interruption := range []error{platform.ErrBodyBudget, context.Canceled, context.DeadlineExceeded} {
		t.Run(interruption.Error(), func(t *testing.T) {
			runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
			nodes.items["node"] = domain.Node{LogicalID: "node", Protocol: domain.ProtocolSS, Active: true}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: 4})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()
			restrictedComplete := make(chan struct{})
			runner := probe.NewDefaultRunner(nodes, observations, sched, runs, probe.WithPlatforms([]string{"gemini", "claude"}), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
				return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Path == "/generate_204" {
						return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
					}
					if req.URL.Host == "claude.ai" {
						select {
						case <-restrictedComplete:
							return nil, interruption
						case <-req.Context().Done():
							return nil, req.Context().Err()
						}
					}
					return &http.Response{StatusCode: 403, Header: make(http.Header), Body: &closedEvidenceBody{Reader: strings.NewReader(""), closed: restrictedComplete}, Request: req}, nil
				})}, nil, nil
			}))
			run := stageRun("sibling-interrupted")
			if err := runs.Create(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			_ = runner.Run(context.Background(), run, []string{"node"}, []domain.ProbeKind{domain.ProbeKindAI})
			rows, err := observations.ListByRun(context.Background(), run.ID)
			if err != nil || len(rows) != 2 {
				t.Fatalf("expected baseline and AI observations, got %d: %v", len(rows), err)
			}
			ai := requireFixtureObservationByKind(t, rows, domain.ProbeKindAI)
			gemini := ai.Platforms["gemini"]
			if gemini.Verdict != domain.VerdictRestricted || gemini.Reason != "access_restricted" {
				t.Fatalf("completed restriction overwritten: %+v", gemini)
			}
			if ai.Verdict != domain.VerdictRestricted {
				t.Fatalf("aggregate=%s want restricted", ai.Verdict)
			}
		})
	}
}

func TestRunnerNetflixEmptyCDNPersistsInterruptedFallback(t *testing.T) {
	for _, tc := range []struct {
		name            string
		err             error
		verdict         domain.ProbeVerdict
		reason          string
		aggregateReason string
	}{
		{"cancel", context.Canceled, domain.VerdictSkipped, "cancelled", "not_executed"},
		{"budget", platform.ErrBodyBudget, domain.VerdictSkipped, "budget_not_executed", "not_executed"},
		{"deadline", context.DeadlineExceeded, domain.VerdictError, "deadline_exceeded", "detection_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
			nodes.items["node"] = domain.Node{LogicalID: "node", Protocol: domain.ProtocolSS, Active: true}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: 4})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()
			runner := probe.NewDefaultRunner(nodes, observations, sched, runs, probe.WithPlatforms([]string{"netflix"}), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
				return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Path == "/generate_204" {
						return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
					}
					if req.URL.Host == "api.fast.com" {
						return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"targets":[]}`)), Request: req}, nil
					}
					return nil, tc.err
				})}, nil, nil
			}))
			run := stageRun("netflix-interruption")
			if err := runs.Create(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			_ = runner.Run(context.Background(), run, []string{"node"}, []domain.ProbeKind{domain.ProbeKindStreaming})
			rows, err := observations.ListByRun(context.Background(), run.ID)
			if err != nil || len(rows) != 2 {
				t.Fatalf("expected baseline and streaming observations, got %d: %v", len(rows), err)
			}
			row := requireFixtureObservationByKind(t, rows, domain.ProbeKindStreaming)
			cap := row.Platforms["netflix"]
			if cap.Verdict != tc.verdict || cap.Reason != tc.reason {
				t.Fatalf("platform=%+v want %s/%s", cap, tc.verdict, tc.reason)
			}
			if row.Verdict != tc.verdict || row.Attempt == nil || row.Attempt.Reason != tc.aggregateReason {
				t.Fatalf("persisted aggregate=%+v want %s/%s", row, tc.verdict, tc.aggregateReason)
			}
		})
	}
}

func TestRunnerEmptyPlatformSelectionIsSkipped(t *testing.T) {
	runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
	nodes.items["node"] = domain.Node{LogicalID: "node", Protocol: domain.ProtocolSS, Active: true}
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	runner := probe.NewDefaultRunner(nodes, observations, sched, runs, probe.WithPlatforms([]string{}), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
		return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/generate_204" {
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
			}
			t.Error("unselected platform requested")
			return nil, errors.New("unexpected request")
		})}, nil, nil
	}))
	run := stageRun("empty-selection")
	if err := runs.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if err := runner.Run(context.Background(), run, []string{"node"}, []domain.ProbeKind{domain.ProbeKindAI, domain.ProbeKindStreaming}); err != nil {
		t.Fatal(err)
	}
	rows, err := observations.ListByRun(context.Background(), run.ID)
	if err != nil || len(rows) != 3 {
		t.Fatalf("expected baseline, AI and streaming observations, got %d: %v", len(rows), err)
	}
	for _, kind := range []domain.ProbeKind{domain.ProbeKindAI, domain.ProbeKindStreaming} {
		row := requireFixtureObservationByKind(t, rows, kind)
		if row.Verdict != domain.VerdictSkipped || row.Attempt == nil || row.Attempt.Reason != "no_platforms_selected" {
			t.Fatalf("empty selection: %+v", row)
		}
	}
}

func requireFixtureObservationByKind(t *testing.T, rows []domain.ProbeObservation, kind domain.ProbeKind) domain.ProbeObservation {
	t.Helper()
	for _, row := range rows {
		if row.Kind == kind {
			return row
		}
	}
	t.Fatalf("missing %s observation in %+v", kind, rows)
	return domain.ProbeObservation{}
}
