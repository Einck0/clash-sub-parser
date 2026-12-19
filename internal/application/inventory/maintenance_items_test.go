package inventory_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestMaintenanceLedgerBudgetAndCancellation(t *testing.T) {
	for _, scenario := range []string{"budget", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			db := setupIsolatedWorkflowDB(t)
			defer db.Close()
			subRepo := sqlite.NewSubscriptionRepository(db)
			sub := &domain.Subscription{ID: "ledger-source", Name: "Synthetic", SourceURLSecretRef: "https://synthetic.invalid/feed", Enabled: true, Revision: "v1", CreatedAt: domain.NowUTC(), UpdatedAt: domain.NowUTC()}
			if err := subRepo.Create(ctx, sub); err != nil {
				t.Fatal(err)
			}
			fetcher := newMockWorkflowFetcher()
			fetcher.setResponse(sub.SourceURLSecretRef, &fetch.Response{StatusCode: 200, ContentDigest: "synthetic", Body: []byte("proxies:\n - {name: Ledger, type: ss, server: 192.0.2.9, port: 8388, cipher: aes-128-gcm, password: synthetic}\n")})
			workCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			dialer := func(context.Context, domain.Node) (*http.Client, func() error, error) {
				if scenario == "cancel" {
					cancel()
					return nil, nil, context.Canceled
				}
				return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if strings.Contains(req.URL.Path, "generate_204") {
						return mockHermeticHTTPClient(http.StatusNoContent, "").Transport.RoundTrip(req)
					}
					// A typed budget refusal at the network boundary is not a probe response.
					return nil, platform.ErrBodyBudget
				})}, func() error { return nil }, nil
			}
			orchestrator, inv, _, _ := setupTestMaintenanceOrchestrator(t, db, dialer, fetcher)
			if _, err := inv.ReconcileSubscription(ctx, sub.ID); err != nil {
				t.Fatal(err)
			}
			report, err := orchestrator.Run(workCtx, inventory.MaintenanceConfig{TargetDBPath: ":memory:", Operation: inventory.OperationProbe, ReportDir: filepath.Join(t.TempDir(), "reports"), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}})
			if scenario == "cancel" {
				// Caller cancellation must surface from Run without erasing the
				// accepted run's terminal facts or misclassifying unfinished tasks.
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel error=%v, want context.Canceled", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if report == nil {
				t.Fatal("missing report")
			}
			if report.Probe == nil {
				t.Fatal("missing probe summary")
			}
			summary := report.Probe
			if scenario == "budget" && (summary.BudgetNotExecutedTasks != 1 || summary.CancelledTasks != 0 || summary.CompletedTasks != 1) {
				t.Fatalf("budget conflated with cancellation %+v", summary)
			}
			if scenario == "cancel" && (summary.CancelledTasks != 2 || summary.BudgetNotExecutedTasks != 0) {
				t.Fatalf("cancellation conflated %+v", summary)
			}
			items, _, err := sqlite.NewProbeRunRepository(db).(domain.ProbeItemRepository).ListItems(ctx, summary.RunID, 1, 100)
			if err != nil {
				t.Fatal(err)
			}
			if len(summary.Rows) != 2 || len(items) != 2 {
				t.Fatalf("incomplete maintenance coverage rows=%d items=%d", len(summary.Rows), len(items))
			}
			facts := map[string]domain.ProbeItem{}
			for _, item := range items {
				facts[item.ID] = item
			}
			for _, row := range summary.Rows {
				item, ok := facts[row.ItemID]
				if !ok {
					t.Fatalf("row lost execution link %+v", row)
				}
				if row.ConnectionRevision == nil || item.ConnectionRevision == nil || *row.ConnectionRevision != *item.ConnectionRevision || row.ExecutionState != item.State || row.ExecutionReason != item.Reason {
					t.Fatalf("row/plan disagreement row=%+v item=%+v", row, item)
				}
				if item.State != "completed" {
					if item.ObservationID != nil {
						t.Fatalf("unexecuted item claimed a measurement row=%+v item=%+v", row, item)
					}
					if row.Kind == string(domain.ProbeKindBaseline) {
						// Current baseline must record nonexecution explicitly so an
						// old success cannot remain current. This is not a response.
						if row.Attempt == nil || row.Attempt.Executed || row.RawVerdict != domain.VerdictSkipped || row.ObservedAt == "" || row.LatencyMS != 0 {
							t.Fatalf("baseline nonexecution not explicit row=%+v attempt=%+v item=%+v", row, row.Attempt, item)
						}
						// Both unstarted work and a client cancelled before a request
						// have no responses. Recorder.Snapshot emits an empty array;
						// recordNotExecuted omits it. Reject nonempty or non-array data.
						encoded, err := json.Marshal(row.Attempt.Responses)
						if err != nil {
							t.Fatal(err)
						}
						var responses []json.RawMessage
						if err := json.Unmarshal(encoded, &responses); err != nil || len(responses) != 0 {
							t.Fatalf("unexecuted baseline has response evidence type=%T count=%d err=%v", row.Attempt.Responses, len(responses), err)
						}
					} else if row.Attempt != nil || row.ObservedAt != "" {
						t.Fatalf("fabricated auxiliary measurement row=%+v item=%+v", row, item)
					}
					if scenario == "budget" && row.Status != "budget_not_executed" {
						t.Fatalf("budget category %q", row.Status)
					}
					if scenario == "cancel" && row.Status != "cancelled" {
						t.Fatalf("cancel category %q", row.Status)
					}
				}
			}
		})
	}
}
