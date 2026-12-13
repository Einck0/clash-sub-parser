package probe

import (
	"context"
	"errors"
	"fmt"

	"clash-sub-parser/internal/domain"
)

// Probe evidence remains useful even when a normalized projection cannot save.
// A score string alone is not a provider candidate or exit-identity proof.
func (r *DefaultRunner) persistObservation(ctx context.Context, obs *domain.ProbeObservation) error {
	if err := r.observations.Create(ctx, obs); err != nil {
		return errors.Join(errProbeEvidenceSave, fmt.Errorf("persist probe evidence: %w", err))
	}
	return nil
}

func (r *DefaultRunner) persistRiskObservation(ctx context.Context, obs *domain.ProbeObservation, risk *domain.IPRiskObservation) error {
	if err := r.persistObservation(ctx, obs); err != nil {
		return err
	}
	risk.ProbeObservationID = &obs.ID
	ttl := risk.ExpiresAt.Sub(risk.ObservedAt)
	risk.ObservedAt = obs.ObservedAt
	risk.ExpiresAt = obs.ObservedAt.Add(ttl)
	if err := r.riskObs.Create(ctx, risk); err != nil {
		var diagnosticErr error
		if ledger, ok := r.runs.(domain.ProbeItemResultErrorRepository); ok {
			diagnosticErr = ledger.RecordItemResultError(ctx, domain.ProbeItemID(obs.ProbeRunID, obs.NodeLogicalID, obs.Kind), "risk_result_save_failed")
		}
		return errors.Join(errProbeRiskSave, fmt.Errorf("persist normalized risk evidence: %w", err), diagnosticErr)
	}
	return nil
}
