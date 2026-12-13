package sqlite

import (
	"database/sql/driver"
	"encoding/json"

	modernsqlite "modernc.org/sqlite"

	"clash-sub-parser/internal/domain"
)

func init() {
	modernsqlite.MustRegisterDeterministicScalarFunction("csp_risk_score", 1, riskScore)
}

// riskScore decodes only the score contract: unrelated evidence fields must not
// turn a valid score into missing evidence, or malformed text into zero.
func riskScore(_ *modernsqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	raw, ok := args[0].(string)
	if !ok {
		return nil, nil
	}
	var evidence struct {
		Score string `json:"risk_score"`
	}
	if json.Unmarshal([]byte(raw), &evidence) != nil {
		return nil, nil
	}
	score, valid := domain.ParseIPRiskScore(evidence.Score)
	if !valid {
		return nil, nil
	}
	return int64(score), nil
}

// currentRiskObservationsCTE is the shared live-decision qualification boundary.
// Its single argument is the evaluation instant. Rank ALL risk attempts before
// checking success/revision/score: a refusal, failure or type-only result must
// invalidate an older canonical score even when that score's TTL has not elapsed.
// Policy provider selection, TTL and thresholds apply AFTER this boundary.
// Append these CTEs to the caller's WITH; facts loaders run them on their own tx.
const currentRiskObservationsCTE = `decision_clock(as_of) AS (VALUES (?)),
	current_risk_observations AS (
		SELECT o.*
		FROM ip_risk_observations o
		JOIN probe_observations p ON p.id = o.probe_observation_id AND p.node_logical_id = o.node_logical_id
		JOIN nodes decision_node ON decision_node.logical_id = o.node_logical_id
		LEFT JOIN node_connection_heads decision_head ON decision_head.logical_id = decision_node.logical_id
		WHERE p.kind = 'ip_risk'
		  AND p.id = (
			SELECT latest.id FROM probe_observations latest
			WHERE latest.node_logical_id = o.node_logical_id AND latest.kind = 'ip_risk'
			  AND csp_probe_order_time(latest.observed_at) <= csp_probe_order_time((SELECT as_of FROM decision_clock))
			ORDER BY csp_probe_order_time(latest.observed_at) DESC, latest.id DESC LIMIT 1
		  )
		  AND p.verdict = 'available'
		  AND p.connection_revision > 0
		  AND p.connection_revision = COALESCE(decision_head.connection_revision, decision_node.connection_revision)
		  AND julianday(p.observed_at) IS NOT NULL
		  AND csp_probe_order_time(p.observed_at) > '0001-01-01T00:00:00.000000000Z'
		  AND csp_risk_score(p.evidence_data) IS NOT NULL
		  AND o.score BETWEEN 0 AND 100
		  AND julianday(o.observed_at) IS NOT NULL
		  AND csp_probe_order_time(o.observed_at) > '0001-01-01T00:00:00.000000000Z'
		  AND csp_probe_order_time(o.observed_at) <= csp_probe_order_time((SELECT as_of FROM decision_clock))
	)`
