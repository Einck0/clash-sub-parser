package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"clash-sub-parser/internal/domain"
)

type ipRiskRequestBudget struct{ db *sql.DB }

func NewIPRiskRequestBudget(db *sql.DB) domain.IPRiskRequestBudget {
	return &ipRiskRequestBudget{db: db}
}

func (b *ipRiskRequestBudget) Reserve(ctx context.Context, settings domain.IPRiskProviderSettings, now time.Time) (string, error) {
	if err := settings.Validate(); err != nil {
		return "", err
	}
	if !settings.Enabled {
		return "", errors.New("risk_provider_disabled")
	}
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return "", errors.New("risk_budget_storage_failed")
	}
	defer tx.Rollback()
	// Write first: concurrent instances must not both read the same free slot.
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO ip_risk_request_counters
		(provider, schema_version, minute_window, minute_used, day_window, day_used)
		VALUES (?, ?, ?, 0, ?, 0)`, settings.Provider, settings.SchemaVersion, now.Unix()/60, now.Unix()/86400); err != nil {
		return "", errors.New("risk_budget_storage_failed")
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM ip_risk_request_leases WHERE provider=? AND schema_version=? AND expires_at_ms<=?`, settings.Provider, settings.SchemaVersion, now.UnixMilli()); err != nil {
		return "", errors.New("risk_budget_storage_failed")
	}
	minute, day := now.Unix()/60, now.Unix()/86400
	result, err := tx.ExecContext(ctx, `UPDATE ip_risk_request_counters SET
		minute_used=CASE WHEN minute_window=? THEN minute_used+1 ELSE 1 END,
		minute_window=?, day_used=CASE WHEN day_window=? THEN day_used+1 ELSE 1 END, day_window=?
		WHERE provider=? AND schema_version=? AND minute_window<=? AND day_window<=?
		AND (minute_window<? OR minute_used<?) AND (day_window<? OR day_used<?)
		AND (SELECT COUNT(*) FROM ip_risk_request_leases WHERE provider=? AND schema_version=?)<?`,
		minute, minute, day, day, settings.Provider, settings.SchemaVersion, minute, day,
		minute, settings.RequestsPerMinute, day, settings.DailyRequestBudget,
		settings.Provider, settings.SchemaVersion, settings.MaxConcurrency)
	if err != nil {
		return "", errors.New("risk_budget_storage_failed")
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return "", errors.New("risk_budget_storage_failed")
	}
	if changed == 0 {
		return "", domain.NewConflictError("risk_request_budget_exhausted", "risk request budget exhausted")
	}
	id := domain.MustNewUUIDv7()
	if _, err = tx.ExecContext(ctx, `INSERT INTO ip_risk_request_leases(id,provider,schema_version,expires_at_ms) VALUES(?,?,?,?)`,
		id, settings.Provider, settings.SchemaVersion, now.Add(settings.PerRequestTimeout).UnixMilli()); err != nil {
		return "", errors.New("risk_budget_storage_failed")
	}
	if err := tx.Commit(); err != nil {
		return "", errors.New("risk_budget_storage_failed")
	}
	return id, nil
}

func (b *ipRiskRequestBudget) Release(ctx context.Context, id string) error {
	if _, err := b.db.ExecContext(ctx, `DELETE FROM ip_risk_request_leases WHERE id=?`, id); err != nil {
		return errors.New("risk_budget_storage_failed")
	}
	return nil
}
