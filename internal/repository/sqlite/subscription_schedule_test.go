package sqlite_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestRefreshScheduleProjectionPaginatesWithoutInventory(t *testing.T) {
	ctx := context.Background()
	db, _ := newSubscriptionsTestDB(t)
	repo := sqlite.NewSubscriptionRepository(db)
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 102; i++ {
		id := fmt.Sprintf("schedule-%03d", i)
		if err := repo.Create(ctx, &domain.Subscription{ID: id, Name: id, SourceURLSecretRef: "https://schedule.invalid", Enabled: i != 1, Revision: id, CreatedAt: now, UpdatedAt: now,
			RefreshPolicy: domain.RefreshPolicy{IntervalSeconds: 90}, Config: domain.SubscriptionConfig{CronSchedule: "*/5 * * * *"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	stamp := now.Format(time.RFC3339)
	completed := now.Add(time.Minute)
	insertTestFetch(t, db, "first", "schedule-101", stamp, stamp, "success")
	insertTestFetch(t, db, "retry", "schedule-101", stamp, completed.Format(time.RFC3339), "failed")
	insertTestFetch(t, db, "incomplete", "schedule-101", now.Add(time.Hour).Format(time.RFC3339), "", "failed")
	// Make presentation reads unusable. Scheduling must not query the notice
	// projection or attach any other management metadata.
	if _, err := db.Exec(`ALTER TABLE subscription_entry_overrides RENAME TO unavailable_ledger`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByID(ctx, "schedule-101"); err == nil {
		t.Fatal("control: missing notice ledger did not fail management query")
	}
	first, err := repo.ListRefreshSchedules(ctx, 100, 0)
	if err != nil || len(first) != 100 || first[0].ID != "schedule-000" || first[1].ID != "schedule-002" || first[99].ID != "schedule-100" {
		t.Fatalf("first page rows=%d err=%v", len(first), err)
	}
	last, err := repo.ListRefreshSchedules(ctx, 100, 100)
	if err != nil || len(last) != 1 {
		t.Fatalf("tail rows=%d err=%v", len(last), err)
	}
	s := last[0]
	if s.ID != "schedule-101" || !s.Enabled || s.Config.CronSchedule != "*/5 * * * *" || s.RefreshPolicy.IntervalSeconds != 90 || !s.CreatedAt.Equal(now) || s.LastRefreshedAt == nil || !s.LastRefreshedAt.Equal(completed) || s.SourceURLSecretRef != "" || s.LastAttempt != nil {
		t.Fatalf("unexpected schedule id=%s completed=%v", s.ID, s.LastRefreshedAt)
	}
}
