package domain_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestDNSAttemptSafeDetailAndEvidenceRoundTrip(t *testing.T) {
	generation := domain.MustNewUUIDv7()
	detail := domain.SanitizeSafeDetail(map[string]any{"stage": "baseline", "code": "transport_error", "dns_source": "saved", "dns_revision": int64(9), "dns_generation": generation, "elapsed_ms": 42, "configured_timeout_ms": 5000, "url": "https://secret.example/?token=secret", "answers": []string{"192.0.2.1"}, "ech": "secret-bytes"})
	if detail.DNS == nil || detail.DNS.Source != "saved" || detail.DNS.SettingsRevision != 9 || detail.DNS.Generation != generation || detail.ElapsedMS != 42 || detail.ConfiguredTimeoutMS != 5000 || detail.Timeout != 0 {
		t.Fatalf("lost safe DNS evidence: %+v", detail)
	}
	obs := domain.ProbeObservation{SafeDetail: &detail, Attempt: &domain.ProbeAttemptEvidence{Executed: true, DNS: &domain.ProbeDNSAttempt{Source: "saved", SettingsRevision: 9, Generation: generation, NodeSource: "nameserver", BootstrapSource: "auto", State: "ready"}}}
	obs.SyncEvidenceData()
	for _, secret := range []string{"secret.example", "192.0.2.1", "secret-bytes", "token="} {
		if strings.Contains(obs.EvidenceData, secret) {
			t.Fatal("secret escaped safe boundary")
		}
	}
	var restored domain.ObservationEvidenceData
	if err := json.Unmarshal([]byte(obs.EvidenceData), &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Attempt.DNS.Generation != generation || restored.SafeDetail.DNS.SettingsRevision != 9 {
		t.Fatal("JSON persistence lost DNS provenance")
	}
	malicious := domain.SanitizeSafeDetail(map[string]any{"dns_source": "https://secret.example", "dns_generation": generation, "elapsed_ms": -2, "configured_timeout_ms": 1e100})
	if malicious.DNS != nil || malicious.ElapsedMS != 0 || malicious.ConfiguredTimeoutMS != 0 {
		t.Fatal("unsafe source or numeric range admitted")
	}
	malicious = domain.SanitizeSafeDetail(map[string]any{"dns_source": "saved", "dns_generation": "https://secret.example/?token=secret"})
	if malicious.DNS.Generation != "" {
		t.Fatal("generation allowed arbitrary secret text")
	}
}
func TestDNSInfrastructureFailureIsUnknownButRealTransportFailureRemainsUnhealthy(t *testing.T) {
	now := time.Now().UTC()
	revision := int64(1)
	obs := domain.ProbeObservation{Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictError, ObservedAt: now, ConnectionRevision: &revision, Attempt: &domain.ProbeAttemptEvidence{Executed: false, Category: "environment"}}
	health, _ := domain.EvaluateBaselineHealth(&obs, revision, now, time.Hour)
	if health != domain.BaselineUnknown {
		t.Fatal("unexecuted infrastructure failure poisoned health")
	}
	obs.Attempt.Executed = true
	obs.Attempt.Category = "fail"
	obs.Attempt.Reason = "transport_error"
	health, _ = domain.EvaluateBaselineHealth(&obs, revision, now, time.Hour)
	if health != domain.BaselineUnhealthy {
		t.Fatal("real transport failure erased")
	}
}
