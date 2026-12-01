package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

type startupRiskRoundTripper func(*http.Request) (*http.Response, error)

func (f startupRiskRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Real migrations + startup wiring + service/runner + HTTP reads. Only the node
// outbound is controlled. No test-only provider seed may hide fresh readiness.
func TestApplicationStartupRiskPrerequisiteAndFiveKindHTTPResults(t *testing.T) {
	for _, scenario := range []string{"fresh_zero_provider_rows", "disabled_provider_preserved", "enabled_without_adapter"} {
		t.Run(scenario, func(t *testing.T) {
			_, db := setupTestLifecycleDB(t)
			defer db.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			providerRepo := sqlite.NewIPRiskProviderSettingsRepository(db)
			wantReason, wantProviderRows := "risk_provider_not_configured", 0
			var original *domain.IPRiskProviderSettings
			if scenario != "fresh_zero_provider_rows" {
				original = &domain.IPRiskProviderSettings{Provider: "scamalytics", SchemaVersion: "v1", Enabled: scenario == "enabled_without_adapter",
					SecretReference: "vault://fixtures/scamalytics", MaxConcurrency: 2, RequestsPerMinute: 3,
					DailyRequestBudget: 4, PerRequestTimeout: time.Second, MaxResponseBytes: 1024}
				if err := providerRepo.Upsert(ctx, original); err != nil {
					t.Fatal(err)
				}
				wantReason, wantProviderRows = "risk_provider_disabled", 1
				if original.Enabled {
					wantReason = "risk_provider_adapter_unavailable"
				}
			}
			var before int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ip_risk_provider_settings").Scan(&before); err != nil || before != wantProviderRows {
				t.Fatalf("invalid fresh/disabled baseline: %d %v", before, err)
			}
			var riskRequests atomic.Int32
			services, err := makeApplicationServices(ctx, db, appServiceOptions{probeRunnerOpts: []probe.DefaultRunnerOption{
				probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithPlatforms([]string{"netflix", "claude"}),
				probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
					return &http.Client{Transport: startupRiskRoundTripper(func(req *http.Request) (*http.Response, error) {
						if req.URL.Host == "scamalytics.com" || req.URL.Host == "cloudflare.com" {
							riskRequests.Add(1)
							return nil, errors.New("unready risk must not query")
						}
						status := http.StatusServiceUnavailable
						if req.URL.Host == "cp.cloudflare.com" {
							status = http.StatusNoContent
						}
						return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
					})}, nil, nil
				}),
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer services.probeScheduler.Close()
			const nodeID = "node_aaaaaaaaaaaaaaaa"
			if err := services.nodeRepo.UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, DisplayName: "Controlled startup node", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
				t.Fatal(err)
			}
			run, err := services.probeService.Create(ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "ordinary-five-kinds", NodeLogicalIDs: []string{nodeID}, Kinds: []domain.ProbeKind{
				domain.ProbeKindBaseline, domain.ProbeKindStreaming, domain.ProbeKindAI, domain.ProbeKindIPRisk, domain.ProbeKindGeo,
			}})
			if err != nil {
				t.Fatal(err)
			}
			if err := services.probeService.TriggerRun(ctx, run.ID, nil, nil, nil); err != nil {
				t.Fatalf("unconfigured risk must not cause a normalized-save run failure: %v", err)
			}
			router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: "startup-risk-test-admin-token", ProbeService: services.probeService, ProbeRunRepository: services.probeRunRepo, ProbeObservationRepository: services.probeObsRepo})
			read := func(path string, result any) {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
				req.Header.Set("Authorization", "Bearer startup-risk-test-admin-token")
				response := httptest.NewRecorder()
				router.ServeHTTP(response, req)
				if response.Code != http.StatusOK {
					t.Fatalf("GET %s: %d %s", path, response.Code, response.Body.String())
				}
				if strings.Contains(response.Body.String(), "vault://") {
					t.Fatal("provider configuration leaked through probe HTTP")
				}
				if err := json.Unmarshal(response.Body.Bytes(), result); err != nil {
					t.Fatal(err)
				}
			}
			var runResponse struct {
				Data domain.ProbeRun `json:"data"`
			}
			read("/api/v1/probes/runs/"+run.ID, &runResponse)
			got := runResponse.Data
			if got.State != domain.ProbeRunStateSucceeded || got.FailureReason != "" || got.Progress == nil || got.Progress.Total != 5 || got.Progress.Completed != 4 || got.Progress.Skipped != 1 {
				t.Fatalf("wrong lifecycle/progress: %+v", got)
			}
			var itemsResponse struct {
				Data transporthttp.PaginatedData[domain.ProbeItem] `json:"data"`
			}
			read("/api/v1/probes/runs/"+run.ID+"/items", &itemsResponse)
			if itemsResponse.Data.Total != 5 || len(itemsResponse.Data.Items) != 5 {
				t.Fatalf("lost item scopes: %+v", itemsResponse.Data)
			}
			for _, item := range itemsResponse.Data.Items {
				if item.Kind == domain.ProbeKindIPRisk {
					if item.State != "skipped" || item.Reason != wantReason || item.ObservationID != nil || item.Verdict != nil || item.ResultError != "" {
						t.Fatalf("unqueried risk reported as queried/saved: %+v", item)
					}
					continue
				}
				if item.State != "completed" || item.ObservationID == nil || item.Verdict == nil {
					t.Fatalf("actual independent observation lost: %+v", item)
				}
				var observationResponse struct {
					Data domain.ProbeObservation `json:"data"`
				}
				read("/api/v1/probes/runs/"+run.ID+"/observations/"+*item.ObservationID, &observationResponse)
				observation := observationResponse.Data
				wantVerdict := domain.VerdictError
				if item.Kind == domain.ProbeKindBaseline {
					wantVerdict = domain.VerdictAvailable
				}
				if observation.Kind != item.Kind || observation.NodeLogicalID != nodeID || observation.ProbeRunID != run.ID || observation.Verdict != wantVerdict || *item.Verdict != wantVerdict || observation.ObservedAt.IsZero() {
					t.Fatalf("HTTP item/exact scope diverged: %+v %+v", item, observation)
				}
			}
			var providerCount, riskCount, fkEnabled int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ip_risk_provider_settings").Scan(&providerCount); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ip_risk_observations").Scan(&riskCount); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fkEnabled); err != nil {
				t.Fatal(err)
			}
			if providerCount != wantProviderRows || riskCount != 0 || fkEnabled != 1 || riskRequests.Load() != 0 {
				t.Fatalf("prerequisite bypass: providers=%d risk=%d FK=%d risk requests=%d", providerCount, riskCount, fkEnabled, riskRequests.Load())
			}
			if original != nil {
				stored, err := providerRepo.Get(ctx, original.Provider, original.SchemaVersion)
				if err != nil {
					t.Fatal(err)
				}
				if *stored != *original {
					t.Fatal("startup/probe rewrote deployment provider configuration")
				}
			}
		})
	}
}
