package domain_test

import (
	"encoding/json"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestProbeAttemptRecordsOneExecutionSemanticsIdentifier(t *testing.T) {
	attempt := domain.ProbeAttemptEvidence{
		Executed: true, Profile: "baseline-v2-any2xx", ContractSource: "upstream-rule-source",
		Source: "csp-runner", Engine: "actual-core", Status: 204,
	}
	raw, err := json.Marshal(attempt)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["profile"] != attempt.Profile || fields["contract_source"] != attempt.ContractSource || fields["source"] != attempt.Source || fields["engine"] != attempt.Engine {
		t.Fatalf("lost actual execution attribution: %s", raw)
	}
	for _, removed := range []string{"contract", "legacy_contract"} {
		if _, exists := fields[removed]; exists {
			t.Fatalf("new attempt claims redundant or unexecuted semantics %s: %s", removed, raw)
		}
	}
}

func TestReadingHistoricalAttemptPreservesOriginalEvidenceJSON(t *testing.T) {
	const raw = `{"attempt":{"executed":true,"profile":"baseline-v2-any2xx","contract":"baseline-v2-any2xx","legacy_contract":"csp-baseline-v1:204+empty","contract_source":"historical-source","source":"csp-runner"}}`
	observation := domain.ProbeObservation{EvidenceData: raw}
	observation.SyncEvidenceData()
	if observation.Attempt == nil || observation.Attempt.Profile != "baseline-v2-any2xx" || observation.Attempt.ContractSource != "historical-source" || !observation.Attempt.Executed {
		t.Fatalf("historical execution attribution was lost: %+v", observation.Attempt)
	}
	observation.SyncEvidenceData()
	if observation.EvidenceData != raw {
		t.Fatalf("reading rewrote immutable historical evidence: %s", observation.EvidenceData)
	}
}
