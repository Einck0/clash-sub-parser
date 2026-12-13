package probe

import (
	"context"
	"errors"
	"time"

	"clash-sub-parser/internal/domain"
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

// executeNodeItem persists running immediately before this child's execution.
// Queued was already committed for the complete plan at node admission. Results
// still use the existing guarded item/observation transaction; infrastructure
// failures retain their actual item outcome rather than fabricating observations.
func (r *DefaultRunner) executeNodeItem(ctx context.Context, run *domain.ProbeRun, node domain.Node, kind domain.ProbeKind, session *nodeSession) (domain.ProbeVerdict, error) {
	ledger, ok := r.runs.(domain.ProbeItemRepository)
	if !ok {
		return r.executeTaskWithVerdict(ctx, run, node, kind, session)
	}
	persist := func(state, reason string) error {
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return ledger.TransitionItem(persistCtx, domain.ProbeItemID(run.ID, node.LogicalID, kind), state, reason)
	}
	if err := persist("running", ""); err != nil {
		return domain.VerdictUnknown, err
	}
	var verdict domain.ProbeVerdict
	err := ctx.Err()
	if err == nil {
		verdict, err = r.executeTaskWithVerdict(ctx, run, node, kind, session)
	}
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
	}
	return verdict, err
}
