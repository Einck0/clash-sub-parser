package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/platform"
)

// persistObservation keeps independently collected evidence even when its
// normalized risk projection cannot be saved. Admission and network execution
// precede this boundary; a successful append never proves provider readiness.
func (r *DefaultRunner) persistObservation(ctx context.Context, obs *domain.ProbeObservation) error {
	if err := r.observations.Create(ctx, obs); err != nil {
		return errors.Join(errProbeEvidenceSave, fmt.Errorf("persist probe evidence: %w", err))
	}
	if r.riskObs == nil || obs.Kind != domain.ProbeKindIPRisk {
		return nil
	}
	status := domain.IPRiskStatusError
	var score, confidence *int
	if obs.Verdict == domain.VerdictAvailable {
		if parsed, ok := platform.ParseRiskScore(obs.RiskScore); ok {
			status, score = domain.IPRiskStatusAvailable, &parsed
			value := 80
			confidence = &value
		} else {
			status = domain.IPRiskStatusUnknown
		}
	} else if obs.Verdict == domain.VerdictUnknown {
		status = domain.IPRiskStatusUnknown
	}
	risk := &domain.IPRiskObservation{
		ID: domain.MustNewUUIDv7(), NodeLogicalID: obs.NodeLogicalID,
		ExitIdentityDigest: obs.EvidenceDigest,
		Provider:           runnerRiskProvider, ProviderSchemaVersion: runnerRiskSchemaVersion,
		ObservedAt: obs.ObservedAt, ExpiresAt: obs.ObservedAt.Add(24 * time.Hour),
		Status: status, Score: score, Confidence: confidence,
		NetworkClass:   domain.NetworkClassUnknown,
		EvidenceDigest: obs.EvidenceDigest, RedactedSummary: obs.RedactedSummary,
		ProbeObservationID: &obs.ID,
	}
	if err := r.riskObs.Create(ctx, risk); err != nil {
		var diagnosticErr error
		if ledger, ok := r.runs.(domain.ProbeItemResultErrorRepository); ok {
			diagnosticErr = ledger.RecordItemResultError(ctx, domain.ProbeItemID(obs.ProbeRunID, obs.NodeLogicalID, obs.Kind), "risk_result_save_failed")
		}
		return errors.Join(errProbeRiskSave, fmt.Errorf("persist normalized risk evidence: %w", err), diagnosticErr)
	}
	return nil
}
