package probe_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

func TestServiceTriggerCancellationDrainsRealRunnerAndPool(t *testing.T) {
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
	var dials, cleanups atomic.Int32
	runner := probe.NewDefaultRunner(nodes, observations, sched, runs,
		probe.WithStageConcurrency(probe.StageConcurrency{Media: 1}),
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			dials.Add(1)
			return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				entered <- struct{}{}
				<-req.Context().Done()
				return nil, req.Context().Err()
			})}, func() error { cleanups.Add(1); return nil }, nil
		}),
	)
	svc := probe.NewService(runs, probe.WithRunner(runner), probe.WithScheduler(sched))
	run, err := svc.Create(context.Background(), probe.CreateRunCommand{
		IdempotencyKey: "real-trigger-cancel", Target: "selected",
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
	if err := svc.Cancel(context.Background(), run.ID); err != nil {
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
	if dials.Load() != 1 || cleanups.Load() != 1 {
		t.Fatalf("dials=%d cleanups=%d", dials.Load(), cleanups.Load())
	}
	if snapshot := sched.SnapshotNodePool(); snapshot.QueueNodesCount != 0 {
		t.Fatalf("pool=%+v", snapshot)
	}
}
