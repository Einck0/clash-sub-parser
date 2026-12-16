package inventory_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestMaintenanceRefreshCommittedPartialAdoptionIsSuccessful(t *testing.T) {
	ctx := context.Background()
	db := setupIsolatedWorkflowDB(t)
	defer db.Close()
	fetcher := newMockWorkflowFetcher()
	orchestrator, _, _, _ := setupTestMaintenanceOrchestrator(t, db, nil, fetcher)
	now := domain.NowUTC()
	sub := &domain.Subscription{ID: "maintenance-partial", Name: "Synthetic", SourceURLSecretRef: "https://synthetic.invalid/partial", Enabled: true, Revision: "v1", CreatedAt: now, UpdatedAt: now}
	if err := sqlite.NewSubscriptionRepository(db).Create(ctx, sub); err != nil {
		t.Fatal(err)
	}
	fetcher.setResponse(sub.SourceURLSecretRef, &fetch.Response{StatusCode: 200, ContentDigest: "synthetic-partial", Body: []byte("proxies:\n - {name: Valid, type: ss, server: 192.0.2.1, port: 8388, cipher: aes-128-gcm, password: fixture}\n - {name: Rejected, type: ss, server: 192.0.2.2, cipher: aes-128-gcm, password: fixture}\n")})
	report, err := orchestrator.Run(ctx, inventory.MaintenanceConfig{Operation: inventory.OperationRefresh, ReportDir: t.TempDir()})
	if err != nil || report == nil || report.Status != "PASS" || report.Refresh == nil {
		t.Fatalf("committed partial adoption treated as execution failure: %+v %v", report, err)
	}
	summary := report.Refresh
	if summary.FailedSources != 0 || summary.SuccessfulSources != 1 || len(summary.Sources) != 1 || summary.Sources[0].Status != string(domain.FetchOutcomePartial) || summary.TotalNodesParsed != 2 || summary.TotalNodesValid != 1 || summary.TotalNodesRejected != 1 {
		t.Fatalf("partial-adoption facts lost: %+v", summary)
	}
	data, err := os.ReadFile(report.ReportFilePath)
	if err != nil {
		t.Fatal(err)
	}
	var saved inventory.MaintenanceReport
	if err := json.Unmarshal(data, &saved); err != nil || saved.Status != "PASS" || saved.Refresh == nil || saved.Refresh.Sources[0].Status != string(domain.FetchOutcomePartial) {
		t.Fatalf("saved report misclassified partial source: %+v %v", saved, err)
	}
}
