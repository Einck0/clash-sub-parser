package probe_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

func TestServiceTriggerCancellationDrainsRealRunnerAndPool(t *testing.T) {
	for _, stage := range []string{"alive", "media"} {
		t.Run(stage, func(t *testing.T) {
			runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
			for _, id := range []string{"trigger-first", "trigger-waiting"} {
				nodes.items[id] = domain.Node{LogicalID: id, Protocol: domain.ProtocolSS, Active: true}
			}
			sched, err := queue.NewScheduler(queue.Config{Concurrency: 2, RunConcurrency: 2, QueueSize: 4})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()
			entered := make(chan struct{}, 2)
			var dials, cleanups, aliveCalls, mediaCalls atomic.Int32
			runner := probe.NewDefaultRunner(nodes, observations, sched, runs,
				probe.WithStageConcurrency(probe.StageConcurrency{Alive: 1, Media: 1}),
				probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
					dials.Add(1)
					return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						switch req.URL.String() {
						case "http://cp.cloudflare.com/generate_204":
							aliveCalls.Add(1)
							if stage == "media" {
								return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: http.NoBody, Request: req}, nil
							}
						case "https://api.ip.sb/geoip":
							mediaCalls.Add(1)
						default:
							return nil, fmt.Errorf("unexpected isolated request %s", req.URL)
						}
						// Stop the selected real stage with its sibling waiting on
						// that stage's semaphore, rather than relying on dial timing.
						entered <- struct{}{}
						<-req.Context().Done()
						return nil, req.Context().Err()
					})}, func() error { cleanups.Add(1); return nil }, nil
				}),
			)
			svc := probe.NewService(runs, probe.WithRunner(runner), probe.WithScheduler(sched))
			run, err := svc.Create(context.Background(), probe.CreateRunCommand{
				IdempotencyKey: "real-trigger-cancel-" + stage, Target: "selected",
				NodeLogicalIDs: []string{"trigger-first", "trigger-waiting"}, Kinds: []domain.ProbeKind{domain.ProbeKindGeo},
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- svc.TriggerRun(ctx, run.ID, []string{"trigger-first", "trigger-waiting"}, []domain.ProbeKind{domain.ProbeKindGeo}, nil)
			}()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("request did not start")
			}
			wantDials, wantMedia := int32(1), int32(0)
			if stage == "media" {
				wantDials, wantMedia = 2, 1
			}
			if dials.Load() != wantDials || aliveCalls.Load() != wantDials || mediaCalls.Load() != wantMedia {
				t.Fatalf("wrong stage barrier: dials=%d alive=%d media=%d", dials.Load(), aliveCalls.Load(), mediaCalls.Load())
			}
			cancelCtx, cancelStop := context.WithTimeout(context.Background(), time.Second)
			defer cancelStop()
			if err := svc.Cancel(cancelCtx, run.ID); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("error=%v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("real runner did not drain")
			}
			drain, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			if err := sched.Drain(drain); err != nil {
				t.Fatal(err)
			}
			current, err := runs.GetByID(context.Background(), run.ID)
			if err != nil || current.State != domain.ProbeRunStateCancelled {
				t.Fatalf("state=%+v error=%v", current, err)
			}
			if dials.Load() != wantDials || cleanups.Load() != wantDials || aliveCalls.Load() != wantDials || mediaCalls.Load() != wantMedia {
				t.Fatalf("resources not released or work started after cancellation: dials=%d cleanups=%d alive=%d media=%d", dials.Load(), cleanups.Load(), aliveCalls.Load(), mediaCalls.Load())
			}
			if snapshot := sched.SnapshotNodePool(); snapshot.QueueNodesCount != 0 || snapshot.ActiveTaskCount != 0 || snapshot.QueuedTaskCount != 0 || snapshot.CallbackCount != 0 || len(snapshot.Tasks) != 0 || len(snapshot.DrainingRunIDs) != 0 {
				t.Fatalf("pool=%+v", snapshot)
			}
		})
	}
}
