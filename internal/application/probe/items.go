package probe

import (
	"context"
	"errors"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

func probePlanSource(run *domain.ProbeRun) string {
	if run.ActorScope == "system:periodic-probe" {
		return "periodic"
	}
	if run.ActorScope == "maintenance" {
		return "maintenance"
	}
	return "manual"
}

// All pipeline stages, including coordinator-direct runs, pass through this
// boundary. Queued is persisted under scheduler admission, not before waiting
// for space. Running is persisted before any dial/network action.
func (r *DefaultRunner) submitTask(ctx context.Context, task queue.Task, recordErr func(string, error)) error {
	ledger, ok := r.runs.(domain.ProbeItemRepository)
	if !ok {
		return r.scheduler.SubmitWithContext(ctx, task)
	}
	task.ID = domain.ProbeItemID(task.RunID, task.LogicalID, task.Kind)
	persist := func(state, reason string) error {
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return ledger.TransitionItem(persistCtx, task.ID, state, reason)
	}
	task.OnAdmit = func() error { return persist("queued", "") }
	task.OnDiscard = func(reason string) error { return persist("skipped", reason) }
	execute, complete := task.Execute, task.OnComplete
	task.Execute = func(execCtx context.Context) error {
		if err := persist("running", ""); err != nil {
			return err
		}
		if err := execCtx.Err(); err != nil {
			return err
		}
		return execute(execCtx)
	}
	task.OnComplete = func(err error) {
		if err != nil {
			state, reason := "failed", executionFailureReason(err)
			if errors.Is(err, context.DeadlineExceeded) {
				state, reason = "expired", "deadline_exceeded"
			} else if errors.Is(err, context.Canceled) {
				state, reason = "cancelled", "cancelled"
			}
			transitionErr := persist(state, reason)
			if de, ok := domain.AsDomainError(transitionErr); ok && de.Code == "item_terminal_or_out_of_order" {
				transitionErr = nil
			}
			err = errors.Join(err, transitionErr)
			recordErr(task.LogicalID, err)
		}
		if complete != nil {
			complete(err)
		}
	}
	return r.scheduler.SubmitWithContext(ctx, task)
}
