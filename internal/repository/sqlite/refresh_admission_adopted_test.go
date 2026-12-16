package sqlite

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestAdmissionPreservesOnlyQualifiedAbsentStateAdoption(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mutation     string
		adopted      bool
		inconsistent bool
	}{
		{"matching original", "", true, false},
		{"original revision mismatch", `UPDATE subscription_original_configs SET source_revision='other-revision'`, false, false},
		{"fetch revision mismatch", `UPDATE subscription_fetches SET source_revision='other-revision'`, false, true},
		{"no original not latest success", `DELETE FROM subscription_original_configs`, false, false},
		{"failed fetch is not adopted", `UPDATE subscription_fetches SET outcome='failed'`, false, true},
		{"missing payload", `DELETE FROM subscription_payloads`, false, true},
		{"explicit reset NULL is authoritative", `INSERT INTO subscription_current_state(subscription_id,source_revision,attempt_sequence) VALUES('source','revision',7)`, false, false},
		{"explicit NULL with old source revision", `INSERT INTO subscription_current_state(subscription_id,source_revision,attempt_sequence) VALUES('source','old-revision',7)`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newRefreshReceiptTestDB(t)
			seedReceiptSubscription(t, db, "source")
			ctx := context.Background()
			for _, query := range []string{
				`INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,source_revision,nodes_parsed,nodes_valid) VALUES('adopted-fetch','source','2026-12-01T00:00:00Z','2026-12-01T00:00:01Z','success','revision',1,1)`,
				`INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES('adopted-payload','source','adopted-fetch','synthetic',x'','2026-12-01T00:00:00Z')`,
				`INSERT INTO subscription_original_configs(subscription_id,source_revision,content_digest,body_blob,fetch_id) VALUES('source','revision','synthetic',x'78','adopted-fetch')`,
			} {
				if _, err := db.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			if tc.mutation != "" {
				if _, err := db.Exec(tc.mutation); err != nil {
					t.Fatal(err)
				}
			}
			if tc.inconsistent {
				_, err := BeginSubscriptionAttempt(ctx, db, "source", "revision", domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "corrupt-admission"})
				de, ok := domain.AsDomainError(err)
				if !ok || de.Code != "subscription_snapshot_inconsistent" {
					t.Fatalf("damaged adopted references silently became empty state: %v", err)
				}
				for _, table := range []string{"subscription_current_state", "subscription_refresh_receipts"} {
					var count int
					if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
						t.Fatalf("damaged admission mutated %s: %d %v", table, count, err)
					}
				}
				return
			}
			check := func(stage string, wantState bool) {
				t.Helper()
				var n int
				if err := db.QueryRow(`SELECT count(*) FROM (` + adoptedSnapshotsSubquery + `) WHERE subscription_id='source'`).Scan(&n); err != nil || (n == 1) != tc.adopted {
					t.Fatalf("%s: adopted=%d want=%t err=%v", stage, n, tc.adopted, err)
				}
				if !wantState {
					return
				}
				var payload, fetchID sql.NullString
				if err := db.QueryRow(`SELECT applied_payload_id,applied_fetch_id FROM subscription_current_state WHERE subscription_id='source'`).Scan(&payload, &fetchID); err != nil {
					t.Fatal(err)
				}
				if tc.adopted {
					if payload.String != "adopted-payload" || fetchID.String != "adopted-fetch" {
						t.Fatalf("%s: qualified pointers lost: payload=%+v fetch=%+v", stage, payload, fetchID)
					}
				} else if payload.Valid || fetchID.Valid {
					t.Fatalf("%s: unqualified/reset generation revived: payload=%+v fetch=%+v", stage, payload, fetchID)
				}
			}
			check("before admission", false)
			req := domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "admission-key", RequestID: "admission-test"}
			if tc.mutation == "" {
				// Admission must atomically persist both preservation and the
				// reservation. A failed state write cannot consume the key or
				// suppress the still-valid absent-state recovery.
				if _, err := db.Exec(`CREATE TRIGGER fail_admission_state BEFORE INSERT ON subscription_current_state BEGIN SELECT RAISE(ABORT,'synthetic admission failure'); END`); err != nil {
					t.Fatal(err)
				}
				if _, err := BeginSubscriptionAttempt(ctx, db, "source", "revision", req); err == nil {
					t.Fatal("injected state failure succeeded")
				}
				var reservations int
				if err := db.QueryRow(`SELECT count(*) FROM subscription_refresh_receipts`).Scan(&reservations); err != nil || reservations != 0 {
					t.Fatalf("failed admission leaked reservation: %d %v", reservations, err)
				}
				check("failed admission rollback", false)
				if _, err := db.Exec(`DROP TRIGGER fail_admission_state`); err != nil {
					t.Fatal(err)
				}
			}
			admission, err := BeginSubscriptionAttempt(ctx, db, "source", "revision", req)
			if err != nil {
				t.Fatal(err)
			}
			check("in flight", true)
			// Replaying an in-flight admission must not modify pointers or fence.
			_, err = BeginSubscriptionAttempt(ctx, db, "source", "revision", req)
			requireReceiptConflict(t, err, "refresh_outcome_unconfirmed")
			check("in-flight replay", true)
			now := domain.NowUTC()
			failure := &domain.SubscriptionFailure{Cause: domain.NewInternalError("fetch_failed", "Subscription refresh failed"), ReasonCode: "network_error"}
			record := &domain.SubscriptionFetch{ID: "new-failure", SubscriptionID: "source", StartedAt: now.Add(-time.Second), FinishedAt: &now, Outcome: domain.FetchOutcomeFailed, ReasonCode: failure.ReasonCode}
			receipt := domain.RefreshReceipt{Attempt: domain.SubscriptionFetchSummary{FetchID: record.ID, Outcome: record.Outcome, FinishedAt: &now}, Failure: failure}
			if err := RecordFailedSubscriptionAttempt(ctx, db, record, "revision", admission, receipt); err != nil {
				t.Fatal(err)
			}
			check("failed completion", true)
			replay, err := BeginSubscriptionAttempt(ctx, db, "source", "revision", req)
			if err != nil || replay.Replay == nil || replay.Replay.Attempt.FetchID != "new-failure" {
				t.Fatalf("failure receipt lost: %+v %v", replay, err)
			}
			check("failed replay", true)
			var sequence int64
			if err := db.QueryRow(`SELECT attempt_sequence FROM subscription_current_state WHERE subscription_id='source'`).Scan(&sequence); err != nil || sequence != admission.Sequence {
				t.Fatalf("replay advanced fence: %d %v", sequence, err)
			}
		})
	}
}
