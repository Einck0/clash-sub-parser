package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"clash-sub-parser/internal/domain"
)

const (
	runnerRiskProvider      = "scamalytics"
	runnerRiskSchemaVersion = "v1"
)

// Persisted enablement is only one prerequisite. Startup currently has no
// official API adapter, credential resolver or provider-budget executor. Never
// treat a settings row as permission to fall back to the legacy web scraper.
func (r *DefaultRunner) riskProviderPrerequisite(ctx context.Context) (string, error) {
	if r.riskProviders == nil {
		return "risk_provider_not_configured", nil
	}
	settings, err := r.riskProviders.Get(ctx, runnerRiskProvider, runnerRiskSchemaVersion)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "cancelled", err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return "deadline_exceeded", err
		}
		if de, ok := domain.AsDomainError(err); ok && de.Code == "ip_risk_provider_settings_not_found" {
			return "risk_provider_not_configured", nil
		}
		return "risk_provider_settings_read_failed", errors.Join(errProbeRiskSettings, fmt.Errorf("read IP risk provider settings: %w", err))
	}
	if settings == nil {
		return "risk_provider_not_configured", nil
	}
	if !settings.Enabled {
		return "risk_provider_disabled", nil
	}
	if settings.Provider != runnerRiskProvider || settings.SchemaVersion != runnerRiskSchemaVersion || settings.Validate() != nil {
		return "risk_provider_configuration_invalid", nil
	}
	return "risk_provider_adapter_unavailable", nil
}

// Record the unexecuted prerequisite outcome, never a normalized provider result
// or an invented network error. Real storage/read failures still fail the run.
func (r *DefaultRunner) recordRiskNotExecuted(parent context.Context, run *domain.ProbeRun, node domain.Node, reason string, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	if meter, _ := parent.Value(runMeterKey{}).(*runMeter); meter != nil && meter.seen != nil {
		meter.mu.Lock()
		meter.seen[node.LogicalID+"/"+string(domain.ProbeKindIPRisk)] = true
		meter.mu.Unlock()
	}
	if ledger, ok := r.runs.(domain.ProbeItemRepository); ok {
		state := "skipped"
		if errors.Is(cause, context.Canceled) {
			state = "cancelled"
		} else if errors.Is(cause, context.DeadlineExceeded) {
			state = "expired"
		} else if cause != nil {
			state = "failed"
		}
		return errors.Join(cause, ledger.TransitionItem(ctx, domain.ProbeItemID(run.ID, node.LogicalID, domain.ProbeKindIPRisk), state, reason))
	}
	// Historical/non-ledger repositories retain explicit unexecuted evidence.
	// This is not proof of an attempted provider query or a risk score.
	now := r.clock().UTC()
	prof := profileForKind(domain.ProbeKindIPRisk)
	obs := &domain.ProbeObservation{
		ID: domain.MustNewUUIDv7(), ProbeRunID: run.ID, NodeLogicalID: node.LogicalID,
		Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictSkipped, ObservedAt: now,
		RedactedSummary: "reason=" + reason,
		EvidenceDigest:  domain.ComputeProbeEvidenceDigest(run.ID, node.LogicalID, prof.Version, domain.VerdictSkipped, 0, reason),
		Attempt: &domain.ProbeAttemptEvidence{
			Executed: false, Category: "prerequisite_not_met", Reason: reason, RawVerdict: domain.VerdictSkipped,
			ConfigFingerprint: nodeFingerprint(node), ConfigRevision: run.ConfigRevision,
			Profile: prof.Version, Contract: prof.Contract, Source: "csp-runner",
			AttemptID: run.ID + "/" + node.LogicalID + "/" + string(domain.ProbeKindIPRisk), StartedAt: now, FinishedAt: now,
		},
	}
	if node.ConnectionRevision > 0 {
		revision := node.ConnectionRevision
		obs.ConnectionRevision = &revision
	}
	obs.SyncEvidenceData()
	if err := r.observations.Create(ctx, obs); err != nil {
		return errors.Join(cause, errProbeEvidenceSave, fmt.Errorf("persist unexecuted risk evidence: %w", err))
	}
	return cause
}
