package sqlite_test

import (
	"clash-sub-parser/internal/domain"
	"context"
	"testing"
	"time"
)

func TestSubscriptionAttemptAndAppliedSnapshotRemainDistinct(t *testing.T) {
	ctx := context.Background()
	db, repo := newSubscriptionsTestDB(t)
	now := domain.NowUTC().Truncate(time.Second)
	sub := &domain.Subscription{ID: "refresh-facts", Name: "Facts", SourceURLSecretRef: "https://synthetic.invalid", Enabled: true, Revision: "source-v1", CreatedAt: now, UpdatedAt: now}
	if err := repo.Create(ctx, sub); err != nil {
		t.Fatal(err)
	}
	insertTestFetch(t, db, "applied", sub.ID, now.Add(-time.Hour).Format(time.RFC3339), now.Add(-time.Hour).Format(time.RFC3339), "partial")
	insertTestFetch(t, db, "failed", sub.ID, now.Format(time.RFC3339), now.Format(time.RFC3339), "failed")
	if _, err := db.ExecContext(ctx, `UPDATE subscription_fetches SET nodes_parsed=5,nodes_valid=3,nodes_rejected=1 WHERE id='applied'; UPDATE subscription_fetches SET nodes_parsed=4,nodes_valid=0,nodes_rejected=4 WHERE id='failed'; INSERT INTO subscription_current_state(subscription_id,source_revision,applied_fetch_id,last_attempt_fetch_id,last_attempt_status) VALUES('refresh-facts','source-v1','applied','failed','failed')`); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByID(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastAttempt == nil || got.LastAttempt.FetchID != "failed" || got.LastAttempt.ErrorCount == nil || *got.LastAttempt.ErrorCount != 4 || got.LastAttempt.SourceRevision != nil {
		t.Fatalf("attempt falsely reported adoption/revision %+v", got.LastAttempt)
	}
	if got.AppliedSnapshot == nil || got.AppliedSnapshot.FetchID != "applied" || got.AppliedSnapshot.ValidCount != 3 || got.AppliedSnapshot.ErrorCount == nil || *got.AppliedSnapshot.ErrorCount != 1 || got.AppliedSnapshot.FilteredCount == nil || *got.AppliedSnapshot.FilteredCount != 1 || got.AppliedSnapshot.SourceRevision == nil || *got.AppliedSnapshot.SourceRevision != "source-v1" {
		t.Fatalf("adoption lost after failure %+v", got.AppliedSnapshot)
	}
	insertTestFetch(t, db, "unfinished", sub.ID, now.Add(time.Minute).Format(time.RFC3339), "", "failed")
	got, err = repo.GetByID(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastAttempt.FetchID != "unfinished" || got.LastAttempt.FinishedAt != nil || got.AppliedSnapshot.FetchID != "applied" {
		t.Fatalf("incomplete attempt conflated: %+v", got)
	}
	// Pointer is authoritative: resetting the source cannot resurrect old successful history.
	if _, err := db.ExecContext(ctx, `UPDATE subscription_current_state SET source_revision='source-v2',applied_fetch_id=NULL,applied_payload_id=NULL WHERE subscription_id=?`, sub.ID); err != nil {
		t.Fatal(err)
	}
	got, err = repo.GetByID(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AppliedSnapshot != nil {
		t.Fatalf("resurrected invalidated snapshot %+v", got.AppliedSnapshot)
	}
}
