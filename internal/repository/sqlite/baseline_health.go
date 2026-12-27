package sqlite

import (
	"database/sql/driver"
	"time"

	modernsqlite "modernc.org/sqlite"

	"clash-sub-parser/internal/domain"
)

func init() {
	// Use the same driver registration mechanism as csp_speed_kib_s. All time
	// inputs are explicit, so classification is deterministic for each row.
	modernsqlite.MustRegisterDeterministicScalarFunction("csp_baseline_health", 6, baselineHealth)
	modernsqlite.MustRegisterDeterministicScalarFunction("csp_probe_order_time", 1, probeOrderTime)
	modernsqlite.MustRegisterDeterministicScalarFunction("csp_probe_attribute", 7, probeAttribute)
}

// Interpret only the ranked row. The domain evaluator, rather than SQLite's
// lossy date functions or JSON coercions, decides whether it is current.
func probeAttribute(_ *modernsqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	kind, _ := args[0].(string)
	verdict, _ := args[1].(string)
	revision, _ := args[3].(int64)
	stamp, _ := args[4].(string)
	bound, _ := args[5].(string)
	evidence, _ := args[6].(string)
	observed, _ := time.Parse(time.RFC3339Nano, stamp)
	asOf, _ := time.Parse(time.RFC3339Nano, bound)
	obs := domain.ProbeObservation{Kind: domain.ProbeKind(kind), Verdict: domain.ProbeVerdict(verdict), ObservedAt: observed, EvidenceData: evidence}
	if observedRevision, ok := args[2].(int64); ok {
		obs.ConnectionRevision = &observedRevision
	}
	if obs.Kind == domain.ProbeKindIPRisk {
		class, _ := domain.CurrentNetworkClass(&obs, revision, asOf)
		return string(class), nil
	}
	obs.SyncEvidenceData()
	return domain.CurrentExitRegion(obs, revision, asOf), nil
}

// Preserve nanoseconds and offsets in raw/legacy rows whose attempted_at is
// empty. Invalid timestamps remain raw for selection and unknown for health;
// normal repository writes already store a padded authoritative attempt time.
func probeOrderTime(_ *modernsqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	raw, _ := args[0].(string)
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return raw, nil
	}
	return at.UTC().Format("2006-01-02T15:04:05.000000000Z"), nil
}

func baselineHealth(_ *modernsqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	verdict, _ := args[0].(string)
	observedRevision, hasObservedRevision := args[1].(int64)
	currentRevision, _ := args[2].(int64)
	stamp, _ := args[3].(string)
	bound, _ := args[4].(string)
	// Match probe observation hydration, including RFC3339 fractional seconds
	// and invalid timestamps becoming zero time. SQLite datetime/julianday
	// cannot preserve the evaluator's nanosecond future-time boundary.
	observedAt, _ := time.Parse(time.RFC3339, stamp)
	asOf, err := time.Parse(time.RFC3339, bound)
	if err != nil {
		return string(domain.BaselineUnknown), nil
	}
	obs := domain.ProbeObservation{
		Kind:       domain.ProbeKindBaseline,
		Verdict:    domain.ProbeVerdict(verdict),
		ObservedAt: observedAt,
	}
	if raw, ok := args[5].(string); ok {
		if evidence, valid := domain.DecodeObservationEvidence([]byte(raw)); valid {
			obs.Attempt = evidence.Attempt
		}
	}
	if hasObservedRevision {
		obs.ConnectionRevision = &observedRevision
	}
	health, _ := domain.EvaluateBaselineHealth(&obs, currentRevision, asOf, 0)
	return string(health), nil
}
