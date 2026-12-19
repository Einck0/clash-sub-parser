package sqlite_test

import (
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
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
	sqlitetest.AdoptSourceFixture(t, db, sub.ID, "applied")
	insertTestFetch(t, db, "failed", sub.ID, now.Format(time.RFC3339), now.Format(time.RFC3339), "failed")
	if _, err := db.ExecContext(ctx, `UPDATE subscription_fetches SET source_revision='source-v1',nodes_parsed=5,nodes_valid=3,nodes_rejected=1,nodes_filtered=1,nodes_notices=0,nodes_conflicts=0 WHERE id='applied'; UPDATE subscription_fetches SET nodes_parsed=4,nodes_valid=0,nodes_rejected=4,nodes_filtered=0,nodes_notices=0,nodes_conflicts=0 WHERE id='failed'; UPDATE subscription_current_state SET last_attempt_fetch_id='failed',last_attempt_status='failed' WHERE subscription_id='refresh-facts'`); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByID(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastAttempt == nil || got.LastAttempt.FetchID != "failed" || got.LastAttempt.ErrorCount == nil || *got.LastAttempt.ErrorCount != 4 || got.LastAttempt.SourceRevision != nil {
		t.Fatalf("attempt falsely reported adoption/revision %+v", got.LastAttempt)
	}
	if got.AppliedSnapshot == nil || got.AppliedSnapshot.FetchID != "applied" || got.AppliedSnapshot.ValidCount != 3 || got.AppliedSnapshot.ErrorCount == nil || *got.AppliedSnapshot.ErrorCount != 1 || got.AppliedSnapshot.FilteredCount == nil || *got.AppliedSnapshot.FilteredCount != 1 || got.AppliedSnapshot.NoticesCount == nil || *got.AppliedSnapshot.NoticesCount != 0 || got.AppliedSnapshot.ConflictsCount == nil || *got.AppliedSnapshot.ConflictsCount != 0 || got.AppliedSnapshot.SourceRevision == nil || *got.AppliedSnapshot.SourceRevision != "source-v1" {
		t.Fatalf("adoption lost after failure %+v", got.AppliedSnapshot)
	}
	insertTestFetch(t, db, "unfinished", sub.ID, now.Add(time.Minute).Format(time.RFC3339), "", "failed")
	got, err = repo.GetByID(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastAttempt == nil || got.LastAttempt.FetchID != "failed" || got.LastAttempt.FinishedAt == nil || got.AppliedSnapshot == nil || got.AppliedSnapshot.FetchID != "applied" {
		t.Fatalf("incomplete attempt replaced the authoritative completed attempt: %+v", got)
	}
	if got.LastAttempt.ErrorCount == nil || *got.LastAttempt.ErrorCount != 4 || got.LastAttempt.FilteredCount == nil || *got.LastAttempt.FilteredCount != 0 || got.LastAttempt.NoticesCount == nil || *got.LastAttempt.NoticesCount != 0 || got.LastAttempt.ConflictsCount == nil || *got.LastAttempt.ConflictsCount != 0 {
		t.Fatalf("incomplete attempt lost the recorded completed counts: %+v", got.LastAttempt)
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

func TestSubscriptionRefreshFactsUseCurrentStatePointerOverOriginalFallback(t *testing.T) {
	ctx := context.Background()
	db, repo := newSubscriptionsTestDB(t)
	now := domain.NowUTC().Truncate(time.Second)
	sub := &domain.Subscription{ID: "refresh-fallback", Name: "Fallback", SourceURLSecretRef: "https://synthetic.invalid", Enabled: true, Revision: "source-v1", CreatedAt: now, UpdatedAt: now}
	if err := repo.Create(ctx, sub); err != nil {
		t.Fatal(err)
	}
	insertTestFetch(t, db, "original-fetch", sub.ID, now.Add(-2*time.Hour).Format(time.RFC3339), now.Add(-2*time.Hour).Format(time.RFC3339), "success")
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_original_configs (subscription_id,source_revision,content_digest,body_blob,fetch_id) VALUES (?, ?, 'digest', X'01', 'original-fetch')`, sub.ID, sub.Revision); err != nil {
		t.Fatal(err)
	}
	sqlitetest.AdoptSourceFixture(t, db, sub.ID, "original-fetch")
	// Missing state may recover only this sealed original generation.
	if _, err := db.ExecContext(ctx, `DELETE FROM subscription_current_state WHERE subscription_id=?`, sub.ID); err != nil {
		t.Fatal(err)
	}
	insertTestFetch(t, db, "same-revision-retry", sub.ID, now.Add(-time.Hour).Format(time.RFC3339), now.Add(-time.Hour).Format(time.RFC3339), "failed")

	got, err := repo.GetByID(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastAttempt == nil || got.LastAttempt.FetchID != "same-revision-retry" || got.AppliedSnapshot == nil || got.AppliedSnapshot.FetchID != "original-fetch" {
		t.Fatalf("same-revision retry replaced the adopted snapshot: attempt=%+v applied=%+v", got.LastAttempt, got.AppliedSnapshot)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_current_state (subscription_id,source_revision,applied_fetch_id,last_attempt_fetch_id,last_attempt_status) VALUES (?, ?, NULL, 'same-revision-retry', 'failed')`, sub.ID, sub.Revision); err != nil {
		t.Fatal(err)
	}
	got, err = repo.GetByID(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastAttempt == nil || got.LastAttempt.FetchID != "same-revision-retry" || got.AppliedSnapshot != nil {
		t.Fatalf("explicit NULL state pointer fell back to the original snapshot: attempt=%+v applied=%+v", got.LastAttempt, got.AppliedSnapshot)
	}
}
