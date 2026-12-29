package sqlite

import (
	"clash-sub-parser/internal/domain"
	"context"
	"database/sql"
)

// A rulebook scope binds policy, revision and audit operations to one SQLite
// snapshot. The database identity prevents borrowing another store's transaction.
type rulebookTxKey struct{}
type rulebookTx struct {
	db *sql.DB
	tx *sql.Tx
}

func rulebookDB(ctx context.Context, db *sql.DB) queryExecutor {
	if scope, ok := ctx.Value(rulebookTxKey{}).(rulebookTx); ok && scope.db == db {
		return scope.tx
	}
	return db
}
func withRulebookTx(ctx context.Context, db *sql.DB, fn func(context.Context, *sql.Tx) error) error {
	if tx, ok := rulebookDB(ctx, db).(*sql.Tx); ok {
		return fn(ctx, tx)
	}
	return WithTx(ctx, db, fn)
}

// Reserve SQLite's writer before the first read to serialize against legacy
// writes and revision switches without a stale read-to-write upgrade. No rows
// match, so this does not change data or fire row triggers on conflict.
func (r *policyRepository) WithRulebookSnapshot(ctx context.Context, write bool, fn func(context.Context) error) error {
	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		if write {
			if _, err := tx.ExecContext(ctx, `UPDATE configuration_revisions SET state = state WHERE 0`); err != nil {
				return err
			}
		}
		return fn(context.WithValue(ctx, rulebookTxKey{}, rulebookTx{r.db, tx}))
	})
}

var _ domain.RulebookRepository = (*policyRepository)(nil)
