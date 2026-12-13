// Package sqlitetest supplies explicit, related SQLite fixtures for repository consumers.
package sqlitetest

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

// SaveRiskObservation persists an explicitly linked fixture through the real
// canonical repository, rather than making live reads accept unlinked history.
func SaveRiskObservation(t testing.TB, db riskFixtureDB, repo domain.IPRiskObservationRepository, obs *domain.IPRiskObservation) error {
	t.Helper()
	LinkRiskObservation(t, db, obs)
	return repo.Create(context.Background(), obs)
}

type riskFixtureDB interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// LinkRiskObservation seeds a real risk probe for a canonical test observation.
// This is fixture construction, never a production backfill. The caller remains
// responsible for persisting the canonical row and for creating newer failures.
func LinkRiskObservation(t testing.TB, db riskFixtureDB, obs *domain.IPRiskObservation) {
	t.Helper()
	ctx := context.Background()
	stamp := obs.ObservedAt.UTC().Format(time.RFC3339Nano)
	const runID = "canonical-risk-fixture"
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO probe_runs
		(id,idempotency_key,state,deadline_at,created_at,updated_at)
		VALUES (?,?,'succeeded',?,?,?)`, runID, runID, stamp, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	var revision int64
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(h.connection_revision,n.connection_revision)
		FROM nodes n LEFT JOIN node_connection_heads h ON h.logical_id=n.logical_id
		WHERE n.logical_id=?`, obs.NodeLogicalID).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	evidence := map[string]string{}
	if obs.Score != nil {
		evidence["risk_score"] = strconv.Itoa(*obs.Score)
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	id := obs.ID + "-probe"
	if _, err := db.ExecContext(ctx, `INSERT INTO probe_observations
		(id,probe_run_id,node_logical_id,kind,verdict,connection_revision,observed_at,evidence_data)
		VALUES (?,?,?,'ip_risk','available',?,?,?)`, id, runID, obs.NodeLogicalID, revision, stamp, string(raw)); err != nil {
		t.Fatal(err)
	}
	obs.ProbeObservationID = &id
}
