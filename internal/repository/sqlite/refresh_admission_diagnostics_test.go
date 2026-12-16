package sqlite

import (
	"context"
	"database/sql"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestAdmissionPreservesReaderLastAttemptWithoutPromotingPending(t *testing.T) {
	for _, state := range []string{"absent", "explicit-null", "explicit-older-result"} {
		t.Run(state, func(t *testing.T) {
			db := newRefreshReceiptTestDB(t)
			seedReceiptSubscription(t, db, "source")
			for _, query := range []string{
				`INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,nodes_parsed,nodes_valid) VALUES('older','source','2026-12-01T00:00:00Z','2026-12-01T00:10:00Z','success',1,1)`,
				`INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,nodes_parsed,nodes_valid,reason_code,http_status) VALUES('latest-ended','source','2026-12-01T01:00:00.500+01:00','2026-12-01T00:00:01Z','failed',0,0,'http_error',503)`,
				`INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,nodes_parsed,nodes_valid) VALUES('pending-null','source','2026-12-02T00:00:00Z',NULL,'success',0,0)`,
				`INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,nodes_parsed,nodes_valid) VALUES('pending-blank','source','2026-12-03T00:00:00Z',' ','success',0,0)`,
			} {
				if _, err := db.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			want := "latest-ended"
			if state != "absent" {
				var pointer any
				status := ""
				want = ""
				if state == "explicit-older-result" {
					pointer, status, want = "older", "success", "older"
				}
				if _, err := db.Exec(`INSERT INTO subscription_current_state(subscription_id,source_revision,last_attempt_fetch_id,last_attempt_status,attempt_sequence) VALUES('source','prior-revision',?,?,7)`, pointer, status); err != nil {
					t.Fatal(err)
				}
			}
			ctx := context.Background()
			read := func() *domain.Subscription {
				t.Helper()
				sub, err := NewSubscriptionRepository(db).GetByID(ctx, "source")
				if err != nil {
					t.Fatal(err)
				}
				if want == "" {
					if sub.LastAttempt != nil {
						t.Fatalf("explicit NULL diagnostic revived: %+v", sub.LastAttempt)
					}
				} else if sub.LastAttempt == nil || sub.LastAttempt.FetchID != want {
					t.Fatalf("reader diagnostic displaced: got=%+v want=%s", sub.LastAttempt, want)
				}
				return sub
			}
			before := read()
			admission, err := BeginSubscriptionAttempt(ctx, db, "source", "revision", domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "diagnostic-admission"})
			if err != nil {
				t.Fatal(err)
			}
			after := read()
			if before.LastAttempt != nil && (after.LastAttempt.Outcome != before.LastAttempt.Outcome || after.LastAttempt.ReasonCode != before.LastAttempt.ReasonCode || after.LastAttempt.HTTPStatus != before.LastAttempt.HTTPStatus || !after.LastAttempt.StartedAt.Equal(before.LastAttempt.StartedAt)) {
				t.Fatalf("admission changed persisted diagnostics: before=%+v after=%+v", before.LastAttempt, after.LastAttempt)
			}
			var pointer sql.NullString
			var status, sourceRevision string
			if err := db.QueryRow(`SELECT last_attempt_fetch_id,last_attempt_status,source_revision FROM subscription_current_state WHERE subscription_id='source'`).Scan(&pointer, &status, &sourceRevision); err != nil {
				t.Fatal(err)
			}
			if pointer.String != want || (want == "" && status != "") || (want == "latest-ended" && status != "failed") || (state != "absent" && sourceRevision != "prior-revision") {
				t.Fatalf("state diagnostic/source changed: pointer=%+v status=%s revision=%s", pointer, status, sourceRevision)
			}
			if admission.Sequence != 1 && state == "absent" || admission.Sequence != 8 && state != "absent" {
				t.Fatalf("unexpected admission fence: %d", admission.Sequence)
			}
		})
	}
}

func TestAdmissionDoesNotSwallowRefreshReaderFailure(t *testing.T) {
	db := newRefreshReceiptTestDB(t)
	seedReceiptSubscription(t, db, "source")
	// An isolated deliberately damaged schema: the diagnostic read fails even
	// though its empty selection could otherwise be mistaken for no history.
	if _, err := db.Exec(`ALTER TABLE subscription_fetches RENAME COLUMN nodes_notices TO broken_nodes_notices`); err != nil {
		t.Fatal(err)
	}
	_, err := BeginSubscriptionAttempt(context.Background(), db, "source", "revision", domain.RefreshRequest{Actor: domain.ActorKindAdmin, KeyDigest: "reader-failure"})
	if err == nil {
		t.Fatal("diagnostic SQL failure became empty history")
	}
	for _, table := range []string{"subscription_current_state", "subscription_refresh_receipts"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("reader failure leaked admission into %s: %d %v", table, count, err)
		}
	}
}
