package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

// Historical fixtures must not call a repository that writes the latest schema.
func insertLegacySubscription(t *testing.T, db *sql.DB, id string, now time.Time) {
	t.Helper()
	stamp := now.Format(time.RFC3339)
	_, err := db.Exec(`INSERT INTO subscriptions(id,name,source_url_secret_ref,revision,created_at,updated_at) VALUES (?,?,'secret://synthetic','source-r1',?,?)`, id, id, stamp, stamp)
	if err != nil {
		t.Fatal(err)
	}
}

func TestMigration44SubscriptionRouteUpgradeAndReopen(t *testing.T) {
	ctx := context.Background()
	cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "sealed.db"))
	db, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 43); err != nil {
		t.Fatal(err)
	}
	insertLegacySubscription(t, db, "source", domain.NowUTC())
	insertLegacySubscription(t, db, "custom", domain.NowUTC())
	if _, err := db.Exec(`UPDATE subscriptions SET refresh_user_agent_policy=CASE id WHEN 'source' THEN ' DEFAULT ' ELSE 'Custom/1' END`); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.CheckSubscriptionStorageReady(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []domain.FetchRoute{domain.FetchRouteInherit, domain.FetchRouteProxy} {
		current, err := sqlite.OpenAndMigrate(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer current.Close()
		if v, err := sqlite.NewMigrationRunner(current, migrations.FS).LatestVersion(ctx); err != nil || v != 46 {
			t.Fatalf("version=%d err=%v", v, err)
		}
		if err := sqlite.CheckSubscriptionStorageReady(ctx, current); err != nil {
			t.Fatal(err)
		}
		repo := sqlite.NewSubscriptionRepository(current)
		sub, err := repo.GetByID(ctx, "source")
		if err != nil || sub.RefreshPolicy.FetchRoute != want || sub.Revision != "source-r1" {
			t.Fatalf("want route %s and preserved revision: %v", want, err)
		}
		var inherited, custom string
		if err := current.QueryRow(`SELECT a.refresh_user_agent_policy,b.refresh_user_agent_policy FROM subscriptions a JOIN subscriptions b ON b.id='custom' WHERE a.id='source'`).Scan(&inherited, &custom); err != nil || inherited != "" || custom != "Custom/1" {
			t.Fatalf("UA upgrade/reopen: %v", err)
		}
		settings, err := sqlite.NewSettingsRepository(current).Get(ctx)
		if err != nil || settings.SubscriptionFetchUserAgent != "clash-verge/v2.5.6" {
			t.Fatalf("missing UA default: %v", err)
		}
		var legacy int
		if err := current.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('subscriptions') WHERE name='refresh_fetch_proxy_ref'`).Scan(&legacy); err != nil || legacy != 0 {
			t.Fatal("legacy column not removed")
		}
		if _, err := current.Exec(`UPDATE subscriptions SET refresh_fetch_route='other'`); err == nil {
			t.Fatal("invalid route stored")
		}
		sub.IsPrimary = true
		sub.RefreshPolicy.FetchRoute = domain.FetchRouteProxy
		if err := repo.Update(ctx, sub); err != nil {
			t.Fatal(err)
		}
		primary, err := repo.GetPrimary(ctx)
		if err != nil || primary == nil || primary.RefreshPolicy.FetchRoute != domain.FetchRouteProxy {
			t.Fatal("primary route lost")
		}
		if err := current.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigration44RejectsLegacyOverridesAtomically(t *testing.T) {
	ctx := context.Background()
	db, _ := setupEmptyTestDB(t)
	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 43); err != nil {
		t.Fatal(err)
	}
	insertLegacySubscription(t, db, "empty", domain.NowUTC())
	insertLegacySubscription(t, db, "fixed", domain.NowUTC())
	for _, raw := range []string{" ", "inherit", "direct", "proxy", "secret://fixture-ref", "http://fixture-user:fixture-password@relay.test:8080"} {
		if _, err := db.Exec(`UPDATE subscriptions SET refresh_fetch_proxy_ref=? WHERE id='fixed'`, raw); err != nil {
			t.Fatal(err)
		}
		err := runner.Run(ctx)
		if err == nil || !strings.Contains(err.Error(), "manual_subscription_proxy_migration_required") || strings.Contains(err.Error(), "fixture-") {
			t.Fatal("expected sanitized manual migration error")
		}
		if v, err := runner.LatestVersion(ctx); err != nil || v != 43 {
			t.Fatal("failed migration advanced version")
		}
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM subscriptions WHERE (id='fixed' AND refresh_fetch_proxy_ref=?) OR (id='empty' AND refresh_fetch_proxy_ref='')`, raw).Scan(&count); err != nil || count != 2 {
			t.Fatal("original legacy values changed")
		}
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('subscriptions') WHERE name='refresh_fetch_route'`).Scan(&count); err != nil || count != 0 {
			t.Fatal("partial migration")
		}
	}
}
