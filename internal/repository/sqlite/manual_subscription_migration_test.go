package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestMigration47ManualSourcePreservesRemoteAndProtectsReplay(t *testing.T) {
	ctx := context.Background()
	cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "manual-migration.db"))
	db, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 46); err != nil {
		t.Fatal(err)
	}
	insertLegacySubscription(t, db, "remote", domain.NowUTC())
	type metadata struct{ name, revision, url, created, updated string }
	readMetadata := func(db *sql.DB) metadata {
		t.Helper()
		var m metadata
		if err := db.QueryRowContext(ctx, `SELECT name,revision,source_url_secret_ref,created_at,updated_at FROM subscriptions WHERE id='remote'`).Scan(&m.name, &m.revision, &m.url, &m.created, &m.updated); err != nil {
			t.Fatal(err)
		}
		return m
	}
	before := readMetadata(db)
	// These are the values actually inserted by the historical fixture, not
	// an imagined revision derived from the subscription's ID.
	if before.name != "remote" || before.revision != "source-r1" || before.url != "secret://synthetic" {
		t.Fatal("legacy fixture metadata differs from its explicit input")
	}
	if err := runner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := db.QueryRowContext(ctx, `SELECT source_kind FROM subscriptions WHERE id='remote'`).Scan(&kind); err != nil || kind != "remote" || readMetadata(db) != before {
		t.Fatalf("migration did not preserve remote metadata: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE subscriptions SET source_kind='manual' WHERE id='remote'`); err == nil {
		t.Fatal("source kind was mutable")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_manual_receipts VALUES('synthetic-key','synthetic-digest','remote',5)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_manual_receipts VALUES('synthetic-key','different-digest','remote',5)`); err == nil {
		t.Fatal("nonunique replay key")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_manual_receipts VALUES('orphan-key','synthetic-digest','absent',5)`); err == nil {
		t.Fatal("receipt without a subscription bypassed its foreign key")
	}
	plan, err := sqlite.InspectSubscriptionCompaction(ctx, db)
	if err != nil || plan.ProtectedDigests["subscription_manual_receipts"] == "" {
		t.Fatalf("replay receipts not protected: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.OpenAndMigrate(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	runner = sqlite.NewMigrationRunner(db, migrations.FS)
	if v, err := runner.LatestVersion(ctx); err != nil || v != 47 || readMetadata(db) != before {
		t.Fatalf("reopen failed to preserve migration/metadata: version=%d err=%v", v, err)
	}
	var digest, subscriptionID string
	var imported int
	if err := db.QueryRowContext(ctx, `SELECT content_digest,subscription_id,imported_count FROM subscription_manual_receipts WHERE request_key_digest='synthetic-key'`).Scan(&digest, &subscriptionID, &imported); err != nil || digest != "synthetic-digest" || subscriptionID != "remote" || imported != 5 {
		t.Fatalf("reopen lost replay receipt: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE subscriptions SET source_kind='manual' WHERE id='remote'`); err == nil {
		t.Fatal("reopen lost source-kind immutability")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM subscriptions WHERE id='remote'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM subscription_manual_receipts`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("delete left replay receipt count=%d err=%v", n, err)
	}
}
