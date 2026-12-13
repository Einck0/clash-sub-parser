package probe_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

func TestNodeLifecycleCapacityExceedsOldSessionInventory(t *testing.T) {
	for _, capacity := range []int{2, queue.DefaultConcurrency} {
		t.Run(fmt.Sprint(capacity), func(t *testing.T) {
			runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
			ids := make([]string, 70)
			for i := range ids {
				ids[i] = fmt.Sprintf("node-%03d", i)
				nodes.items[ids[i]] = domain.Node{LogicalID: ids[i], Protocol: domain.ProtocolSS, Active: true}
			}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: capacity})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var active, peak, opened, cleaned atomic.Int32
			full, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			runner := probe.NewDefaultRunner(nodes, observations, sched, runs,
				probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
					opened.Add(1)
					n := active.Add(1)
					for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
					}
					if n == int32(capacity) {
						once.Do(func() { close(full) })
					}
					return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						select {
						case <-release:
						case <-req.Context().Done():
							return nil, req.Context().Err()
						}
						if req.URL.Path == "/generate_204" {
							return &http.Response{StatusCode: 204, Body: http.NoBody, Request: req}, nil
						}
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"country_code":"US","ip":"203.0.113.9"}`)), Request: req}, nil
					})}, func() error { active.Add(-1); cleaned.Add(1); return nil }, nil
				}),
			)
			run := stageRun(fmt.Sprintf("capacity-%d", capacity))
			if err := runs.Create(ctx, run); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- runner.Run(ctx, run, ids, []domain.ProbeKind{domain.ProbeKindGeo}) }()
			select {
			case <-full:
			case <-ctx.Done():
				t.Fatal("did not fill node capacity")
			}
			if sched.ActiveCount() != capacity {
				t.Fatalf("active slots=%d", sched.ActiveCount())
			}
			close(release)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if peak.Load() != int32(capacity) || active.Load() != 0 || opened.Load() != 70 || cleaned.Load() != 70 {
				t.Fatalf("capacity=%d peak=%d active=%d opened=%d cleaned=%d", capacity, peak.Load(), active.Load(), opened.Load(), cleaned.Load())
			}
			got, err := observations.ListByRun(ctx, run.ID)
			if err != nil || len(got) != 140 {
				t.Fatalf("observations=%d error=%v", len(got), err)
			}
			if err := sched.Drain(ctx); err != nil {
				t.Fatal(err)
			}
			if s := sched.SnapshotNodePool(); s.ActiveTaskCount+s.QueuedTaskCount+s.CallbackCount != 0 {
				t.Fatalf("resources remain: %+v", s)
			}
		})
	}
}

func TestNodeLifecycleNoCrossNodeBaselineOrGeoBarrier(t *testing.T) {
	for _, blocked := range []string{"baseline", "geo"} {
		t.Run(blocked, func(t *testing.T) {
			runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
			for _, id := range []string{"slow", "fast"} {
				nodes.items[id] = domain.Node{LogicalID: id, Protocol: domain.ProtocolSS, Active: true}
			}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: 2})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			slow, fastChild, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			runner := probe.NewDefaultRunner(nodes, observations, sched, runs, probe.WithPlatforms([]string{"youtube"}), probe.WithNodeDialer(func(_ context.Context, n domain.Node) (*http.Client, func() error, error) {
				return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					baseline := req.URL.Path == "/generate_204"
					geo := strings.Contains(req.URL.Host, "ip.sb")
					if n.LogicalID == "slow" && ((blocked == "baseline" && baseline) || (blocked == "geo" && geo)) {
						close(slow)
						select {
						case <-release:
						case <-req.Context().Done():
							return nil, req.Context().Err()
						}
					}
					if n.LogicalID == "fast" && !baseline && !geo {
						once.Do(func() { close(fastChild) })
					}
					if baseline {
						return &http.Response{StatusCode: 204, Body: http.NoBody, Request: req}, nil
					}
					body := "ok"
					if geo {
						body = `{"country_code":"US","ip":"203.0.113.9"}`
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
				})}, nil, nil
			}))
			run := stageRun("independent-" + blocked)
			if err := runs.Create(ctx, run); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				done <- runner.Run(ctx, run, []string{"slow", "fast"}, []domain.ProbeKind{domain.ProbeKindGeo, domain.ProbeKindStreaming})
			}()
			select {
			case <-slow:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			select {
			case <-fastChild:
			case <-ctx.Done():
				t.Fatal("fast node waited on another node's prerequisite")
			}
			close(release)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
