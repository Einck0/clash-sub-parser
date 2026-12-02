package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	proberisk "clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/repository/sqlite"
)

// All remote behavior is controlled in-process. No supplier JSON or error
// envelope is asserted here; these are internal execution/security contracts.
func TestInternalRiskExecutionBoundaries(t *testing.T) {
	for _, mode := range []string{"missing_file", "public_file", "invalid_credential", "unregistered", "identity_invalid", "identity_http_error", "error_with_secret", "transport_with_secret", "summary_with_secret", "summary_with_ip", "wrong_provider", "missing_digest", "wrong_digest", "duplicate_trait", "unknown_mixed_trait", "invalid_score", "oversize", "cancel", "budget_exhausted", "canonical_save_failure", "probe_save_failure", "zero_http", "two_requests_one_budget", "swallowed_budget_error", "reserve_storage_failure", "release_storage_failure"} {
		t.Run(mode, func(t *testing.T) {
			_, db := setupTestLifecycleDB(t)
			defer db.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			settings := &domain.IPRiskProviderSettings{Provider: "scamalytics", SchemaVersion: "v1", Enabled: true, SecretReference: "secret://controlled/risk", MaxConcurrency: 1, RequestsPerMinute: 2, DailyRequestBudget: 2, PerRequestTimeout: time.Second, MaxResponseBytes: 100}
			if mode == "oversize" {
				settings.MaxResponseBytes = 1
			}
			if mode == "budget_exhausted" || mode == "two_requests_one_budget" || mode == "swallowed_budget_error" {
				settings.RequestsPerMinute = 1
				settings.DailyRequestBudget = 1
			}
			if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, settings); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "credential")
			data := internalRiskSecret
			if mode == "invalid_credential" {
				data = "wrong controlled credential"
			}
			if mode != "missing_file" {
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "public_file" {
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			}
			registry := proberisk.NewRegistry()
			if mode != "unregistered" {
				if err := registry.Register(controlledInternalRiskProvider{mode: mode}); err != nil {
					t.Fatal(err)
				}
			}
			budget := sqlite.NewIPRiskRequestBudget(db)
			if mode == "budget_exhausted" {
				lease, err := budget.Reserve(ctx, *settings, time.Now().UTC())
				if err != nil {
					t.Fatal(err)
				}
				if err := budget.Release(ctx, lease); err != nil {
					t.Fatal(err)
				}
			}
			var queries, identities, baselines, dials atomic.Int32
			services, err := makeApplicationServices(ctx, db, appServiceOptions{probeRunnerOpts: []probe.DefaultRunnerOption{
				probe.WithNodeScope(domain.NodeScopeAllAssets),
				probe.WithIPRiskRuntime(registry, proberisk.FileCredentials{Reference: settings.SecretReference, Path: path}, budget),
				probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
					dials.Add(1)
					return &http.Client{Transport: startupRiskRoundTripper(func(req *http.Request) (*http.Response, error) {
						// Only the fresh baseline is universally successful. Every
						// identity/provider failure below still reaches its own boundary.
						if req.URL.Host == "cp.cloudflare.com" && req.URL.Path == "/generate_204" {
							baselines.Add(1)
							return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Request: req, Body: http.NoBody}, nil
						}
						body, status := "ip=198.51.100.9\n", 200
						if req.URL.Host == "cloudflare.com" {
							identities.Add(1)
							if mode == "identity_invalid" {
								body = "ip=not-an-address\n"
							}
							if mode == "identity_http_error" {
								status = 503
							}
						} else if req.URL.Host == "risk-fixture.invalid" {
							queries.Add(1)
							body = "40"
							if mode == "invalid_score" {
								body = "101"
							}
							if mode == "transport_with_secret" {
								return nil, &url.Error{Op: "Get", URL: "https://risk-fixture.invalid/?key=" + internalRiskSecret + "&ip=198.51.100.9", Err: errors.New("controlled failure")}
							}
							if mode == "cancel" {
								return nil, context.Canceled
							}
						} else {
							return nil, errors.New("unexpected outbound")
						}
						return &http.Response{StatusCode: status, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(body))}, nil
					})}, nil, nil
				}),
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer services.probeScheduler.Close()
			const nodeID = "node_aaaaaaaaaaaaaaaa"
			if err := services.nodeRepo.UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, DisplayName: "Internal failure node", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
				t.Fatal(err)
			}
			if mode == "canonical_save_failure" {
				if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_internal_risk BEFORE INSERT ON ip_risk_observations BEGIN SELECT RAISE(ABORT,'controlled canonical failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "probe_save_failure" {
				if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_internal_probe BEFORE INSERT ON probe_observations WHEN NEW.kind='ip_risk' BEGIN SELECT RAISE(ABORT,'controlled probe failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "reserve_storage_failure" {
				if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_internal_budget_reserve BEFORE INSERT ON ip_risk_request_counters BEGIN SELECT RAISE(ABORT,'controlled budget reserve failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "release_storage_failure" {
				if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_internal_budget_release BEFORE DELETE ON ip_risk_request_leases BEGIN SELECT RAISE(ABORT,'controlled budget release failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			run, err := services.probeService.Create(ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "internal-failure", NodeLogicalIDs: []string{nodeID}, Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk}})
			if err != nil {
				t.Fatal(err)
			}
			runErr := services.probeService.TriggerRun(ctx, run.ID, nil, nil, nil)
			if mode == "canonical_save_failure" || mode == "probe_save_failure" || mode == "reserve_storage_failure" || mode == "release_storage_failure" {
				if runErr == nil {
					t.Fatal("real storage failure hidden")
				}
			} else if runErr != nil {
				t.Fatalf("controlled nonfatal outcome failed lifecycle: %v", runErr)
			}
			storedRun, err := services.probeRunRepo.GetByID(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			observations, err := services.probeObsRepo.ListByRun(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			risks, total, err := services.riskObsRepo.List(ctx, domain.IPRiskObservationFilter{NodeLogicalID: nodeID})
			wantRisks := 0
			if mode == "release_storage_failure" {
				wantRisks = 1
			}
			if err != nil || total != wantRisks {
				t.Fatalf("canonical result inconsistent with actual response: %+v want=%d err=%v", risks, wantRisks, err)
			}
			items, _, err := services.probeRunRepo.(domain.ProbeItemRepository).ListItems(ctx, run.ID, 1, 10)
			if err != nil || len(items) != 2 {
				t.Fatalf("item ledger: %+v %v", items, err)
			}
			// Select by kind: repository order is not an execution contract.
			var riskItem domain.ProbeItem
			for _, item := range items {
				switch item.Kind {
				case domain.ProbeKindBaseline:
					if item.State != "completed" || item.Verdict == nil || *item.Verdict != domain.VerdictAvailable || item.ObservationID == nil || item.ResultError != "" {
						t.Fatalf("risk failure contaminated fresh baseline: %+v", item)
					}
				case domain.ProbeKindIPRisk:
					riskItem = item
				default:
					t.Fatalf("unexpected item: %+v", item)
				}
			}
			if riskItem.ID == "" || baselines.Load() != 1 || dials.Load() != 1 {
				t.Fatalf("missing risk item or duplicate node session: item=%+v baseline=%d dials=%d", riskItem, baselines.Load(), dials.Load())
			}
			var riskObservations []domain.ProbeObservation
			for _, obs := range observations {
				switch obs.Kind {
				case domain.ProbeKindBaseline:
					if obs.Verdict != domain.VerdictAvailable || obs.Attempt == nil || !obs.Attempt.Executed {
						t.Fatalf("fresh baseline failed before risk boundary: %+v", obs)
					}
				case domain.ProbeKindIPRisk:
					riskObservations = append(riskObservations, obs)
				default:
					t.Fatalf("unexpected observation: %+v", obs)
				}
			}
			if len(observations) != 1+len(riskObservations) {
				t.Fatalf("fresh baseline evidence missing: %+v", observations)
			}
			if mode == "probe_save_failure" {
				if len(riskObservations) != 0 || riskItem.ObservationID != nil || storedRun.State != domain.ProbeRunStateFailed || storedRun.FailureReason != "observation_save_failed" || riskItem.State != "failed" || riskItem.Reason != "observation_save_failed" || queries.Load() != 1 {
					t.Fatalf("risk probe write failure did not reach its boundary: run=%+v item=%+v observations=%+v queries=%d", storedRun, riskItem, observations, queries.Load())
				}
			}
			if mode == "canonical_save_failure" {
				if len(riskObservations) != 1 || riskObservations[0].Verdict != domain.VerdictAvailable || riskObservations[0].RiskScore != "40" || riskItem.ResultError != "risk_result_save_failed" || storedRun.FailureReason != "risk_result_save_failed" {
					t.Fatalf("saved provider evidence lost: %+v %+v", observations, items)
				}
			} else if mode == "release_storage_failure" {
				if len(riskObservations) != 1 || riskObservations[0].Verdict != domain.VerdictAvailable || riskObservations[0].RiskScore != "40" || len(risks) != 1 || risks[0].ProbeObservationID == nil || *risks[0].ProbeObservationID != riskObservations[0].ID {
					t.Fatalf("release failure discarded valid linked response: %+v %+v", observations, risks)
				}
			} else {
				for _, obs := range riskObservations {
					if obs.Verdict == domain.VerdictAvailable || obs.RiskScore != "" {
						t.Fatalf("failure retained usable score: %+v", obs)
					}
				}
			}
			if mode == "duplicate_trait" || mode == "unknown_mixed_trait" || mode == "wrong_digest" {
				if queries.Load() != 1 || len(riskObservations) != 1 || riskObservations[0].Verdict != domain.VerdictError || riskObservations[0].Attempt == nil || !riskObservations[0].Attempt.Executed || riskItem.ResultError != "" || storedRun.State != domain.ProbeRunStateSucceeded {
					t.Fatal("invalid completed candidate was skipped, published, or misclassified as a storage failure")
				}
			}
			wantReason := map[string]string{
				"missing_file": "risk_credentials_unavailable", "public_file": "risk_credentials_unavailable",
				"invalid_credential": "risk_credentials_invalid", "unregistered": "risk_provider_adapter_unavailable",
				"identity_invalid": "invalid_exit_identity", "identity_http_error": "identity_http_error",
				"summary_with_secret": "risk_candidate_invalid", "summary_with_ip": "risk_candidate_invalid",
				"wrong_provider": "risk_candidate_invalid", "missing_digest": "risk_candidate_invalid", "wrong_digest": "risk_candidate_invalid",
				"duplicate_trait": "risk_candidate_invalid", "unknown_mixed_trait": "risk_candidate_invalid",
				"invalid_score": "risk_candidate_invalid", "oversize": "risk_response_too_large",
				"error_with_secret": "transport_error", "transport_with_secret": "transport_error",
				"cancel": "cancelled", "budget_exhausted": "risk_request_budget_exhausted",
				"reserve_storage_failure": "risk_budget_storage_failed",
				"zero_http":               "risk_candidate_unverified", "two_requests_one_budget": "risk_request_budget_exhausted", "swallowed_budget_error": "risk_request_budget_exhausted",
			}[mode]
			if wantReason != "" {
				got := riskItem.Reason
				if len(riskObservations) > 0 && riskObservations[0].Attempt != nil {
					got = riskObservations[0].Attempt.Reason
				}
				if got != wantReason {
					t.Fatalf("wrong scoped outcome: got=%s want=%s item=%+v obs=%+v", got, wantReason, riskItem, riskObservations)
				}
			}
			if mode == "missing_file" || mode == "public_file" || mode == "invalid_credential" || mode == "unregistered" {
				if identities.Load() != 0 || queries.Load() != 0 || riskItem.State != "skipped" {
					t.Fatalf("unready provider queried identity/supplier: identity=%d queries=%d item=%+v", identities.Load(), queries.Load(), riskItem)
				}
			}
			if mode == "zero_http" || mode == "two_requests_one_budget" || mode == "swallowed_budget_error" {
				wantCalls := int32(1)
				if mode == "zero_http" {
					wantCalls = 0
				}
				var used int
				if err := db.QueryRowContext(ctx, "SELECT COALESCE(SUM(day_used),0) FROM ip_risk_request_counters").Scan(&used); err != nil || used != int(wantCalls) || queries.Load() != wantCalls {
					t.Fatalf("incorrect per-request charge: used=%d calls=%d want=%d err=%v", used, queries.Load(), wantCalls, err)
				}
			}
			if mode == "identity_invalid" || mode == "identity_http_error" || mode == "budget_exhausted" {
				if queries.Load() != 0 {
					t.Fatal("supplier called without identity/budget")
				}
			}
			if mode == "reserve_storage_failure" || mode == "release_storage_failure" {
				if storedRun.State != domain.ProbeRunStateFailed || storedRun.FailureReason != "risk_budget_storage_failed" {
					t.Fatalf("budget storage failure classification lost: %+v", storedRun)
				}
				if mode == "reserve_storage_failure" && queries.Load() != 0 || mode == "release_storage_failure" && queries.Load() != 1 {
					t.Fatal("storage failure changed admission count")
				}
			}
			serialized, err := json.Marshal([]any{storedRun, observations, risks, items})
			if err != nil {
				t.Fatal(err)
			}
			if runErr != nil {
				serialized = append(serialized, runErr.Error()...)
			}
			for _, secret := range []string{internalRiskSecret, "198.51.100.9", "https://risk-fixture.invalid/", "secret://controlled/risk"} {
				if strings.Contains(string(serialized), secret) {
					t.Fatal("transient risk input leaked into persisted outcome/error")
				}
			}
		})
	}
}
