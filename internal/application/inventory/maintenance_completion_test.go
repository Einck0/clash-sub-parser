package inventory_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestMaintenanceConcurrentCompletionSurvivesOwnHistoryRetirement(t *testing.T) {
	for _, foreignRetirement := range []bool{false, true} {
		t.Run(fmt.Sprintf("foreign_retirement=%t", foreignRetirement), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "shared.db"))
			db, err := sqlite.OpenAndMigrate(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			entered, release := make(chan struct{}), make(chan struct{})
			dialer := func(ctx context.Context, _ domain.Node) (*http.Client, func() error, error) {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, nil, ctx.Err()
				}
				return mockHermeticHTTPClient(http.StatusNoContent, ""), func() error { return nil }, nil
			}
			fetcher := newMockWorkflowFetcher()
			orchestrator, inv, _, _ := setupTestMaintenanceOrchestrator(t, db, dialer, fetcher)
			sub := &domain.Subscription{ID: "handoff-source", Name: "Synthetic", SourceURLSecretRef: "https://synthetic.invalid/feed", Enabled: true, Revision: "v1", CreatedAt: domain.NowUTC(), UpdatedAt: domain.NowUTC()}
			if err := sqlite.NewSubscriptionRepository(db).Create(ctx, sub); err != nil {
				t.Fatal(err)
			}
			fetcher.setResponse(sub.SourceURLSecretRef, &fetch.Response{StatusCode: 200, ContentDigest: "synthetic", Body: []byte("proxies:\n - {name: Handoff, type: ss, server: 192.0.2.9, port: 8388, cipher: aes-128-gcm, password: synthetic}\n")})
			if _, err := inv.ReconcileSubscription(ctx, sub.ID); err != nil {
				t.Fatal(err)
			}
			type outcome struct {
				report *inventory.MaintenanceReport
				err    error
			}
			done := make(chan outcome, 1)
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			go func() {
				report, err := orchestrator.Run(ctx, inventory.MaintenanceConfig{TargetDBPath: cfg.Path, Operation: inventory.OperationProbe, AllowConcurrentService: true, ReportDir: t.TempDir(), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}})
				done <- outcome{report, err}
			}()
			select {
			case <-entered:
			case result := <-done:
				t.Fatalf("maintenance never executed: %+v", result)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			// A second real service/connection completes later admissions while the
			// older maintenance owner remains blocked in its actual node session.
			peerDB, err := sqlite.OpenAndMigrate(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer peerDB.Close()
			peerRuns := sqlite.NewProbeRunRepository(peerDB)
			peerObs := sqlite.NewProbeObservationRepository(peerDB)
			nodes, err := sqlite.NewNodeRepository(peerDB).ListAll(ctx, domain.NodeFilter{ActiveOnly: true})
			if err != nil || len(nodes) != 1 {
				t.Fatalf("nodes=%+v err=%v", nodes, err)
			}
			node := nodes[0]
			peer := probe.NewService(peerRuns, probe.WithClock(func() time.Time { return time.Now().UTC().Add(time.Minute) }))
			for i := 0; i < 12; i++ {
				run, err := peer.Create(ctx, probe.CreateRunCommand{ActorScope: "peer", IdempotencyKey: fmt.Sprintf("newer-%02d", i), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, Deadline: time.Now().Add(time.Hour)})
				if err != nil {
					t.Fatal(err)
				}
				if err := peer.Execute(ctx, run.ID, func(context.Context) error {
					return peerObs.Create(ctx, &domain.ProbeObservation{ID: run.ID + "/newer", ProbeRunID: run.ID, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictError, ConnectionRevision: &node.ConnectionRevision, ObservedAt: time.Now().UTC(), Attempt: &domain.ProbeAttemptEvidence{Executed: true, StartedAt: run.CreatedAt, FinishedAt: time.Now().UTC()}})
				}); err != nil {
					t.Fatal(err)
				}
			}
			var maintenanceID string
			if err := peerDB.QueryRowContext(ctx, `SELECT id FROM probe_runs WHERE actor_scope='maintenance'`).Scan(&maintenanceID); err != nil {
				t.Fatal(err)
			}
			if foreignRetirement {
				// Another owner has no operation-local completion slot. A receipt
				// corroborates cancellation but cannot provide a complete report.
				if err := peerRuns.UpdateState(ctx, maintenanceID, domain.ProbeRunStateCancelled); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			var result outcome
			select {
			case result = <-done:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if foreignRetirement {
				if result.err == nil || result.report == nil || result.report.Status != "FAILED" || result.report.Probe == nil || result.report.Probe.RunID != maintenanceID || len(result.report.Probe.Rows) != 0 {
					t.Fatalf("missing completion fabricated a report: %+v %v", result.report, result.err)
				}
				data, err := os.ReadFile(result.report.ReportFilePath)
				if err != nil {
					t.Fatal(err)
				}
				var saved inventory.MaintenanceReport
				if err := json.Unmarshal(data, &saved); err != nil || saved.Status != "FAILED" || saved.Probe == nil || saved.Probe.RunID != maintenanceID {
					t.Fatalf("saved failure lost identity/status: %+v %v", saved, err)
				}
				return
			}
			if result.err != nil || result.report == nil || result.report.Status != "PASS" {
				t.Fatalf("maintenance completion=%+v err=%v", result.report, result.err)
			}
			summary := result.report.Probe
			if summary == nil || summary.TotalTasksScheduled != 1 || summary.CompletedTasks != 1 || len(summary.Rows) != 1 || summary.Rows[0].ExecutionState != "completed" || summary.Rows[0].RawVerdict != domain.VerdictAvailable || summary.Rows[0].ItemID != domain.ProbeItemID(summary.RunID, node.LogicalID, domain.ProbeKindBaseline) {
				t.Fatalf("incomplete handoff: %+v", summary)
			}
			var headers, items int
			if err := peerDB.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM probe_runs),(SELECT COUNT(*) FROM probe_run_items WHERE run_id=?)`, summary.RunID).Scan(&headers, &items); err != nil || headers != 10 || items != 0 {
				t.Fatalf("cap/items=%d/%d err=%v", headers, items, err)
			}
			if _, err := peerRuns.GetByID(ctx, summary.RunID); err == nil {
				t.Fatal("maintenance report pinned retired history")
			}
			latest, err := peerObs.ListLatestByNodes(ctx, []string{node.LogicalID}, nil)
			if err != nil || latest[node.LogicalID][domain.ProbeKindBaseline].Verdict != domain.VerdictError {
				t.Fatalf("old report replaced newer current result: %+v %v", latest, err)
			}
			data, err := os.ReadFile(result.report.ReportFilePath)
			if err != nil {
				t.Fatal(err)
			}
			var saved inventory.MaintenanceReport
			if err := json.Unmarshal(data, &saved); err != nil || saved.Status != "PASS" || saved.Probe == nil || len(saved.Probe.Rows) != 1 || saved.Probe.Rows[0].ItemID != summary.Rows[0].ItemID {
				t.Fatalf("saved completion differs: %+v %v", saved, err)
			}
		})
	}
}
