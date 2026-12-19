package sqlite_test

import (
	"context"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestMigration46PreservesSubscriptionAndProtectsReceiptsInOfflinePlan(t *testing.T) {
	db, _ := setupEmptyTestDB(t)
	ctx := context.Background()
	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 45); err != nil {
		t.Fatal(err)
	}
	insertLegacySubscription(t, db, "source", domain.NowUTC())
	if err := runner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := runner.LatestVersion(ctx); err != nil || v != 47 {
		t.Fatalf("version=%d err=%v", v, err)
	}
	var revision string
	if err := db.QueryRow(`SELECT revision FROM subscriptions WHERE id='source'`).Scan(&revision); err != nil || revision != "source-r1" {
		t.Fatalf("migration changed subscription: %q %v", revision, err)
	}
	// The new table has no fetch/payload FK: trimming those replaceable slots
	// must not erase a promised replay. Offline compaction protects it verbatim.
	if _, err := db.Exec(`INSERT INTO subscription_refresh_receipts VALUES('synthetic','source','admission',?,NULL)`, domain.NowUTC().UnixNano()); err != nil {
		t.Fatal(err)
	}
	plan, err := sqlite.InspectSubscriptionCompaction(ctx, db)
	if err != nil || plan.ProtectedDigests["subscription_refresh_receipts"] == "" || plan.Counts["subscription_refresh_receipts"] != 1 {
		t.Fatalf("offline plan did not protect receipts: plan=%+v err=%v", plan, err)
	}
	if err := runner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM subscriptions WHERE id='source'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM subscription_refresh_receipts`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("upgrade lost cascade contract: count=%d err=%v", n, err)
	}
}
