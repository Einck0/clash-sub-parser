package sqlite_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func budgetSettings() domain.IPRiskProviderSettings {
	return domain.IPRiskProviderSettings{Provider: "scamalytics", SchemaVersion: "v1", Enabled: true,
		SecretReference: "secret://controlled/risk", MaxConcurrency: 2, RequestsPerMinute: 3,
		DailyRequestBudget: 4, PerRequestTimeout: 5 * time.Second, MaxResponseBytes: 1024}
}

func TestRiskBudgetConcurrentRunsAndRestart(t *testing.T) {
	ctx := context.Background()
	cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "risk-budget.db"))
	db, err := sqlite.OpenAndMigrate(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	settings := budgetSettings()
	if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, &settings); err != nil {
		t.Fatal(err)
	}
	// Independent repositories/connections represent overlapping manual and
	// periodic runners. The barrier holds their leases until all contend.
	other, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	budgets := []domain.IPRiskRequestBudget{sqlite.NewIPRiskRequestBudget(db), sqlite.NewIPRiskRequestBudget(other)}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	start := make(chan struct{})
	var wg sync.WaitGroup
	leases := make(chan string, 8)
	errors := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(b domain.IPRiskRequestBudget) {
			defer wg.Done()
			<-start
			lease, err := b.Reserve(ctx, settings, now)
			if err != nil {
				if de, ok := domain.AsDomainError(err); !ok || de.Code != "risk_request_budget_exhausted" {
					errors <- err
				}
				return
			}
			leases <- lease
		}(budgets[i%2])
	}
	close(start)
	wg.Wait()
	close(leases)
	close(errors)
	for err := range errors {
		t.Errorf("concurrent budget storage failed: %v", err)
	}
	if len(leases) != 2 {
		t.Fatalf("concurrency admitted %d, want 2", len(leases))
	}
	for lease := range leases {
		if err := budgets[0].Release(ctx, lease); err != nil {
			t.Fatal(err)
		}
	}
	third, err := budgets[1].Reserve(ctx, settings, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := budgets[1].Release(ctx, third); err != nil {
		t.Fatal(err)
	}
	if _, err := budgets[0].Reserve(ctx, settings, now); err == nil {
		t.Fatal("minute count refunded with released leases")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.OpenAndMigrate(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	budget := sqlite.NewIPRiskRequestBudget(db)
	if _, err := budget.Reserve(ctx, settings, now); err == nil {
		t.Fatal("restart reset minute count")
	}
	fourth, err := budget.Reserve(ctx, settings, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash: do not release this lease. Its request count remains.
	if fourth == "" {
		t.Fatal("missing crash lease")
	}
	if _, err := budget.Reserve(ctx, settings, now.Add(2*time.Minute)); err == nil {
		t.Fatal("expired lease reset daily budget")
	}
	if _, err := budget.Reserve(ctx, settings, now.Add(-time.Minute)); err == nil {
		t.Fatal("clock rollback refilled budget")
	}
	if _, err := budget.Reserve(ctx, settings, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func TestRiskBudgetCancelAndStorageFailure(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	settings := budgetSettings()
	if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, &settings); err != nil {
		t.Fatal(err)
	}
	budget := sqlite.NewIPRiskRequestBudget(db)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := budget.Reserve(cancelled, settings, time.Now()); err == nil {
		t.Fatal("cancelled reservation succeeded")
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ip_risk_request_leases`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cancel left lease: %d %v", count, err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_risk_lease BEFORE INSERT ON ip_risk_request_leases BEGIN SELECT RAISE(ABORT,'controlled lease failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := budget.Reserve(ctx, settings, time.Now()); err == nil {
		t.Fatal("lease storage failure hidden")
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ip_risk_request_counters`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial reservation committed: %d %v", count, err)
	}
}

func TestRiskBudgetUpgradeSealed36AndReopenPreservesData(t *testing.T) {
	ctx := context.Background()
	cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "upgrade.db"))
	db, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 36); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.CheckSubscriptionStorageReady(ctx, db); err != nil {
		t.Fatal(err)
	}
	settings := budgetSettings()
	if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, &settings); err != nil {
		t.Fatal(err)
	}
	original, err := sqlite.NewIPRiskProviderSettingsRepository(db).Get(ctx, settings.Provider, settings.SchemaVersion)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{{LogicalID: "node_aaaaaaaaaaaaaaaa", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, DisplayName: "Protected fixture"}}); err != nil {
		t.Fatal(err)
	}
	var originalNode string
	if err := db.QueryRowContext(ctx, `SELECT config_json FROM nodes WHERE logical_id='node_aaaaaaaaaaaaaaaa'`).Scan(&originalNode); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"upgrade", "reopen"} {
		db, err = sqlite.OpenAndMigrate(ctx, cfg)
		if err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		version, err := sqlite.NewMigrationRunner(db, migrations.FS).LatestVersion(ctx)
		if err != nil || version != 41 {
			t.Fatalf("version=%d %v", version, err)
		}
		stored, err := sqlite.NewIPRiskProviderSettingsRepository(db).Get(ctx, settings.Provider, settings.SchemaVersion)
		if err != nil || *stored != *original {
			t.Fatalf("protected provider changed: %+v %v", stored, err)
		}
		var got string
		if err := db.QueryRowContext(ctx, `SELECT config_json FROM nodes WHERE logical_id='node_aaaaaaaaaaaaaaaa'`).Scan(&got); err != nil || got != originalNode {
			t.Fatalf("protected node changed: %s %v", got, err)
		}
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("foreign keys=%d %v", count, err)
		}
		if err := sqlite.CheckSubscriptionStorageReady(ctx, db); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
