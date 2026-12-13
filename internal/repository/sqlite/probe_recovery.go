package sqlite

import (
	"context"
	"database/sql"
	"time"

	"clash-sub-parser/internal/domain"
)

func (r *probeRunRepository) RecoverExpiredBatch(ctx context.Context, id string, now time.Time) (bool, error) {
	claimed := false
	err := WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		stamp := now.UTC().Format(time.RFC3339Nano)
		res, err := tx.ExecContext(ctx, `UPDATE probe_batches SET state='expired',redacted_error='batch lease expired during recovery',updated_at=? WHERE id=? AND state IN ('pending','running') AND (lease_until IS NULL OR julianday(lease_until)<=julianday(?))`, stamp, id, stamp)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		claimed = true
		if _, err := tx.ExecContext(ctx, `UPDATE probe_runs SET state='expired',updated_at=? WHERE id IN (SELECT probe_run_id FROM probe_batch_runs WHERE batch_id=?) AND state IN ('queued','running')`, stamp, id); err != nil {
			return err
		}
		return pruneProbeHistoryTx(ctx, tx, domain.DefaultProbeHistoryLimit, now)
	})
	return claimed && err == nil, err
}

// RecoverExpiredRuns never steals a live batch lease. Runs without leases are
// only expired after their own deadline; unexpired foreign work is left alone.
// The run transition trigger closes every remaining item in the same commit.
func (r *probeRunRepository) RecoverExpiredRuns(ctx context.Context, now time.Time) (int64, error) {
	stamp := now.UTC().Format(time.RFC3339Nano)
	var count int64
	err := WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE probe_runs SET state='expired',updated_at=?
 WHERE state IN ('queued','running') AND julianday(deadline_at)<=julianday(?)
 AND NOT EXISTS (SELECT 1 FROM probe_batch_runs br JOIN probe_batches b ON b.id=br.batch_id
 WHERE br.probe_run_id=probe_runs.id AND b.state IN ('pending','running') AND julianday(b.lease_until)>julianday(?))`, stamp, stamp, stamp)
		if err != nil {
			return err
		}
		count, err = result.RowsAffected()
		if err != nil {
			return err
		}
		return pruneProbeHistoryTx(ctx, tx, domain.DefaultProbeHistoryLimit, now)
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}
