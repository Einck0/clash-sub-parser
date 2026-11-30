package probe_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
)

// Preserve the real item repository while holding only the runner's final
// guarded state write. Cancel/recovery commits through the unwrapped repository.
type finalStateWriteBarrier struct {
	domain.ProbeRunRepository
	domain.ProbeItemRepository
	once    sync.Once
	entered chan struct{}
	resume  chan struct{}
}

func (r *finalStateWriteBarrier) UpdateState(ctx context.Context, id string, state domain.ProbeRunState) error {
	if state == domain.ProbeRunStateSucceeded {
		r.once.Do(func() { close(r.entered) })
		select {
		case <-r.resume:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return r.ProbeRunRepository.UpdateState(ctx, id, state)
}

func TestDirectRunnerPersistsCancellationDuringTargetCapture(t *testing.T) {
	waitCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	callerCtx, cancelCaller := context.WithCancel(waitCtx)
	defer cancelCaller()
	db := setupPipelineSQLite(t)
	runs := sqlite.NewProbeRunRepository(db)
	nodes := &nodeAdmissionBarrier{NodeRepository: newMemoryNodes(), entered: make(chan struct{}), resume: make(chan struct{})}
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 1, QueueSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	var dials atomic.Int32
	runner := probe.NewDefaultRunner(nodes, sqlite.NewProbeObservationRepository(db), sched, runs,
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			dials.Add(1)
			return nil, nil, errors.New("target capture cancellation must never dial")
		}),
	)
	run := stageRun("cancel-target-capture")
	run.IdempotencyKey, run.ActorScope = run.ID, "system:periodic-probe"
	if err := runs.Create(waitCtx, run); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(callerCtx, run, []string{"never-admitted"}, []domain.ProbeKind{domain.ProbeKindBaseline})
	}()
	select {
	case <-nodes.entered:
	case <-waitCtx.Done():
		t.Fatal("runner did not enter target capture")
	}
	// No Service.Cancel or recovery write: the runner itself must classify a
	// cancelled target read and persist through an independent bounded context.
	cancelCaller()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("runner error=%v, want cancellation", err)
		}
	case <-waitCtx.Done():
		t.Fatal("runner did not finish cancelled target read")
	}
	current, err := runs.GetByID(waitCtx, run.ID)
	if err != nil || current.State != domain.ProbeRunStateCancelled || current.ProgressAvailable || dials.Load() != 0 {
		t.Fatalf("cancelled target capture became a failed/admitted run: run=%+v dials=%d err=%v", current, dials.Load(), err)
	}
	if err := sched.Drain(waitCtx); err != nil {
		t.Fatal(err)
	}
}

func TestDirectRunnerPreservesConcurrentTerminalFacts(t *testing.T) {
	for _, terminal := range []domain.ProbeRunState{domain.ProbeRunStateCancelled, domain.ProbeRunStateExpired} {
		for _, phase := range []string{"target_capture", "final_state_write"} {
			t.Run(string(terminal)+"/"+phase, func(t *testing.T) {
				ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
				defer stop()
				db := setupPipelineSQLite(t)
				runs := sqlite.NewProbeRunRepository(db)
				ledger := runs.(domain.ProbeItemRepository)
				node := domain.Node{LogicalID: "terminal-node", DisplayName: "Terminal", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
				if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{node}); err != nil {
					t.Fatal(err)
				}
				// Target selection is controlled in memory; all lifecycle, ledger,
				// observation and completion-trigger writes use real SQLite.
				nodes := newMemoryNodes()
				node.ConnectionRevision = 1
				nodes.items[node.LogicalID] = node
				nodeGate := &nodeAdmissionBarrier{NodeRepository: nodes, entered: make(chan struct{}), resume: make(chan struct{})}
				finishGate := &finalStateWriteBarrier{ProbeRunRepository: runs, ProbeItemRepository: ledger, entered: make(chan struct{}), resume: make(chan struct{})}
				var nodeRepo domain.NodeRepository = nodes
				var runRepo domain.ProbeRunRepository = runs
				if phase == "target_capture" {
					nodeRepo = nodeGate
				} else {
					runRepo = finishGate
				}
				sched, err := queue.NewScheduler(queue.Config{Concurrency: 1, RunConcurrency: 1, QueueSize: 2})
				if err != nil {
					t.Fatal(err)
				}
				defer sched.Close()
				var dials atomic.Int32
				runner := probe.NewDefaultRunner(nodeRepo, sqlite.NewProbeObservationRepository(db), sched, runRepo,
					probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
						dials.Add(1)
						return mockHTTPClient(http.StatusNoContent, "", nil), func() error { return nil }, nil
					}),
				)
				run := stageRun("direct-terminal-" + string(terminal) + "-" + phase)
				run.IdempotencyKey, run.ActorScope = run.ID, "system:periodic-probe"
				if err := runs.Create(ctx, run); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() {
					done <- runner.Run(ctx, run, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline})
				}()
				entered, resume := nodeGate.entered, nodeGate.resume
				if phase == "final_state_write" {
					entered, resume = finishGate.entered, finishGate.resume
				}
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal("runner did not reach lifecycle barrier")
				}
				if err := runs.UpdateState(ctx, run.ID, terminal); err != nil {
					t.Fatal(err)
				}
				sched.CancelRun(run.ID)
				close(resume)
				select {
				case err := <-done:
					wantErr := context.Canceled
					if terminal == domain.ProbeRunStateExpired {
						wantErr = context.DeadlineExceeded
					}
					if !errors.Is(err, wantErr) {
						t.Fatalf("runner error=%v, want authoritative %v", err, wantErr)
					}
					if de, ok := domain.AsDomainError(err); ok {
						t.Fatalf("terminal fact reported as lifecycle conflict: %s", de.Code)
					}
				case <-ctx.Done():
					t.Fatal("runner did not join after terminal persistence")
				}
				current, err := runs.GetByID(ctx, run.ID)
				if err != nil || current.State != terminal {
					t.Fatalf("terminal fact replaced: run=%+v err=%v", current, err)
				}
				if phase == "target_capture" {
					if dials.Load() != 0 || current.ProgressAvailable {
						t.Fatalf("terminal run admitted late work: dials=%d run=%+v", dials.Load(), current)
					}
				} else if dials.Load() != 1 || current.Progress == nil || current.Progress.Completed != 1 || current.Progress.Total != 1 {
					t.Fatalf("terminal fact erased completed evidence: dials=%d run=%+v", dials.Load(), current)
				}
				if err := sched.Drain(ctx); err != nil {
					t.Fatal(err)
				}
				snapshot := sched.SnapshotNodePool()
				if snapshot.QueueNodesCount != 0 || snapshot.CallbackCount != 0 {
					t.Fatalf("producer left pool resources: %+v", snapshot)
				}
			})
		}
	}
}
