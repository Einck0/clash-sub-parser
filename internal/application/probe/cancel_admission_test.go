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
	"clash-sub-parser/internal/repository/sqlite"
)

// Hold Cancel's queued snapshot while the independent periodic producer starts.
type cancelSnapshotBarrier struct {
	domain.ProbeRunRepository
	read   chan struct{}
	resume chan struct{}
}

func (r *cancelSnapshotBarrier) GetByID(ctx context.Context, id string) (*domain.ProbeRun, error) {
	run, err := r.ProbeRunRepository.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	close(r.read)
	select {
	case <-r.resume:
		return run, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type nodeAdmissionBarrier struct {
	domain.NodeRepository
	entered chan struct{}
	resume  chan struct{}
}

func (r *nodeAdmissionBarrier) ListAll(ctx context.Context, filter domain.NodeFilter) ([]domain.Node, error) {
	close(r.entered)
	select {
	case <-r.resume:
		return r.NodeRepository.ListAll(ctx, filter)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestCancelQueuedSnapshotCannotReleaseDirectPeriodicRunnerAdmission(t *testing.T) {
	db := setupPipelineSQLite(t)
	runs := sqlite.NewProbeRunRepository(db)
	nodes := newMemoryNodes()
	nodes.items["cancel-node"] = domain.Node{LogicalID: "cancel-node", Protocol: domain.ProtocolSS, Active: true}
	cancelRead := &cancelSnapshotBarrier{ProbeRunRepository: runs, read: make(chan struct{}), resume: make(chan struct{})}
	nodeRead := &nodeAdmissionBarrier{NodeRepository: nodes, entered: make(chan struct{}), resume: make(chan struct{})}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 1, RunConcurrency: 1, QueueSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	var dials atomic.Int32
	runner := probe.NewDefaultRunner(nodeRead, newMemoryObservations(), sched, runs,
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			dials.Add(1)
			return nil, nil, errors.New("cancelled producer must never dial")
		}),
	)
	// Match PeriodicCoordinator: create directly in the repository, then call
	// Runner.Run directly. There is deliberately no Service.Create/Execute owner.
	run := stageRun("periodic-cancel-admission")
	run.IdempotencyKey = run.ID
	run.ActorScope = "system:periodic-probe"
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	service := probe.NewService(cancelRead, probe.WithScheduler(sched))
	cancelDone := make(chan error, 1)
	go func() { cancelDone <- service.Cancel(ctx, run.ID) }()
	select {
	case <-cancelRead.read:
	case <-ctx.Done():
		t.Fatal("Cancel did not read queued snapshot")
	}
	runDone := make(chan error, 1)
	go func() {
		runDone <- runner.Run(ctx, run, []string{"cancel-node"}, []domain.ProbeKind{domain.ProbeKindBaseline})
	}()
	select {
	case <-nodeRead.entered:
	case <-ctx.Done():
		t.Fatal("direct runner did not reach node barrier")
	}
	current, err := runs.GetByID(ctx, run.ID)
	if err != nil || current.State != domain.ProbeRunStateRunning {
		t.Fatalf("runner must be running before Cancel proceeds: %+v, %v", current, err)
	}
	close(cancelRead.resume)
	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Cancel stalled")
	}
	current, err = runs.GetByID(ctx, run.ID)
	if err != nil || current.State != domain.ProbeRunStateCancelled {
		t.Fatalf("Cancel did not persist: %+v, %v", current, err)
	}
	// No queue task exists yet. ReleaseRun would delete the only barrier against
	// this still-live producer, whose context is intentionally not cancelled.
	close(nodeRead.resume)
	select {
	case err := <-runDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("admission error=%v, want cancellation", err)
		}
	case <-ctx.Done():
		t.Fatal("direct runner did not stop after rejected admission")
	}
	if dials.Load() != 0 {
		t.Fatalf("cancelled run dialed %d times", dials.Load())
	}
	current, err = runs.GetByID(ctx, run.ID)
	if err != nil || current.State != domain.ProbeRunStateCancelled {
		t.Fatalf("terminal state changed: %+v, %v", current, err)
	}
	if snapshot := sched.SnapshotNodePool(); snapshot.QueueNodesCount != 0 {
		t.Fatalf("pool not empty: %+v", snapshot)
	}
	if err := sched.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}
