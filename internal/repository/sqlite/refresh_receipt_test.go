package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func newRefreshReceiptTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db := setupTestDB(t)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		t.Fatal(err)
	}
	return db
}

func seedReceiptSubscription(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO subscriptions(id,name,source_url_secret_ref,revision,created_at,updated_at) VALUES(?,?,'https://fixture.invalid/feed','revision','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z')`, id, id)
	if err != nil {
		t.Fatal(err)
	}
}

func requireReceiptConflict(t *testing.T, err error, code string) {
	t.Helper()
	de, ok := domain.AsDomainError(err)
	if !ok || de.Category != domain.CategoryConflict || de.Code != code {
		t.Fatalf("got %v, want conflict %s", err, code)
	}
}

func TestRefreshAdmissionReplayDoesNotAdvanceFence(t *testing.T) {
	db := newRefreshReceiptTestDB(t)
	ctx := context.Background()
	seedReceiptSubscription(t, db, "source")
	seedReceiptSubscription(t, db, "other")
	req := domain.RefreshRequest{Actor: domain.ActorKindAdmin, RequestID: "original-request", KeyDigest: "scoped-key"}
	admission, err := BeginSubscriptionAttempt(ctx, db, "source", "revision", req)
	if err != nil || admission.ID == "" || admission.Sequence != 1 {
		t.Fatalf("admission=%+v err=%v", admission, err)
	}
	_, err = BeginSubscriptionAttempt(ctx, db, "source", "revision", req)
	requireReceiptConflict(t, err, "refresh_outcome_unconfirmed")
	_, err = BeginSubscriptionAttempt(ctx, db, "other", "revision", req)
	requireReceiptConflict(t, err, "refresh_key_conflict")
	now := domain.NowUTC()
	receipt := domain.RefreshReceipt{ContentDigest: "synthetic-digest", Attempt: domain.SubscriptionFetchSummary{FetchID: "synthetic-attempt", Outcome: domain.FetchOutcomePartial, FinishedAt: &now, ParsedCount: 2, ValidCount: 1}}
	if err := WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		return admission.FinishTx(ctx, tx, receipt)
	}); err != nil {
		t.Fatal(err)
	}
	// Replay is independent of a later source edit and does not admit an attempt.
	if _, err := db.Exec(`UPDATE subscriptions SET revision='edited' WHERE id='source'`); err != nil {
		t.Fatal(err)
	}
	replay, err := BeginSubscriptionAttempt(ctx, db, "source", "edited", req)
	if err != nil || replay.Replay == nil || replay.Replay.ContentDigest != receipt.ContentDigest || replay.Replay.Attempt.FetchID != receipt.Attempt.FetchID {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	var sequence, audits int
	if err := db.QueryRow(`SELECT attempt_sequence FROM subscription_current_state WHERE subscription_id='source'`).Scan(&sequence); err != nil || sequence != 1 {
		t.Fatalf("replay advanced sequence: %d %v", sequence, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='subscription.refresh'`).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("duplicate audit: %d %v", audits, err)
	}
	// A second finish cannot rewrite the promised result or append an audit.
	if err := WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		return admission.FinishTx(ctx, tx, receipt)
	}); err == nil {
		t.Fatal("completed admission accepted a second result")
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='subscription.refresh'`).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("failed duplicate finish leaked audit: %d %v", audits, err)
	}
}

func TestRefreshReceiptCapacityExpiryAndSubscriptionDeletion(t *testing.T) {
	db := newRefreshReceiptTestDB(t)
	ctx := context.Background()
	seedReceiptSubscription(t, db, "source")
	seedReceiptSubscription(t, db, "other")
	now := domain.NowUTC()
	finished := domain.RefreshReceipt{Attempt: domain.SubscriptionFetchSummary{FetchID: "saved-attempt", Outcome: domain.FetchOutcomeSuccess, FinishedAt: &now}}
	raw, err := json.Marshal(finished)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`WITH RECURSIVE nums(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM nums WHERE n < ?)
		INSERT INTO subscription_refresh_receipts(request_key,subscription_id,admission_id,created_at,result_json)
		SELECT 'key-'||n,'source','admission-'||n,?,? FROM nums`, receiptLimit, now.UnixNano(), string(raw)); err != nil {
		t.Fatal(err)
	}
	_, err = BeginSubscriptionAttempt(ctx, db, "source", "revision", domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "new-key"})
	requireReceiptConflict(t, err, "refresh_receipt_capacity")
	replay, err := BeginSubscriptionAttempt(ctx, db, "source", "revision", domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "key-1"})
	if err != nil || replay.Replay == nil {
		t.Fatalf("capacity hid an existing promise: %+v %v", replay, err)
	}
	// Expiration is the advertised limit, including reservations whose outcome
	// remains unknown. Until then no record is evicted just to admit new work.
	if _, err := db.Exec(`UPDATE subscription_refresh_receipts SET created_at=?,result_json=NULL WHERE request_key='key-1'`, now.Add(-replayWindow-time.Minute).UnixNano()); err != nil {
		t.Fatal(err)
	}
	admission, err := BeginSubscriptionAttempt(ctx, db, "other", "revision", domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "key-1"})
	if err != nil || admission.ID == "" || admission.Replay != nil {
		t.Fatalf("expired key was not reusable: %+v %v", admission, err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM subscription_refresh_receipts`).Scan(&n); err != nil || n != receiptLimit {
		t.Fatalf("window capacity: %d %v", n, err)
	}
	if _, err := db.Exec(`DELETE FROM subscriptions WHERE id='source'`); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM subscription_refresh_receipts`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("subscription deletion did not end its promises: %d %v", n, err)
	}
}

func TestRefreshReceiptFullWindowAtNanosecondBoundary(t *testing.T) {
	// The original bug deleted at next-day .000 although admitted at .900.
	created := time.Date(2026, 12, 16, 12, 0, 0, 900000000, time.UTC)
	for _, terminal := range []bool{false, true} {
		for _, offset := range []time.Duration{-900 * time.Millisecond, -time.Nanosecond, 0, time.Nanosecond} {
			t.Run(fmt.Sprintf("terminal=%t/offset=%s", terminal, offset), func(t *testing.T) {
				db := newRefreshReceiptTestDB(t)
				seedReceiptSubscription(t, db, "source")
				ctx := context.Background()
				reserveAt := func(at time.Time) (RefreshAdmission, error) {
					a := RefreshAdmission{Request: domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "boundary-key"}}
					err := WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error { return a.reserveAt(ctx, tx, "source", at) })
					return a, err
				}
				first, err := reserveAt(created)
				if err != nil {
					t.Fatal(err)
				}
				var stored int64
				if err := db.QueryRow(`SELECT created_at FROM subscription_refresh_receipts`).Scan(&stored); err != nil || stored != created.UnixNano() {
					t.Fatalf("admission precision lost: %d %v", stored, err)
				}
				if terminal {
					receipt := domain.RefreshReceipt{Attempt: domain.SubscriptionFetchSummary{FetchID: "saved", Outcome: domain.FetchOutcomeSuccess, FinishedAt: &created}}
					if err := WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error { return first.FinishTx(ctx, tx, receipt) }); err != nil {
						t.Fatal(err)
					}
				}
				next, err := reserveAt(created.Add(replayWindow + offset))
				if offset < 0 {
					if terminal {
						if err != nil || next.Replay == nil || next.Replay.Attempt.FetchID != "saved" {
							t.Fatalf("window promise evicted early: %+v %v", next, err)
						}
					} else {
						requireReceiptConflict(t, err, "refresh_outcome_unconfirmed")
					}
					var admissionID string
					if err := db.QueryRow(`SELECT admission_id FROM subscription_refresh_receipts`).Scan(&admissionID); err != nil || admissionID != first.ID {
						t.Fatalf("window data mutated: id=%q %v", admissionID, err)
					}
				} else if err != nil || next.ID == "" || next.ID == first.ID || next.Replay != nil {
					t.Fatalf("expired key not reusable at exact boundary: %+v %v", next, err)
				}
			})
		}
	}
}

func TestRefreshReceiptCorruptionFailsClosed(t *testing.T) {
	db := newRefreshReceiptTestDB(t)
	ctx := context.Background()
	seedReceiptSubscription(t, db, "source")
	for _, raw := range []string{
		`{`,
		`{"attempt":{"fetch_id":"x","outcome":"success"}}`,
		`{"attempt":{"fetch_id":"x","outcome":"running","finished_at":"2026-12-01T00:00:00Z"}}`,
		`{"attempt":{"fetch_id":"x","outcome":"failed","finished_at":"2026-12-01T00:00:00Z"},"failure":{}}`,
	} {
		if _, err := db.Exec(`INSERT OR REPLACE INTO subscription_refresh_receipts VALUES('key','source','admission',?,?)`, domain.NowUTC().UnixNano(), raw); err != nil {
			t.Fatal(err)
		}
		_, err := BeginSubscriptionAttempt(ctx, db, "source", "revision", domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "key"})
		de, ok := domain.AsDomainError(err)
		if !ok || de.Category != domain.CategoryInternal || de.Code != "invalid_refresh_receipt" {
			t.Fatalf("corrupt receipt became an admission: %v", err)
		}
	}
}
