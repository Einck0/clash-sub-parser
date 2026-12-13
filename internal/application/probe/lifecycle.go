package probe

import (
	"context"
	"errors"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/queue"
)

var (
	errProbeEvidenceSave = errors.New("probe_evidence_save_failed")
	errProbeRiskSave     = errors.New("probe_risk_save_failed")
	errProbeRiskSettings = errors.New("probe_risk_settings_read_failed")
	errProbeRiskBudget   = errors.New("risk_budget_storage_failed")
)

// executionFailureReason returns a safe code, never raw transport/storage errors.
func executionFailureReason(err error) string {
	var admission *dnsruntime.AdmissionError
	if errors.As(err, &admission) {
		return admission.Code
	}
	if de, ok := domain.AsDomainError(err); ok && de.Code == "execution_start_failed" {
		return de.Code
	}
	switch {
	case errors.Is(err, errProbeEvidenceSave):
		return "observation_save_failed"
	case errors.Is(err, errProbeRiskSave):
		return "risk_result_save_failed"
	case errors.Is(err, errProbeRiskSettings):
		return "risk_provider_settings_read_failed"
	case errors.Is(err, errProbeRiskBudget):
		return "risk_budget_storage_failed"
	case errors.Is(err, ErrProbeDialingNotConfigured):
		return "probe_dialing_not_configured"
	case errors.Is(err, ErrCredentialsUnavailable):
		return "credentials_unavailable"
	case errors.Is(err, ErrClientBuildFailed):
		return "client_build_failed"
	case errors.Is(err, queue.ErrSchedulerClosed):
		return "scheduler_closed"
	default:
		return "execution_failed"
	}
}

func updateRunOutcome(ctx context.Context, runs domain.ProbeRunRepository, id string, state domain.ProbeRunState, cause error) error {
	reason := ""
	if state == domain.ProbeRunStateFailed {
		reason = executionFailureReason(cause)
	}
	if handled, err := captureRunOutcome(ctx, runs, id, state, reason); handled {
		return err
	}
	if repo, ok := runs.(domain.ProbeRunOutcomeRepository); ok {
		return repo.UpdateOutcome(ctx, id, state, reason)
	}
	return runs.UpdateState(ctx, id, state)
}

// producerContextError restores the causal stop reason when an interruptible
// boundary returns only ctx.Err(). Never replace an independent storage/runtime
// failure with a cancellation inferred from the scheduler's later state.
func producerContextError(ctx context.Context, err error) error {
	if err != nil && err == ctx.Err() {
		return context.Cause(ctx)
	}
	return err
}

// A terminal header can be retired while its accepted producer unwinds. The
// short-lived receipt proves that exact run's outcome without restoring history.
func readAcceptedRun(ctx context.Context, runs domain.ProbeRunRepository, accepted *domain.ProbeRun) (*domain.ProbeRun, error) {
	current, err := runs.GetByID(ctx, accepted.ID)
	if de, ok := domain.AsDomainError(err); ok && de.Category == domain.CategoryNotFound {
		current, err = runs.GetByIdempotencyKey(ctx, accepted.ActorScope, accepted.IdempotencyKey)
		if err == nil && current.ID != accepted.ID {
			return nil, domain.NewConflictError("probe_identity_changed", "accepted run identity no longer matches")
		}
	}
	return current, err
}

// finishRun reconciles a producer's result with the persisted lifecycle. A
// direct periodic producer can outlive Cancel without its context being stopped;
// neither early planning failure nor late completion may replace that terminal
// fact. Cancellation admission remains owned by Run until its deferred release.
func (r *DefaultRunner) finishRun(ctx context.Context, run *domain.ProbeRun, state domain.ProbeRunState, cause error) error {
	cause = producerContextError(ctx, cause)
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	adoptTerminal := func(current *domain.ProbeRun) (error, bool) {
		if !current.IsTerminal() {
			return nil, false
		}
		if de, ok := cause.(*domain.DomainError); ok && (de.Code == "run_terminal" || de.Code == "invalid_state_transition") &&
			(current.State == domain.ProbeRunStateCancelled || current.State == domain.ProbeRunStateExpired) {
			cause = nil // this conflict is explained by the authoritative terminal fact
		}
		run.State, run.UpdatedAt = current.State, current.UpdatedAt
		switch current.State {
		case domain.ProbeRunStateCancelled:
			return errors.Join(cause, context.Canceled), true
		case domain.ProbeRunStateExpired:
			return errors.Join(cause, context.DeadlineExceeded), true
		default:
			if cause == nil && current.State != state {
				return domain.NewConflictError("run_terminal", "probe run finished with a different terminal result"), true
			}
			return cause, true
		}
	}
	current, err := readAcceptedRun(persistCtx, r.runs, run)
	if err != nil {
		return errors.Join(cause, err)
	}
	if result, terminal := adoptTerminal(current); terminal {
		return result
	}
	if state == domain.ProbeRunStateFailed {
		switch {
		case errors.Is(context.Cause(ctx), queue.ErrSchedulerClosed):
			// Closing admission also interrupts tasks, whose errors may wrap
			// context.Canceled. The producer's cause is still scheduler loss.
			cause = errors.Join(cause, queue.ErrSchedulerClosed)
		case errors.Is(cause, context.DeadlineExceeded), errors.Is(context.Cause(ctx), context.DeadlineExceeded):
			state = domain.ProbeRunStateExpired
			cause = errors.Join(cause, context.DeadlineExceeded)
		case errors.Is(cause, context.Canceled), errors.Is(context.Cause(ctx), context.Canceled):
			state = domain.ProbeRunStateCancelled
			cause = errors.Join(cause, context.Canceled)
		}
	}
	if err := updateRunOutcome(persistCtx, r.runs, run.ID, state, cause); err != nil {
		// Cancel/recovery may have committed between our read and guarded write.
		// Only a lifecycle conflict can be superseded by that terminal fact;
		// storage failures must still surface to the caller.
		if de, ok := domain.AsDomainError(err); ok && de.Code == "invalid_state_transition" {
			current, readErr := readAcceptedRun(persistCtx, r.runs, run)
			if readErr != nil {
				return errors.Join(cause, err, readErr)
			}
			if result, terminal := adoptTerminal(current); terminal {
				return result
			}
		}
		return errors.Join(cause, err)
	}
	return errors.Join(cause, run.TransitionTo(state))
}
