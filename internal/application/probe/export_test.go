package probe

import (
	"context"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/iprisk"
)

// Legacy parser/persistence regression fixtures explicitly construct a candidate
// here. They cannot prove runner admission, provider protocol or live capability.
func PersistObservationForTest(r *DefaultRunner, ctx context.Context, obs *domain.ProbeObservation) error {
	if obs.Kind != domain.ProbeKindIPRisk || r.riskObs == nil {
		return r.persistObservation(ctx, obs)
	}
	candidate := &iprisk.NormalizedRiskCandidate{
		Provider: runnerRiskProvider, ProviderSchemaVersion: runnerRiskSchemaVersion,
		Status: domain.IPRiskStatusError, NetworkClass: domain.NetworkClassUnknown,
		ObservedAt: obs.ObservedAt, ExpiresAt: obs.ObservedAt.Add(24 * time.Hour),
		RawSummary: obs.RedactedSummary,
	}
	if score, ok := domain.ParseIPRiskScore(obs.RiskScore); ok && obs.Verdict == domain.VerdictAvailable {
		candidate.Score, candidate.Status = &score, domain.IPRiskStatusAvailable
	} else if obs.Verdict == domain.VerdictUnknown {
		candidate.Status = domain.IPRiskStatusUnknown
	}
	risk, err := candidate.ToObservation(obs.NodeLogicalID, "sha256:"+strings.Repeat("b", 64), obs.EvidenceDigest)
	if err != nil {
		return err
	}
	return r.persistRiskObservation(ctx, obs, risk)
}

var ExecutionFailureReasonForTest = executionFailureReason
