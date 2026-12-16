package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"clash-sub-parser/internal/domain"
)

// Reservations survive a lost HTTP response and a restart. Never reclaim an
// unconfirmed attempt for a retry within the same replay window.
const replayWindow = 24 * time.Hour
const receiptLimit = 10000

type RefreshAdmission struct {
	Request  domain.RefreshRequest
	ID       string
	Sequence int64
	Replay   *domain.RefreshReceipt
}

func (a *RefreshAdmission) reserve(ctx context.Context, tx *sql.Tx, subID string) error {
	return a.reserveAt(ctx, tx, subID, domain.NowUTC())
}

func (a *RefreshAdmission) reserveAt(ctx context.Context, tx *sql.Tx, subID string, now time.Time) error {
	if a.Request.KeyDigest == "" {
		return nil
	}
	// Persist and compare the same nanosecond precision. Truncating admission
	// time to seconds can evict a promise before its full replay window ends.
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_refresh_receipts WHERE created_at <= ?`, now.Add(-replayWindow).UnixNano()); err != nil {
		return err
	}
	var target string
	var raw sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT subscription_id,result_json FROM subscription_refresh_receipts WHERE request_key=?`, a.Request.KeyDigest).Scan(&target, &raw)
	if err == nil {
		if target != subID {
			return domain.NewConflictError("refresh_key_conflict", "refresh key already used for another subscription")
		}
		if !raw.Valid {
			return domain.NewConflictError("refresh_outcome_unconfirmed", "refresh still running or outcome unconfirmed")
		}
		var receipt domain.RefreshReceipt
		if err := json.Unmarshal([]byte(raw.String), &receipt); err != nil || !validRefreshReceipt(receipt) {
			return domain.NewInternalError("invalid_refresh_receipt", "stored refresh receipt invalid")
		}
		a.Replay = &receipt
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// Reject new work at capacity rather than dropping a promised receipt.
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM subscription_refresh_receipts`).Scan(&count); err != nil {
		return err
	}
	if count >= receiptLimit {
		return domain.NewConflictError("refresh_receipt_capacity", "refresh receipt capacity reached")
	}
	a.ID = domain.MustNewUUIDv7()
	_, err = tx.ExecContext(ctx, `INSERT INTO subscription_refresh_receipts(request_key,subscription_id,admission_id,created_at) VALUES (?,?,?,?)`, a.Request.KeyDigest, subID, a.ID, now.UnixNano())
	return err
}

func validRefreshReceipt(receipt domain.RefreshReceipt) bool {
	a := receipt.Attempt
	if a.FetchID == "" || a.FinishedAt == nil || a.FinishedAt.IsZero() {
		return false
	}
	switch a.Outcome {
	case domain.FetchOutcomeSuccess, domain.FetchOutcomePartial:
		return receipt.Failure == nil
	case domain.FetchOutcomeFailed:
		return receipt.Failure != nil && receipt.Failure.Cause != nil
	default:
		return false
	}
}

// FinishTx joins the management audit and terminal result to the same commit
// as the adopted generation or failed-attempt slot. Replay never calls it.
func (a RefreshAdmission) FinishTx(ctx context.Context, tx *sql.Tx, receipt domain.RefreshReceipt) error {
	// Direct inventory maintenance has no management audit or replay contract.
	if a.Request.Actor == "" && a.Request.KeyDigest == "" {
		return nil
	}
	if a.Request.Actor == "" || !validRefreshReceipt(receipt) {
		return domain.NewInternalError("invalid_refresh_receipt", "refresh receipt is not terminal")
	}
	result := domain.AuditResultSuccess
	if receipt.Failure != nil {
		result = domain.AuditResultFailure
	}
	if err := recordAudit(ctx, tx, &domain.AuditEvent{ID: domain.MustNewUUIDv7(), ActorKind: a.Request.Actor, RequestID: a.Request.RequestID, Action: "subscription.refresh", Result: result, CreatedAt: *receipt.Attempt.FinishedAt}); err != nil {
		return err
	}
	if a.Request.KeyDigest == "" {
		return nil
	}
	b, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	r, err := tx.ExecContext(ctx, `UPDATE subscription_refresh_receipts SET result_json=? WHERE request_key=? AND admission_id=? AND result_json IS NULL`, string(b), a.Request.KeyDigest, a.ID)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("refresh reservation lost")
	}
	return nil
}
