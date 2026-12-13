package probe

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/queue"
)

func TestRunDeadlinePrecedesSchedulerCloseDuringDNSAdmission(t *testing.T) {
	runs := &memoryRuns{items: map[string]domain.ProbeRun{}}
	nodes := &memoryNodeRepo{nodes: []domain.Node{{LogicalID: "deadline-node", Active: true, ConnectionRevision: 1}}}
	observations := newMemoryObsRepo()
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Drain(context.Background())
	manager := dnsruntime.NewManager(dnsruntime.LaunchOptions{})
	defer manager.Close(context.Background())
	parent, cancelParent := context.WithCancel(context.Background()) // no parent deadline
	defer cancelParent()
	deadlineObserved := make(chan context.Context, 1)
	release := make(chan struct{})
	releaseLoader := sync.OnceFunc(func() { close(release) })
	defer releaseLoader()
	runner := NewDefaultRunner(nodes, observations, scheduler, runs, WithDNSRuntime(manager, func(ctx context.Context) (dnsruntime.Snapshot, error) {
		<-ctx.Done()
		deadlineObserved <- ctx
		<-release // scheduler must close before this expired loader returns
		return dnsruntime.Snapshot{}, ctx.Err()
	}))
	run := &domain.ProbeRun{ID: "deadline-before-close", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Second)}
	if err := runs.Create(parent, run); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(parent, run, []string{"deadline-node"}, []domain.ProbeKind{domain.ProbeKindBaseline})
	}()
	var effective context.Context
	select {
	case effective = <-deadlineObserved:
	case err := <-done:
		t.Fatalf("run did not reach the gated loader: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("run deadline did not interrupt DNS admission")
	}
	if !errors.Is(context.Cause(effective), context.DeadlineExceeded) || parent.Err() != nil {
		t.Fatalf("fixture did not establish a run-only deadline: cause=%v parent=%v", context.Cause(effective), parent.Err())
	}
	if err := scheduler.Close(); err != nil {
		t.Fatal(err)
	}
	releaseLoader()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, queue.ErrSchedulerClosed) {
			t.Fatalf("later scheduler close overwrote effective run deadline: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("producer failed to finish after loader release")
	}
	stored, err := runs.GetByID(context.Background(), run.ID)
	if err != nil || stored.State != domain.ProbeRunStateExpired || run.State != domain.ProbeRunStateExpired {
		t.Fatalf("first terminal result is not expired: stored=%+v local=%s err=%v", stored, run.State, err)
	}
	baseline := latestDNSObservation(t, observations, "deadline-node")
	if baseline.Attempt == nil || baseline.Attempt.Executed || baseline.Attempt.Reason != "deadline_exceeded" || baseline.Verdict != domain.VerdictSkipped {
		t.Fatalf("deadline created transport evidence or wrong control reason: %+v", baseline)
	}
	if scheduler.PeakActiveCount() != 0 || scheduler.PeakQueuedCount() != 0 {
		t.Fatal("pre-submit deadline admitted transport work")
	}
}
