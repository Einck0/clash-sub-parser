package inventory_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestBulkRefreshVisitsEverySubscriptionPage(t *testing.T) {
	db := setupIsolatedWorkflowDB(t)
	defer db.Close()
	ctx := context.Background()
	repo := sqlite.NewSubscriptionRepository(db)
	now := time.Now().UTC()
	for i := 0; i < 102; i++ {
		id := fmt.Sprintf("bulk-refresh-%03d", i)
		sub := &domain.Subscription{ID: id, Name: id, SourceURLSecretRef: "https://fixture.invalid/sub", Enabled: i != 101, Revision: id, CreatedAt: now, UpdatedAt: now, RefreshPolicy: domain.RefreshPolicy{IntervalSeconds: 3600, TimeoutSeconds: 30, MaxResponseBytes: 1024}}
		if err := repo.Create(ctx, sub); err != nil {
			t.Fatal(err)
		}
	}
	orchestrator, _, _, _ := setupTestMaintenanceOrchestrator(t, db, nil, nil)
	report, err := orchestrator.Run(ctx, inventory.MaintenanceConfig{TargetDBPath: ":memory:", Operation: inventory.OperationRefresh, DryRun: true, ReportDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if report.Refresh == nil || report.Refresh.TotalSources != 102 || report.Refresh.EnabledSources != 101 || len(report.Refresh.Sources) != 101 {
		t.Fatalf("truncated refresh: %+v", report.Refresh)
	}
	seen := map[string]bool{}
	for _, source := range report.Refresh.Sources {
		if seen[source.SubscriptionID] {
			t.Fatalf("duplicate source %s", source.SubscriptionID)
		}
		seen[source.SubscriptionID] = true
	}
	if !seen["bulk-refresh-100"] {
		t.Fatal("second page was not visited")
	}
	var fetches int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM subscription_fetches").Scan(&fetches); err != nil {
		t.Fatal(err)
	}
	if fetches != 0 {
		t.Fatal("dry run performed external refresh")
	}
}
