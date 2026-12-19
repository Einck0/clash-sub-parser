package sqlite_test

import (
	"context"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestMigration47ManualSourcePreservesRemoteAndProtectsReplay(t *testing.T) {
	db, _ := setupEmptyTestDB(t)
	ctx := context.Background()
	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 46); err != nil {
		t.Fatal(err)
	}
	insertLegacySubscription(t, db, "remote", domain.NowUTC())
	if err := runner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var kind, revision, url string
	if err := db.QueryRow(`SELECT source_kind,revision,source_url_secret_ref FROM subscriptions WHERE id='remote'`).Scan(&kind, &revision, &url); err != nil || kind != "remote" || revision != "remote-r1" || url == "" {
		t.Fatalf("migration changed remote metadata err=%v", err)
	}
	if _, err := db.Exec(`UPDATE subscriptions SET source_kind='manual' WHERE id='remote'`); err == nil {
		t.Fatal("source kind was mutable")
	}
	if _, err := db.Exec(`INSERT INTO subscription_manual_receipts VALUES('synthetic-key','synthetic-digest','remote',5)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO subscription_manual_receipts VALUES('synthetic-key','different-digest','remote',5)`); err == nil {
		t.Fatal("nonunique replay key")
	}
	plan, err := sqlite.InspectSubscriptionCompaction(ctx, db)
	if err != nil || plan.ProtectedDigests["subscription_manual_receipts"] == "" {
		t.Fatalf("replay receipts not protected err=%v", err)
	}
	if err := runner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := runner.LatestVersion(ctx); err != nil || v != 47 {
		t.Fatalf("reopen version=%d err=%v", v, err)
	}
	if _, err := db.Exec(`DELETE FROM subscriptions WHERE id='remote'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM subscription_manual_receipts`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("delete left replay receipt count=%d err=%v", n, err)
	}
}
