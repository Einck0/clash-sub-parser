package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/iprisk"
)

const (
	runnerRiskProvider      = "scamalytics"
	runnerRiskSchemaVersion = "v1"
)

type riskExecution struct {
	provider   iprisk.Provider
	settings   domain.IPRiskProviderSettings
	credential []byte
}

type privateRiskError struct{ cause error }

func (e privateRiskError) Error() string { return "risk provider settings read failed" }
func (e privateRiskError) Unwrap() error { return e.cause }

// The built-in public adapter is ready without a commercial account. Injected
// credential adapters retain their own settings/credential admission below.
func (r *DefaultRunner) prepareRiskProvider(ctx context.Context) (*riskExecution, string, error) {
	if r.riskRegistry != nil {
		if provider, ok := r.riskRegistry.Get(runnerRiskProvider, iprisk.PublicScamalyticsSchema); ok {
			return r.preparePublicRiskProvider(ctx, provider)
		}
	}
	if r.riskProviders == nil {
		return nil, "risk_provider_not_configured", nil
	}
	settings, err := r.riskProviders.Get(ctx, runnerRiskProvider, runnerRiskSchemaVersion)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, "cancelled", err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, "deadline_exceeded", err
		}
		if de, ok := domain.AsDomainError(err); ok && de.Code == "ip_risk_provider_settings_not_found" {
			return nil, "risk_provider_not_configured", nil
		}
		return nil, "risk_provider_settings_read_failed", errors.Join(errProbeRiskSettings, privateRiskError{cause: err})
	}
	if settings == nil {
		return nil, "risk_provider_not_configured", nil
	}
	if !settings.Enabled {
		return nil, "risk_provider_disabled", nil
	}
	if settings.Provider != runnerRiskProvider || settings.SchemaVersion != runnerRiskSchemaVersion || settings.Validate() != nil {
		return nil, "risk_provider_configuration_invalid", nil
	}
	if r.riskRegistry == nil {
		return nil, "risk_provider_adapter_unavailable", nil
	}
	provider, ok := r.riskRegistry.Get(settings.Provider, settings.SchemaVersion)
	if !ok {
		return nil, "risk_provider_adapter_unavailable", nil
	}
	if r.riskObs == nil {
		return nil, "risk_result_store_unavailable", nil
	}
	if r.riskCredentials == nil {
		return nil, "risk_credentials_unavailable", nil
	}
	if r.riskBudget == nil {
		return nil, "risk_request_budget_unavailable", nil
	}
	credential, err := r.riskCredentials.Resolve(ctx, settings.SecretReference)
	if err != nil {
		clear(credential)
		if ctx.Err() != nil {
			return nil, "cancelled", ctx.Err()
		}
		return nil, "risk_credentials_unavailable", nil
	}
	if len(credential) == 0 || provider.ValidateCredentials(credential) != nil {
		clear(credential)
		return nil, "risk_credentials_invalid", nil
	}
	return &riskExecution{provider: provider, settings: *settings, credential: credential}, "", nil
}

// Public readiness is seeded lazily through the normal settings repository so
// canonical evidence retains its provider FK, without any dummy secret reference.
func (r *DefaultRunner) preparePublicRiskProvider(ctx context.Context, provider iprisk.Provider) (*riskExecution, string, error) {
	if r.riskProviders == nil {
		return nil, "risk_provider_not_configured", nil
	}
	if r.riskObs == nil {
		return nil, "risk_result_store_unavailable", nil
	}
	if r.riskBudget == nil {
		return nil, "risk_request_budget_unavailable", nil
	}
	settings, err := r.riskProviders.Get(ctx, runnerRiskProvider, iprisk.PublicScamalyticsSchema)
	if de, ok := domain.AsDomainError(err); ok && de.Code == "ip_risk_provider_settings_not_found" {
		defaults := iprisk.PublicScamalyticsSettings()
		if r.scheduler != nil {
			defaults.MaxConcurrency = r.scheduler.NodeCapacity()
		}
		if err = r.riskProviders.Upsert(ctx, &defaults); err == nil {
			settings = &defaults
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, "cancelled", ctx.Err()
		}
		return nil, "risk_provider_settings_read_failed", errors.Join(errProbeRiskSettings, privateRiskError{cause: err})
	}
	if settings == nil || settings.Provider != runnerRiskProvider || settings.SchemaVersion != iprisk.PublicScamalyticsSchema || settings.SecretReference != "" || settings.Validate() != nil {
		return nil, "risk_provider_configuration_invalid", nil
	}
	if !settings.Enabled {
		return nil, "risk_provider_disabled", nil
	}
	// Public-provider concurrency is application capacity, not an account
	// quota. Derive only that dimension from the node scheduler; preserve the
	// persisted minute/day allowance, request limits and outstanding leases.
	effective := *settings
	if r.scheduler != nil {
		effective.MaxConcurrency = r.scheduler.NodeCapacity()
	}
	return &riskExecution{provider: provider, settings: effective}, "", nil
}

// Record the unexecuted prerequisite outcome, never a normalized provider result
// or an invented network error. Real storage/read failures still fail the run.
func (r *DefaultRunner) recordRiskNotExecuted(parent context.Context, run *domain.ProbeRun, node domain.Node, reason string, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	markSaved := func() {
		if meter, _ := parent.Value(runMeterKey{}).(*runMeter); meter != nil {
			meter.mu.Lock()
			if meter.seen != nil {
				meter.seen[node.LogicalID+"/"+string(domain.ProbeKindIPRisk)] = true
			}
			meter.mu.Unlock()
		}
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
		err := ledger.TransitionItem(ctx, domain.ProbeItemID(run.ID, node.LogicalID, domain.ProbeKindIPRisk), state, reason)
		if err == nil {
			markSaved()
		}
		return errors.Join(cause, err)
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
	markSaved()
	return cause
}
