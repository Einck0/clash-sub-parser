package probe_test

import (
	"context"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

// UI defaults send explicit saved kinds (including speed) without manual_speed.
// Verify that real acceptance and execution add only the fresh prerequisite,
// once, and that a failed fresh baseline skips exactly the requested children.
func TestManualConfiguredKindsFreezeOnlyRequestedChecksAndFreshBaseline(t *testing.T) {
	for _, kinds := range [][]domain.ProbeKind{
		{domain.ProbeKindBaseline},
		{domain.ProbeKindAI, domain.ProbeKindIPRisk},
		{domain.ProbeKindAI, domain.ProbeKindSpeed},
		{domain.ProbeKindBaseline, domain.ProbeKindSpeed},
	} {
		t.Run(string(kinds[0])+"-"+string(kinds[len(kinds)-1]), func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("manual-configured"))
			scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer scheduler.Drain(f.ctx)
			var baselineCalls, childCalls atomic.Int32
			runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs,
				probe.WithNodeScope(domain.NodeScopeAllAssets),
				probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
					return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						if req.URL.Path == "/generate_204" {
							baselineCalls.Add(1)
						} else {
							childCalls.Add(1)
						}
						return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: http.NoBody, Request: req}, nil
					})}, nil, nil
				}))
			service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
			defer service.Shutdown(context.Background())
			run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "configured", NodeLogicalIDs: []string{"manual-configured"}, Kinds: kinds})
			if err != nil {
				t.Fatal(err)
			}
			want := append([]domain.ProbeKind{}, kinds...)
			if !slices.Contains(want, domain.ProbeKindBaseline) {
				want = append(want, domain.ProbeKindBaseline)
			}
			items, total, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
			if err != nil || total != len(want) || len(items) != len(want) {
				t.Fatalf("accepted plan total=%d items=%+v err=%v", total, items, err)
			}
			seen := make(map[domain.ProbeKind]bool)
			for _, item := range items {
				if !slices.Contains(want, item.Kind) || seen[item.Kind] {
					t.Fatalf("unrelated or duplicated check in plan: %+v", items)
				}
				seen[item.Kind] = true
			}
			if err := service.TriggerRun(f.ctx, run.ID, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			if baselineCalls.Load() != 1 || childCalls.Load() != 0 {
				t.Fatalf("fresh baseline calls=%d child calls=%d", baselineCalls.Load(), childCalls.Load())
			}
			items, total, err = f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
			if err != nil || total != len(want) {
				t.Fatalf("terminal ledger total=%d err=%v", total, err)
			}
			for _, item := range items {
				if item.Kind == domain.ProbeKindBaseline {
					if item.State != "completed" || item.ObservationID == nil {
						t.Fatalf("baseline result missing: %+v", item)
					}
				} else if item.State != "skipped" || item.Reason != "dependency_skipped" || item.ObservationID != nil || item.StartedAt != nil {
					t.Fatalf("requested child did not preserve failed prerequisite: %+v", item)
				}
			}
		})
	}
}
