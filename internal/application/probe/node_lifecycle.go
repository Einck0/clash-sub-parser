package probe

import (
	"context"
	"errors"
	"sync"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/queue"
)

// runNodePlans submits immutable node plans. Execute owns the complete lifetime,
// including every child join, persistence tail and session cleanup. Queue waiters
// do not create a session or reserve a second slot for a busy LogicalID.
func (r *DefaultRunner) runNodePlans(ctx context.Context, run *domain.ProbeRun, nodes []domain.Node, kinds []domain.ProbeKind, pool *nodeSessionPool, budget *platform.BodyBudget, notifyCtx context.Context) error {
	var mu sync.Mutex
	var firstFatal, operational error
	fatalNodes := make(map[string]bool)
	systemic := false
	record := func(id string, err error) {
		if err == nil || (ctx.Err() != nil && (err == context.Canceled || err == context.DeadlineExceeded)) {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if isFatalDialError(err) {
			fatalNodes[id] = true
			if firstFatal == nil {
				firstFatal = err
			}
			systemic = systemic || errors.Is(err, ErrProbeDialingNotConfigured)
		} else {
			operational = errors.Join(operational, err)
		}
	}
	mode := queue.EnqueueManual
	if run.ActorScope == "system:periodic-probe" {
		mode = queue.EnqueueAutomatic
	}
	var wg sync.WaitGroup
	var submitErr error
	for _, node := range nodes {
		node := node
		var session *nodeSession // constructed only after node admission
		var tailOnce sync.Once
		var tailErr error
		finish := func() error {
			tailOnce.Do(func() {
				if session != nil {
					tailErr = session.close()
				}
				tailErr = errors.Join(tailErr, r.recordNotExecuted(ctx, run, []domain.Node{node}, kinds, ctx, budget))
			})
			return tailErr
		}
		task := queue.Task{
			ID: run.ID + "/" + node.LogicalID, RunID: run.ID, LogicalID: node.LogicalID,
			Kinds: kinds, Mode: mode, Context: ctx,
			OnAdmit: func() error { return r.queueNodeItems(ctx, run, node, kinds) },
			Execute: func(execCtx context.Context) error {
				session = pool.sessionFor(node)
				return r.executeNodePlan(execCtx, run, node, kinds, session, record)
			},
			Finalize: func(error) error { return finish() },
			OnComplete: func(err error) {
				// Scheduler joins the persistence/cleanup tail before freeing an
				// active slot, including cancellation before Execute can start.
				record(node.LogicalID, err)
				wg.Done()
			},
		}
		wg.Add(1)
		if err := r.scheduler.SubmitWithContext(ctx, task); err != nil {
			wg.Done()
			submitErr = producerContextError(ctx, err)
			break
		}
	}
	notifyTasksEnqueued(notifyCtx)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		r.scheduler.CancelRun(run.ID)
		<-done
	case <-done:
	}
	mu.Lock()
	defer mu.Unlock()
	if ctx.Err() != nil {
		return errors.Join(context.Cause(ctx), submitErr, operational)
	}
	if operational != nil || submitErr != nil {
		return errors.Join(submitErr, operational)
	}
	if systemic || len(fatalNodes) == len(nodes) {
		return firstFatal
	}
	return nil
}

// executeNodePlan is the node-local DAG. Geo is a data dependency only when
// selected; speed does not consume geo evidence. A failed Geo result still
// admits other selected children with no invented region/identity evidence.
func (r *DefaultRunner) executeNodePlan(ctx context.Context, run *domain.ProbeRun, node domain.Node, kinds []domain.ProbeKind, session *nodeSession, record func(string, error)) error {
	execute := func(kind domain.ProbeKind) (domain.ProbeVerdict, error) {
		verdict, err := r.executeNodeItem(ctx, run, node, kind, session)
		record(node.LogicalID, err)
		return verdict, err
	}
	_, baselineErr := execute(domain.ProbeKindBaseline)
	meter, _ := session.sessionCtx.Value(runMeterKey{}).(*runMeter)
	meter.mu.Lock()
	passed := meter.baseline[node.LogicalID] == domain.VerdictAvailable
	meter.mu.Unlock()
	if baselineErr != nil || !passed || ctx.Err() != nil {
		return nil // record retains infrastructure failures; tail skips dependencies
	}
	var wg sync.WaitGroup
	launch := func(kind domain.ProbeKind) {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = execute(kind) }()
	}
	geo := false
	for _, kind := range kinds {
		if kind == domain.ProbeKindSpeed {
			launch(kind)
		} else if kind == domain.ProbeKindGeo {
			geo = true
		}
	}
	if geo {
		_, _ = execute(domain.ProbeKindGeo)
	}
	if ctx.Err() == nil {
		for _, kind := range kinds {
			if kind != domain.ProbeKindBaseline && kind != domain.ProbeKindGeo && kind != domain.ProbeKindSpeed {
				launch(kind)
			}
		}
	}
	wg.Wait()
	return nil
}

func (r *DefaultRunner) queueNodeItems(ctx context.Context, run *domain.ProbeRun, node domain.Node, kinds []domain.ProbeKind) error {
	ledger, ok := r.runs.(domain.ProbeItemRepository)
	if !ok {
		return nil
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, kind := range kinds {
		if err := ledger.TransitionItem(persistCtx, domain.ProbeItemID(run.ID, node.LogicalID, kind), "queued", ""); err != nil {
			return err
		}
	}
	return nil
}
