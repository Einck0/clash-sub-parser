package probe

import (
	"errors"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestProbeFailureStagesAreAllowlistedAndSeparateControlOutcomes(t *testing.T) {
	for _, tc := range []struct {
		kind    domain.ProbeKind
		verdict domain.ProbeVerdict
		reason  string
		dialErr bool
		want    string
	}{
		{domain.ProbeKindGeo, domain.VerdictError, "transport_error", false, "transport"},
		{domain.ProbeKindGeo, domain.VerdictError, "timeout", false, "timeout"},
		{domain.ProbeKindGeo, domain.VerdictError, "contract_drift", false, "parse"},
		{domain.ProbeKindIPRisk, domain.VerdictError, "risk_candidate_invalid", false, "parse"},
		{domain.ProbeKindIPRisk, domain.VerdictError, "opaque-secret https://private.invalid/?token=x", false, "query"},
		{domain.ProbeKindGeo, domain.VerdictError, "connection refused", true, "dial"},
		{domain.ProbeKindGeo, domain.VerdictSkipped, "cancelled", false, ""},
		{domain.ProbeKindIPRisk, domain.VerdictSkipped, "risk_request_budget_exhausted", false, ""},
		{domain.ProbeKindGeo, domain.VerdictUnknown, "risk_score_unavailable", false, ""},
	} {
		var err error
		if tc.dialErr {
			err = errors.New("synthetic dial failure")
		}
		if got := probeFailureStage(tc.kind, tc.verdict, tc.reason, err); got != tc.want {
			t.Errorf("%s %s %q: stage=%q want %q", tc.kind, tc.verdict, tc.reason, got, tc.want)
		}
	}
}
