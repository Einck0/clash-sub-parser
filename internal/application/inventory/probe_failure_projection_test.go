package inventory

import (
	"encoding/json"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestFailureProjectionKeepsIndependentCurrentEvidence(t *testing.T) {
	now := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	revision := int64(71)
	observation := func(kind domain.ProbeKind, verdict domain.ProbeVerdict, reason, stage string) domain.ProbeObservation {
		obs := domain.ProbeObservation{Kind: kind, Verdict: verdict, ObservedAt: now, ConnectionRevision: &revision,
			Attempt: &domain.ProbeAttemptEvidence{Executed: true, Reason: reason, FailureStage: stage}}
		obs.SyncEvidenceData()
		// Exercise the same JSON hydration used by SQLite reads, without altering
		// immutable evidence or inferring results from other dimensions.
		stored := domain.ProbeObservation{Kind: kind, Verdict: verdict, ObservedAt: now, ConnectionRevision: &revision, EvidenceData: obs.EvidenceData}
		stored.SyncEvidenceData()
		return stored
	}
	baseline := observation(domain.ProbeKindBaseline, domain.VerdictAvailable, "contract_matched", "")
	baseline.LatencyMS = 414
	geo := observation(domain.ProbeKindGeo, domain.VerdictError, "transport_error", "transport")
	risk := observation(domain.ProbeKindIPRisk, domain.VerdictError, "transport_error", "risk_score")
	streaming := observation(domain.ProbeKindStreaming, domain.VerdictAvailable, "contract_matched", "")
	streaming.Platforms = map[string]domain.PlatformCapability{
		"netflix": {Verdict: domain.VerdictAvailable, Region: "US"},
		"disney":  {Verdict: domain.VerdictAvailable, Region: "US"},
		"youtube": {Verdict: domain.VerdictAvailable, Region: "US"},
	}
	view := NodeView{ConnectionRevision: revision}
	applyProbeObservationsToView(&view, map[domain.ProbeKind]domain.ProbeObservation{
		domain.ProbeKindBaseline: baseline, domain.ProbeKindGeo: geo,
		domain.ProbeKindIPRisk: risk, domain.ProbeKindStreaming: streaming,
	}, now)
	if view.HealthStatus != "healthy" || view.LatencyMS == nil || *view.LatencyMS != 414 {
		t.Fatalf("auxiliary failures changed baseline: %+v", view)
	}
	for _, kind := range []string{"geo", "ip_risk"} {
		cap := view.Capabilities[kind]
		if cap.Verdict != domain.VerdictError || cap.Reason != "transport_error" || cap.Executed == nil || !*cap.Executed || cap.Stale || cap.RiskScore != "" || cap.Region != "" {
			t.Fatalf("failure lost or fabricated evidence: %+v", cap)
		}
	}
	if view.Capabilities["ip_risk"].FailureStage != "risk_score" || len(view.Capabilities["streaming"].Platforms) != 3 {
		t.Fatalf("independent stage/platform evidence lost: %+v", view.Capabilities)
	}
	encoded, err := json.Marshal(view.Capabilities)
	if err != nil || !json.Valid(encoded) {
		t.Fatalf("API projection: %s %v", encoded, err)
	}
}

func TestFailureProjectionDistinguishesAbsentFalseAndHistoricalAttempts(t *testing.T) {
	now := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	revision, previous := int64(2), int64(1)
	view := NodeView{ConnectionRevision: revision}
	applyProbeObservationsToView(&view, nil, now)
	if !view.ProbeMissing || view.Capabilities != nil {
		t.Fatalf("missing evidence became failure: %+v", view)
	}
	for _, tc := range []struct {
		name     string
		attempt  *domain.ProbeAttemptEvidence
		revision *int64
		stale    bool
	}{
		{"historical without attempt", nil, &previous, true},
		{"not executed", &domain.ProbeAttemptEvidence{Executed: false, Reason: "dependency_skipped"}, &revision, false},
		{"executed", &domain.ProbeAttemptEvidence{Executed: true, Reason: "timeout"}, &revision, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obs := domain.ProbeObservation{Kind: domain.ProbeKindGeo, Verdict: domain.VerdictUnknown, ObservedAt: now, ConnectionRevision: tc.revision, Attempt: tc.attempt}
			applyProbeObservationsToView(&view, map[domain.ProbeKind]domain.ProbeObservation{domain.ProbeKindGeo: obs}, now)
			cap := view.Capabilities["geo"]
			if cap.Verdict != obs.Verdict || cap.Stale != tc.stale || (cap.Executed == nil) != (tc.attempt == nil) {
				t.Fatalf("attempt attribution: %+v", cap)
			}
			if tc.attempt != nil && *cap.Executed != tc.attempt.Executed {
				t.Fatalf("execution was invented: %+v", cap)
			}
		})
	}
}
