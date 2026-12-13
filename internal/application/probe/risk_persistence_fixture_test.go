package probe_test

import (
	"context"
	"net/http"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/profiles"
)

// Controlled parser output enters the real persistence boundary directly. This
// fixture proves normalization/linkage, never deployable provider readiness or
// an official API integration. The client must be a test-owned transport.
func persistControlledRiskResult(ctx context.Context, runner *probe.DefaultRunner, run *domain.ProbeRun, node domain.Node, client *http.Client) error {
	cap := platform.CheckIPRisk(ctx, client, "")
	obs := controlledRiskObservation(run, node, cap.Verdict, cap.RiskScore, cap.Reason)
	return probe.PersistObservationForTest(runner, ctx, obs)
}

func controlledRiskObservation(run *domain.ProbeRun, node domain.Node, verdict domain.ProbeVerdict, score, reason string) *domain.ProbeObservation {
	now := domain.NowUTC()
	profile := profiles.IPRisk()
	obs := &domain.ProbeObservation{
		ID: domain.MustNewUUIDv7(), ProbeRunID: run.ID, NodeLogicalID: node.LogicalID,
		Kind: domain.ProbeKindIPRisk, Verdict: verdict, ObservedAt: now,
		RiskScore: score, RedactedSummary: "reason=" + reason,
		EvidenceDigest: domain.ComputeProbeEvidenceDigest(run.ID, node.LogicalID, profile.Version, verdict, 200, reason),
		Attempt:        &domain.ProbeAttemptEvidence{Executed: true, Reason: reason, RawVerdict: verdict, StartedAt: now, FinishedAt: now},
	}
	if node.ConnectionRevision > 0 {
		revision := node.ConnectionRevision
		obs.ConnectionRevision = &revision
	}
	obs.SyncEvidenceData()
	return obs
}
