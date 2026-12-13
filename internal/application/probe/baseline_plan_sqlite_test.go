package probe_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

// A saved healthy baseline must never admit a single check. Exercise real
// acceptance, idempotent retry, the queue and SQLite's final execution ledger.
func TestSingleCheckPlanRequiresFreshBaselineDespiteSavedHealth(t *testing.T) {
	for _, kind := range []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo, domain.ProbeKindStreaming, domain.ProbeKindAI, domain.ProbeKindSpeed, domain.ProbeKindIPRisk} {
		t.Run(string(kind), func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("single-node"))
			node, err := f.nodes.GetByLogicalID(f.ctx, "single-node")
			if err != nil {
				t.Fatal(err)
			}
			prior := &domain.ProbeRun{ID: "prior", IdempotencyKey: "prior", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
			if err := f.runs.Create(f.ctx, prior); err != nil {
				t.Fatal(err)
			}
			if err := f.observations.Create(f.ctx, &domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: prior.ID, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ConnectionRevision: &node.ConnectionRevision, ObservedAt: time.Now().UTC().Add(-time.Minute)}); err != nil {
				t.Fatal(err)
			}
			scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer scheduler.Drain(f.ctx)
			var baselineCalls, dependentCalls atomic.Int32
			runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs,
				probe.WithNodeScope(domain.NodeScopeAllAssets),
				probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
					return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						if req.URL.Path == "/generate_204" {
							baselineCalls.Add(1)
						} else {
							dependentCalls.Add(1)
							t.Errorf("dependent request escaped failed fresh baseline: %s", req.URL.Path)
						}
						return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: http.NoBody, Request: req}, nil
					})}, nil, nil
				}))
			service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
			defer service.Shutdown(context.Background())
			command := probe.CreateRunCommand{Target: "selected", IdempotencyKey: "single", NodeLogicalIDs: []string{node.LogicalID}, Kinds: []domain.ProbeKind{kind}, ManualSpeed: kind == domain.ProbeKindSpeed}
			run, err := service.Create(f.ctx, command)
			if err != nil {
				t.Fatal(err)
			}
			wantTotal := 2
			if kind == domain.ProbeKindBaseline {
				wantTotal = 1
			}
			if run.Progress == nil || *run.Progress != (domain.ProbeProgress{Total: wantTotal, Pending: wantTotal}) {
				t.Fatalf("accepted denominator omits fresh prerequisite: %+v", run)
			}
			retry, err := service.Create(f.ctx, command)
			if err != nil || retry.ID != run.ID || retry.RequestFingerprint != run.RequestFingerprint {
				t.Fatalf("execution expansion changed request identity: %+v %v", retry, err)
			}
			if kind == domain.ProbeKindSpeed {
				mixed := command
				mixed.Kinds = []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindSpeed}
				_, err := service.Create(f.ctx, mixed)
				requireSubmissionError(t, err, "invalid_speed_target")
			}
			if err := service.TriggerRun(f.ctx, run.ID, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			if baselineCalls.Load() != 1 || dependentCalls.Load() != 0 {
				t.Fatalf("calls baseline=%d dependent=%d", baselineCalls.Load(), dependentCalls.Load())
			}
			stored, err := service.Get(f.ctx, run.ID)
			if err != nil || stored.State != domain.ProbeRunStateSucceeded || stored.Progress == nil || *stored.Progress != (domain.ProbeProgress{Total: wantTotal, Completed: 1, Skipped: wantTotal - 1}) {
				t.Fatalf("execution progress=%+v error=%v", stored, err)
			}
			items, total, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
			if err != nil || total != wantTotal || len(items) != wantTotal {
				t.Fatalf("items=%+v total=%d error=%v", items, total, err)
			}
			for _, item := range items {
				if item.Kind != domain.ProbeKindBaseline && (item.State != "skipped" || item.Reason != "dependency_skipped" || item.ObservationID != nil || item.StartedAt != nil) {
					t.Fatalf("nonexecution was not attributed to the fresh prerequisite: %+v", item)
				}
			}
			rows, err := f.observations.ListByRun(f.ctx, run.ID)
			if err != nil || len(rows) != 1 || rows[0].Kind != domain.ProbeKindBaseline || rows[0].Verdict != domain.VerdictError {
				t.Fatalf("failed fresh baseline lost or dependent evidence invented: %+v %v", rows, err)
			}
		})
	}
}
