package inventory_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

type completionFixtureRunner func(context.Context, *domain.ProbeRun, []string, []domain.ProbeKind) error

func (f completionFixtureRunner) Run(ctx context.Context, run *domain.ProbeRun, ids []string, kinds []domain.ProbeKind) error {
	return f(ctx, run, ids, kinds)
}

func TestMaintenanceCompletionCountsDownstreamFailureAndKeepsMeasurement(t *testing.T) {
	ctx := context.Background()
	db := setupIsolatedWorkflowDB(t)
	defer db.Close()
	fetcher := newMockWorkflowFetcher()
	_, inv, _, _ := setupTestMaintenanceOrchestrator(t, db, func(context.Context, domain.Node) (*http.Client, func() error, error) {
		t.Fatal("fixture must not dial")
		return nil, nil, nil
	}, fetcher)
	subRepo := sqlite.NewSubscriptionRepository(db)
	sub := &domain.Subscription{ID: "report-failure", Name: "Synthetic", SourceURLSecretRef: "https://synthetic.invalid/failure", Enabled: true, Revision: "v1", CreatedAt: domain.NowUTC(), UpdatedAt: domain.NowUTC()}
	if err := subRepo.Create(ctx, sub); err != nil {
		t.Fatal(err)
	}
	fetcher.setResponse(sub.SourceURLSecretRef, &fetch.Response{StatusCode: 200, ContentDigest: "synthetic", Body: []byte("proxies:\n - {name: Failure, type: ss, server: 192.0.2.9, port: 8388, cipher: aes-128-gcm, password: synthetic}\n")})
	if _, err := inv.ReconcileSubscription(ctx, sub.ID); err != nil {
		t.Fatal(err)
	}
	nodes := sqlite.NewNodeRepository(db)
	runs := sqlite.NewProbeRunRepository(db)
	observations := sqlite.NewProbeObservationRepository(db)
	runner := completionFixtureRunner(func(ctx context.Context, run *domain.ProbeRun, ids []string, kinds []domain.ProbeKind) error {
		node, err := nodes.GetByLogicalID(ctx, ids[0])
		if err != nil {
			return err
		}
		ledger := runs.(domain.ProbeItemRepository)
		for _, kind := range kinds {
			id := domain.ProbeItemID(run.ID, node.LogicalID, kind)
			for _, state := range []string{"queued", "running"} {
				if err := ledger.TransitionItem(ctx, id, state, ""); err != nil {
					return err
				}
			}
			obs := &domain.ProbeObservation{ID: id + "/observation", ProbeRunID: run.ID, NodeLogicalID: node.LogicalID, Kind: kind, Verdict: domain.VerdictAvailable, ConnectionRevision: &node.ConnectionRevision, ObservedAt: time.Now().UTC(), RiskScore: "20", Attempt: &domain.ProbeAttemptEvidence{Executed: true, Category: "success", BodyBytes: 10, BudgetLimit: 100}}
			if err := observations.Create(ctx, obs); err != nil {
				return err
			}
			if kind == domain.ProbeKindIPRisk {
				if err := runs.(domain.ProbeItemResultErrorRepository).RecordItemResultError(ctx, id, "risk_result_save_failed"); err != nil {
					return err
				}
			}
		}
		return errors.New("synthetic downstream save failure")
	})
	service := probe.NewService(runs, probe.WithNodeRepository(nodes), probe.WithRunner(runner))
	orchestrator := inventory.NewMaintenanceOrchestrator(db, subRepo, nodes, observations, runs, inv, runner, service, nil, sqlite.NewAuditRepository(db))
	for _, operation := range []inventory.MaintenanceOperation{inventory.OperationProbe, inventory.OperationValidate} {
		report, err := orchestrator.Run(ctx, inventory.MaintenanceConfig{TargetDBPath: ":memory:", Operation: operation, ReportDir: t.TempDir(), Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk}})
		if err != nil || report.Status == "PASS" || report.Probe == nil {
			t.Fatalf("downstream failure reported success: %+v %v", report, err)
		}
		s := report.Probe
		if s.TotalTasksScheduled != 2 || s.CompletedTasks != 1 || s.FailedTasks != 1 || s.UnknownTasks+s.CancelledTasks+s.BudgetNotExecutedTasks+s.RestrictedTasks+s.SkippedTasks+s.StaleTasks != 0 || s.TotalBytesDownloaded != 20 {
			t.Fatalf("double/missing task accounting: %+v", s)
		}
		for _, row := range s.Rows {
			if row.Kind == string(domain.ProbeKindIPRisk) && (row.RawVerdict != domain.VerdictAvailable || row.ExecutionState != "completed" || row.ResultError != "risk_result_save_failed" || row.Status != "fail" || row.RiskSource != nil) {
				t.Fatalf("measurement/storage facts collapsed: %+v", row)
			}
		}
		data, err := os.ReadFile(report.ReportFilePath)
		if err != nil {
			t.Fatal(err)
		}
		var saved inventory.MaintenanceReport
		if err := json.Unmarshal(data, &saved); err != nil || saved.Status == "PASS" || saved.Probe.FailedTasks != 1 {
			t.Fatalf("saved failure changed: %+v %v", saved, err)
		}
	}
}
