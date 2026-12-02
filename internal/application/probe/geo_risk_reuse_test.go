package probe_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

// Geo remains independently usable. An enabled settings row cannot authorize
// exit-identity resolution or the legacy scorer when no API adapter is ready.
func TestRunnerUnreadyRiskDoesNotConsumeGeoIdentityOrQueryProvider(t *testing.T) {
	runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
	nodes.items["node"] = domain.Node{LogicalID: "node", Protocol: domain.ProtocolSS, Active: true, ConnectionRevision: 7}
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	var geoCalls, baselineCalls, dials atomic.Int32
	runner := probe.NewDefaultRunner(nodes, observations, sched, runs,
		probe.WithIPRiskProviderSettingsRepository(enabledRiskSettingsFixture()),
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			dials.Add(1)
			return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/generate_204" {
					baselineCalls.Add(1)
					return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
				}
				if req.URL.Host != "api.ip.sb" {
					t.Errorf("unready risk made request: %s", req.URL.Host)
				}
				geoCalls.Add(1)
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ip":"203.0.113.9","country_code":"US"}`)), Request: req}, nil
			})}, nil, nil
		}))
	for i := 1; i <= 3; i++ {
		kinds := []domain.ProbeKind{domain.ProbeKindGeo, domain.ProbeKindIPRisk}
		if i == 3 {
			kinds = []domain.ProbeKind{domain.ProbeKindIPRisk}
		}
		run := stageRun(fmt.Sprintf("geo-unready-risk-%d", i))
		run.IdempotencyKey = run.ID
		if err := runs.Create(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		if err := runner.Run(context.Background(), run, []string{"node"}, kinds); err != nil {
			t.Fatal(err)
		}
		rows, err := observations.ListByRun(context.Background(), run.ID)
		if err != nil || len(rows) != len(kinds)+1 {
			t.Fatalf("observations=%d want %d including baseline: %v", len(rows), len(kinds)+1, err)
		}
		if baseline := requireFixtureObservationByKind(t, rows, domain.ProbeKindBaseline); baseline.Verdict != domain.VerdictAvailable {
			t.Fatalf("fresh baseline failed: %+v", baseline)
		}
		for _, row := range rows {
			if row.Kind == domain.ProbeKindGeo && row.Verdict != domain.VerdictAvailable {
				t.Fatalf("independent geo lost: %+v", row)
			}
			if row.Kind == domain.ProbeKindIPRisk && (row.Verdict != domain.VerdictSkipped || row.Attempt == nil || row.Attempt.Executed || row.Attempt.Reason != "risk_provider_adapter_unavailable" || row.RiskScore != "") {
				t.Fatalf("invented risk execution: %+v", row)
			}
			if strings.Contains(row.EvidenceData, "203.0.113.9") || strings.Contains(row.RedactedSummary, "203.0.113.9") {
				t.Fatal("raw geo IP persisted")
			}
			if row.ConnectionRevision == nil || *row.ConnectionRevision != 7 {
				t.Fatal("connection revision lost")
			}
		}
	}
	if geoCalls.Load() != 2 || baselineCalls.Load() != 3 || dials.Load() != 3 {
		t.Fatalf("geo requests=%d baseline requests=%d dials=%d; every run needs baseline but risk-only must not query geo or provider", geoCalls.Load(), baselineCalls.Load(), dials.Load())
	}
}
