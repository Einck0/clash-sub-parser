package sqlite

import (
	"database/sql"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestSQLBaselineHealthConsumesAttemptExecutionEvidence(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	rev := int64(1)
	for _, executed := range []bool{false, true} {
		obs := domain.ProbeObservation{Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictError, ConnectionRevision: &rev, ObservedAt: now, Attempt: &domain.ProbeAttemptEvidence{Executed: executed, Category: "fail", Reason: "transport_error"}}
		obs.SyncEvidenceData()
		want, _ := domain.EvaluateBaselineHealth(&obs, rev, now, 0)
		var got string
		err := db.QueryRow("SELECT csp_baseline_health(?, ?, ?, ?, ?, ?)", obs.Verdict, rev, rev, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), obs.EvidenceData).Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Fatalf("SQL/domain health divergence executed=%v: %s != %s", executed, got, want)
		}
	}
}
