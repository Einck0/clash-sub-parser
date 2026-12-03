package probe_test

import (
	"context"
	"errors"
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

// Inject at the actual OnAdmit item boundary, not via scheduler.Close in a
// dialer (the bulk producer can already have admitted the next node then).
type failingNodeAdmission struct {
	domain.ProbeRunRepository
	domain.ProbeItemRepository
	failNode string
	release  func()
	failure  error
}

func (r *failingNodeAdmission) TransitionItem(ctx context.Context, id, state, reason string) error {
	if strings.HasSuffix(id, "/"+string(domain.ProbeKindGeo)) && strings.Contains(id, "/"+r.failNode+"/") && state == "queued" {
		r.release()
		return r.failure
	}
	return r.ProbeItemRepository.TransitionItem(ctx, id, state, reason)
}

func exercisePartialNodeAdmissionFailure(t *testing.T) {
	t.Helper()
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode("a"), submissionNode("b"))
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 1, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	failure := errors.New("controlled node admission write failure")
	repo := &failingNodeAdmission{ProbeRunRepository: f.runs, ProbeItemRepository: f.runs.(domain.ProbeItemRepository), failNode: "b", release: unblock, failure: failure}
	var opened, cleaned atomic.Int32
	runner := probe.NewDefaultRunner(f.nodes, f.observations, sched, repo, probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
		opened.Add(1)
		return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			select {
			case <-release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			if req.URL.Path != "/generate_204" {
				return contractAwareMockHTTPClient().Do(req)
			}
			return &http.Response{StatusCode: 204, Body: http.NoBody, Request: req}, nil
		})}, func() error { cleaned.Add(1); return nil }, nil
	}))
	run := stageRun("partial-real-admit")
	if err := f.runs.Create(f.ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := runner.Run(f.ctx, run, []string{"a", "b"}, []domain.ProbeKind{domain.ProbeKindGeo}); !errors.Is(err, failure) {
		t.Fatalf("admission error=%v", err)
	}
	if opened.Load() != 1 || cleaned.Load() != 1 {
		t.Fatalf("opened=%d cleaned=%d", opened.Load(), cleaned.Load())
	}
	items, _, err := repo.ListItems(f.ctx, run.ID, 1, 10)
	if err != nil || len(items) != 4 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	for _, item := range items {
		if item.NodeLogicalID == "a" && (item.State != "completed" || item.ObservationID == nil) {
			t.Fatalf("accepted result overwritten: %+v", item)
		}
		if item.NodeLogicalID == "b" && item.StartedAt != nil {
			t.Fatalf("rejected node executed: %+v", item)
		}
	}
	stored, err := f.runs.GetByID(f.ctx, run.ID)
	if err != nil || stored.State != domain.ProbeRunStateFailed {
		t.Fatalf("partial admission did not fail run: %+v %v", stored, err)
	}
	if err := sched.Drain(f.ctx); err != nil {
		t.Fatal(err)
	}
}

func TestNodePlanSlotHeldUntilRealSessionCleanupReturns(t *testing.T) {
	runs, obs, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
	for _, id := range []string{"a", "b"} {
		nodes.items[id] = domain.Node{LogicalID: id, Protocol: domain.ProtocolSS, Active: true}
	}
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 1, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cleanup, release, second := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	runner := probe.NewDefaultRunner(nodes, obs, sched, runs, probe.WithNodeDialer(func(_ context.Context, n domain.Node) (*http.Client, func() error, error) {
		if n.LogicalID == "b" {
			close(second)
		}
		return mockHTTPClient(204, "", nil), func() error {
			if n.LogicalID == "a" {
				close(cleanup)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}, nil
	}))
	run := stageRun("cleanup-slot")
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, run, []string{"a", "b"}, []domain.ProbeKind{domain.ProbeKindBaseline}) }()
	select {
	case <-cleanup:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if sched.ActiveCount() != 1 || sched.QueuedCount() != 1 {
		t.Fatalf("cleanup released slot early: %+v", sched.SnapshotNodePool())
	}
	select {
	case <-second:
		t.Fatal("second node entered before cleanup finished")
	default:
	}
	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-second:
	default:
		t.Fatal("second node never executed")
	}
	if err := sched.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestNodePlanBaselineSaveFailureCannotAdmitChildren(t *testing.T) {
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode("node"))
	if _, err := f.db.ExecContext(f.ctx, `CREATE TRIGGER fail_baseline_write BEFORE INSERT ON probe_observations WHEN NEW.kind='baseline' BEGIN SELECT RAISE(ABORT,'controlled baseline persistence failure'); END`); err != nil {
		t.Fatal(err)
	}
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	var calls, cleanups atomic.Int32
	runner := probe.NewDefaultRunner(f.nodes, f.observations, sched, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
		return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			if req.URL.Path != "/generate_204" {
				t.Error("child ran after failed baseline save")
			}
			return &http.Response{StatusCode: 204, Body: http.NoBody, Request: req}, nil
		})}, func() error { cleanups.Add(1); return nil }, nil
	}))
	run := stageRun("baseline-save-fails")
	if err := f.runs.Create(f.ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := runner.Run(f.ctx, run, []string{"node"}, []domain.ProbeKind{domain.ProbeKindGeo}); err == nil {
		t.Fatal("baseline write failure hidden")
	}
	items, _, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Kind == domain.ProbeKindBaseline && (item.State != "failed" || item.Reason != "observation_save_failed" || item.ObservationID != nil) {
			t.Fatalf("failed attempt relabelled: %+v", item)
		}
		if item.Kind == domain.ProbeKindGeo && (item.StartedAt != nil || item.ObservationID != nil) {
			t.Fatalf("child fabricated: %+v", item)
		}
	}
	rows, err := f.observations.ListByRun(f.ctx, run.ID)
	if err != nil || len(rows) != 0 || calls.Load() != 1 || cleanups.Load() != 1 {
		t.Fatalf("rows=%+v calls=%d cleanups=%d err=%v", rows, calls.Load(), cleanups.Load(), err)
	}
}
