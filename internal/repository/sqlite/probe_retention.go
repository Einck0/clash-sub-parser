package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"
)

// Retention keeps complete executions and their observations for the last N
// terminal runs, plus one authoritative result per node/kind. Reuse the read
// order, including failures and late old connection revisions, not MAX(time).
var retiredProbeObservationIDsSQL = `SELECT po.id FROM probe_observations po
 WHERE NOT EXISTS (SELECT 1 FROM probe_runs r WHERE r.id=po.probe_run_id)
 AND po.id<>(SELECT latest.id FROM probe_observations latest
 WHERE latest.node_logical_id=po.node_logical_id AND latest.kind=po.kind
 ORDER BY ` + probeObservationOrderSQL("latest") + ` LIMIT 1)
 AND (po.kind<>'speed' OR NOT EXISTS (
 SELECT 1 FROM probe_observations saved_speed
 WHERE saved_speed.id=po.id AND ` + usableSpeedSampleSQL("saved_speed") + `
 AND saved_speed.id=(SELECT candidate.id FROM probe_observations candidate
 WHERE candidate.node_logical_id=po.node_logical_id AND ` + usableSpeedSampleSQL("candidate") + `
 ORDER BY ` + probeObservationOrderSQL("candidate") + ` LIMIT 1)))`

func (r *probeRunRepository) pruneHistory(ctx context.Context, keep int, now time.Time) error {
	if err := WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		return pruneProbeHistoryTx(ctx, tx, keep, now)
	}); err != nil {
		return fmt.Errorf("prune probe history: %w", err)
	}
	return nil
}

func pruneProbeHistoryTx(ctx context.Context, tx *sql.Tx, keep int, now time.Time) (err error) {
	defer func() {
		if err != nil {
			// Some periodic progress callers intentionally do not fail the
			// workload on metadata errors; retention failure must stay visible.
			slog.Warn("probe history retention failed", "reason", "storage_unavailable")
		}
	}()
	cutoff := now.Add(-24 * time.Hour).UTC().Format(probeTimeLayout)
	// First acquire the SQLite writer. The small receipt also protects the
	// terminal owner's persistence tail (even for a run admitted >24h ago).
	// Replay still uses the original created_at-based 24h contract.
	if _, err := tx.ExecContext(ctx, `DELETE FROM probe_run_receipts
 WHERE csp_probe_order_time(created_at)<=? AND csp_probe_order_time(updated_at)<=?`, cutoff, cutoff); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO probe_run_receipts
 (id,idempotency_key,actor_scope,config_revision,state,deadline_at,created_at,updated_at,request_fingerprint,failure_reason)
 SELECT id,idempotency_key,actor_scope,config_revision,state,deadline_at,created_at,updated_at,request_fingerprint,failure_reason
 FROM probe_runs WHERE id IN (`+prunableProbeRunIDsSQL+`)
 AND (csp_probe_order_time(created_at)>? OR csp_probe_order_time(updated_at)>?)`, keep, cutoff, cutoff); err != nil {
		return fmt.Errorf("checkpoint probe submission receipts: %w", err)
	}
	if err := checkpointPeriodicActivity(ctx, tx, keep, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM probe_runs WHERE id IN (`+prunableProbeRunIDsSQL+`)`, keep); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM probe_batches
 WHERE state NOT IN ('pending','running') AND id NOT IN (
 SELECT id FROM probe_batches WHERE state NOT IN ('pending','running') ORDER BY created_at DESC,id DESC LIMIT ?
 )`, keep); err != nil {
		return err
	}

	// Delete the obsolete canonical links BEFORE their probe evidence. Otherwise
	// ON DELETE SET NULL invokes the immutable UPDATE guard and aborts pruning.
	// Standalone legacy provider facts have no run identity; retain only their
	// latest per node/provider/schema, not an unlimited second history.
	if err := deleteIPRiskObservationsTx(ctx, tx, `probe_observation_id IN (`+retiredProbeObservationIDsSQL+`)
 OR (probe_observation_id IS NULL AND id NOT IN (
 SELECT id FROM (SELECT id,ROW_NUMBER() OVER (
 PARTITION BY node_logical_id,provider,provider_schema_version
 ORDER BY csp_probe_order_time(observed_at) DESC,id DESC) AS rank
 FROM ip_risk_observations WHERE probe_observation_id IS NULL) WHERE rank=1))`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM probe_observations WHERE id IN (`+retiredProbeObservationIDsSQL+`)`); err != nil {
		return fmt.Errorf("prune probe observations: %w", err)
	}
	return nil
}

// Only maintenance transactions may delete immutable provider facts. DDL and
// deletion roll back together on failure; other writers never see a missing
// guard. The UPDATE guard remains installed throughout, and every retained
// fact and link is unchanged. Callers must return errors and roll back the tx.
func deleteIPRiskObservationsTx(ctx context.Context, tx *sql.Tx, predicate string, args ...any) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ip_risk_observations WHERE `+predicate+`)`, args...).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DROP TRIGGER ip_risk_observations_no_delete`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ip_risk_observations WHERE `+predicate, args...); err != nil {
		return fmt.Errorf("delete retired risk observations: %w", err)
	}
	_, err := tx.ExecContext(ctx, `CREATE TRIGGER ip_risk_observations_no_delete
 BEFORE DELETE ON ip_risk_observations
 BEGIN SELECT RAISE(ABORT, 'ip risk observations are append-only'); END`)
	return err
}
