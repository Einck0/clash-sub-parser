package probe

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/queue"
)

func dnsEnvironmentRow() platform.ResponseEvidence {
	return platform.ResponseEvidence{Reason: "dns_lookup_timeout", DNSQuery: &domain.ProbeDNSQueryEvidence{Stage: "node_address", Code: "dns_lookup_timeout", Observed: []domain.ProbeDNSLookup{{Stage: "node_address", Method: "lookup_ipv4", Code: "dns_lookup_timeout", Count: 1}}}}
}
func TestDNSAttemptAggregationIsOrderIndependent(t *testing.T) {
	for _, tc := range []struct {
		name        string
		rows        []platform.ResponseEvidence
		control     error
		environment bool
	}{
		{"all-proven", []platform.ResponseEvidence{dnsEnvironmentRow(), dnsEnvironmentRow()}, nil, true},
		{"http204", []platform.ResponseEvidence{dnsEnvironmentRow(), {Status: 204}}, nil, false},
		{"http403", []platform.ResponseEvidence{dnsEnvironmentRow(), {Status: 403}}, nil, false},
		{"transport-refused", []platform.ResponseEvidence{dnsEnvironmentRow(), {Reason: "connection_refused"}}, nil, false},
		{"untyped", []platform.ResponseEvidence{dnsEnvironmentRow(), {Reason: "transport_error"}}, nil, false},
		{"budget", []platform.ResponseEvidence{dnsEnvironmentRow(), {Reason: "budget_not_executed"}}, nil, false},
		{"cancelled-sibling", []platform.ResponseEvidence{dnsEnvironmentRow(), {Reason: "cancelled"}}, nil, false},
		{"deadline", []platform.ResponseEvidence{dnsEnvironmentRow()}, context.DeadlineExceeded, false},
		{"cancel", []platform.ResponseEvidence{dnsEnvironmentRow()}, context.Canceled, false},
		{"no-requests", nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, env := aggregateDNSFailures(tc.rows, nil, tc.control)
			if env != tc.environment {
				t.Fatalf("environment=%v", env)
			}
			reverse := append([]platform.ResponseEvidence(nil), tc.rows...)
			for i, j := 0, len(reverse)-1; i < j; i, j = i+1, j-1 {
				reverse[i], reverse[j] = reverse[j], reverse[i]
			}
			again, env2 := aggregateDNSFailures(reverse, nil, tc.control)
			if env2 != env || !reflect.DeepEqual(got, again) {
				t.Fatal("completion order changed evidence")
			}
			if !env && got != nil && got.Environment {
				t.Fatal("mixed evidence promoted to environment")
			}
			if env && (got.Code != "dns_lookup_timeout" || got.Observed[0].Count != 2) {
				t.Fatal("lost all-failure aggregate")
			}
		})
	}
	// Different proven environment stages still form an environment aggregate,
	// but not a false single terminal stage.
	rows := []platform.ResponseEvidence{dnsEnvironmentRow(), {Reason: "dns_egress_denied", DNSQuery: &domain.ProbeDNSQueryEvidence{Stage: "ech", Code: "dns_egress_denied"}}}
	got, env := aggregateDNSFailures(rows, nil, nil)
	if !env || got.Stage != "dns_runtime" || got.Code != "dns_environment_failed" {
		t.Fatal("mixed proven infrastructure stages misrepresented")
	}
}

type stageRunnerTransport func(*http.Request) (*http.Response, error)

func (f stageRunnerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRunnerDNSStageEvidencePersistsAndControlsHealth(t *testing.T) {
	for _, tc := range []struct {
		name, code  string
		environment bool
	}{
		{"proven-infrastructure", "dns_lookup_timeout", true},
		{"node-no-address", "node_dns_no_address", false},
		{"unknown-transport", "outbound_dial_failed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := domain.Node{LogicalID: "stage-node", Protocol: domain.ProtocolHTTP, Server: "unused.invalid", Port: 1, Active: true, ConnectionRevision: 1}
			nodes := &memoryNodeRepo{nodes: []domain.Node{node}}
			observations := newMemoryObsRepo()
			runs := &memoryRuns{items: map[string]domain.ProbeRun{}}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Drain(context.Background())
			stage := "node_address"
			if tc.code == "outbound_dial_failed" {
				stage = "outbound_unknown"
			}
			dialer := func(context.Context, domain.Node) (*http.Client, func() error, error) {
				return &http.Client{Transport: stageRunnerTransport(func(req *http.Request) (*http.Response, error) {
					return nil, &dnsruntime.StageError{Stage: stage, Code: tc.code, Observed: []domain.ProbeDNSLookup{{Stage: "node_address", Method: "lookup_ipv4", Code: "dns_lookup_timeout", Count: 1}}}
				})}, func() error { return nil }, nil
			}
			runner := NewDefaultRunner(nodes, observations, sched, runs, WithNodeDialer(dialer))
			service := NewService(runs, WithRunner(runner), WithNodeRepository(nodes), WithObservationRepository(observations), WithScheduler(sched))
			defer service.Shutdown(context.Background())
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			run := &domain.ProbeRun{ID: "stage-run", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
			if err = runs.Create(ctx, run); err != nil {
				t.Fatal(err)
			}
			if err = service.TriggerRun(ctx, run.ID, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline}, nil); err != nil {
				t.Fatal(err)
			}
			obs := latestDNSObservation(t, observations, node.LogicalID)
			if obs.Attempt == nil || !obs.Attempt.Executed || (obs.Attempt.Category == "environment") != tc.environment || obs.Attempt.DNSQuery == nil || obs.Attempt.DNSQuery.Stage != stage || obs.SafeDetail == nil || obs.SafeDetail.Stage != stage || obs.SafeDetail.DNSQuery == nil {
				t.Fatalf("stage chain not persisted: %+v", obs)
			}
			health, _ := domain.EvaluateBaselineHealth(&obs, 1, time.Now(), time.Hour)
			want := domain.BaselineUnhealthy
			if tc.environment {
				want = domain.BaselineUnknown
			}
			if health != want {
				t.Fatalf("health=%s want=%s", health, want)
			}
			var restored domain.ObservationEvidenceData
			if err = json.Unmarshal([]byte(obs.EvidenceData), &restored); err != nil || restored.Attempt.DNSQuery.Code != tc.code || restored.SafeDetail.DNSQuery.Code != tc.code {
				t.Fatal("JSON did not persist safe stage chain")
			}
		})
	}
}

func TestDNSUniformFailureDoesNotUseLastError(t *testing.T) {
	if uniformResponseFailure([]platform.ResponseEvidence{dnsEnvironmentRow(), {Status: 204}}) != "" || uniformResponseFailure([]platform.ResponseEvidence{dnsEnvironmentRow(), {Reason: "connection_refused"}}) != "" {
		t.Fatal("mixed failures selected last reason")
	}
	if uniformResponseFailure([]platform.ResponseEvidence{dnsEnvironmentRow(), dnsEnvironmentRow()}) != "dns_lookup_timeout" {
		t.Fatal("uniform failure lost")
	}
}
