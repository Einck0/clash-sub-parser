package probe_test

import (
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNodeDAGGeoAbsentFailedAndSpeedIndependent(t *testing.T) {
	for _, scenario := range []string{"absent", "failed", "blocked"} {
		t.Run(scenario, func(t *testing.T) {
			runs, obs, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
			nodes.items["node"] = domain.Node{LogicalID: "node", Protocol: domain.ProtocolSS, Active: true}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			geoEntered, speedEntered, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var geoCalls, aiCalls atomic.Int32
			runner := probe.NewDefaultRunner(nodes, obs, sched, runs, probe.WithPlatforms([]string{"claude"}), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
				return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					status, body := 200, ""
					switch {
					case req.URL.Path == "/generate_204":
						status = 204
					case req.URL.Host == "api.ip.sb":
						geoCalls.Add(1)
						close(geoEntered)
						if scenario == "blocked" {
							select {
							case <-release:
							case <-req.Context().Done():
								return nil, req.Context().Err()
							}
						}
						status = 503
					case req.URL.Host == "claude.ai":
						aiCalls.Add(1)
						body = "loc=US\n"
					case req.URL.Host == "speed.cloudflare.com":
						close(speedEntered)
						body = strings.Repeat("x", 4096)
					default:
						t.Errorf("unexpected isolated request %s", req.URL)
					}
					return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
				})}, nil, nil
			}))
			run := stageRun("geo-dag-" + scenario)
			if err := runs.Create(ctx, run); err != nil {
				t.Fatal(err)
			}
			kinds := []domain.ProbeKind{domain.ProbeKindAI, domain.ProbeKindSpeed}
			if scenario != "absent" {
				kinds = append(kinds, domain.ProbeKindGeo)
			}
			done := make(chan error, 1)
			go func() { done <- runner.Run(ctx, run, []string{"node"}, kinds) }()
			if scenario == "blocked" {
				select {
				case <-geoEntered:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				select {
				case <-speedEntered:
				case <-ctx.Done():
					t.Fatal("speed waited for geo")
				}
				if aiCalls.Load() != 0 {
					t.Fatal("AI ignored selected geo dependency")
				}
				unblock()
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			wantGeo := int32(1)
			if scenario == "absent" {
				wantGeo = 0
			}
			if geoCalls.Load() != wantGeo || aiCalls.Load() != 1 {
				t.Fatalf("geo=%d ai=%d", geoCalls.Load(), aiCalls.Load())
			}
			rows, err := obs.ListByRun(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			wantRows := 4
			if scenario == "absent" {
				wantRows = 3
			}
			if len(rows) != wantRows {
				t.Fatalf("rows=%+v", rows)
			}
			for _, row := range rows {
				if row.Kind == domain.ProbeKindGeo && row.Verdict != domain.VerdictError {
					t.Fatalf("failed geo was fabricated successful: %+v", row)
				}
				if row.Kind == domain.ProbeKindAI && row.Platforms["claude"].ExitRegion != "" {
					t.Fatalf("failed or absent geo invented exit region: %+v", row)
				}
			}
			if err := sched.Drain(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
