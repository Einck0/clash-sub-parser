package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/identity"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

type startupRiskRoundTripper func(*http.Request) (*http.Response, error)

func (f startupRiskRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestApplicationPublicRiskDoesNotSkipParallelNodesAtDefaultAdmission(t *testing.T) {
	_, db := setupTestLifecycleDB(t)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	arrived, release := make(chan struct{}, 2), make(chan struct{})
	var baselines atomic.Int32
	services, err := makeApplicationServices(ctx, db, appServiceOptions{probeRunnerOpts: []probe.DefaultRunnerOption{
		probe.WithNodeScope(domain.NodeScopeAllAssets),
		probe.WithNodeDialer(func(_ context.Context, node domain.Node) (*http.Client, func() error, error) {
			ip := "198.51.100.71"
			if node.LogicalID == "node_bbbbbbbbbbbbbbbb" {
				ip = "198.51.100.72"
			}
			return &http.Client{Transport: startupRiskRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == "cp.cloudflare.com" && req.URL.Path == "/generate_204" {
					baselines.Add(1)
					return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: http.NoBody, Request: req}, nil
				}
				if req.URL.Host != "cloudflare.com" && req.URL.Host != "scamalytics.com" {
					return nil, fmt.Errorf("unexpected isolated request %s", req.URL)
				}
				body := "ip=" + ip + "\n"
				if req.URL.Host == "scamalytics.com" {
					arrived <- struct{}{}
					select {
					case <-release:
					case <-req.Context().Done():
						return nil, req.Context().Err()
					}
					body = `<h1>` + ip + ` Fraud Risk</h1><pre>` + "\n" + `"ip":"` + ip + `",` + "\n" + `"score":"0",` + "\n</pre>"
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})}, nil, nil
		}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer services.probeScheduler.Close()
	ids := []string{"node_aaaaaaaaaaaaaaaa", "node_bbbbbbbbbbbbbbbb"}
	for _, id := range ids {
		if err := services.nodeRepo.UpsertBatch(ctx, []domain.Node{{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
			t.Fatal(err)
		}
	}
	run, err := services.probeService.Create(ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "parallel-public-risk", NodeLogicalIDs: ids, Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- services.probeService.TriggerRun(ctx, run.ID, nil, nil, nil) }()
	admitted := 0
	for admitted < 2 {
		select {
		case <-arrived:
			admitted++
		case err := <-done:
			close(release)
			t.Fatalf("run ended before both selected nodes were admitted: %v", err)
		case <-ctx.Done():
			close(release)
			t.Fatal("parallel public nodes were not admitted within the run deadline")
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	observations, err := services.probeObsRepo.ListByRun(ctx, run.ID)
	if err != nil || len(observations) != 4 || baselines.Load() != 2 {
		t.Fatalf("observations=%d baseline=%d error=%v", len(observations), baselines.Load(), err)
	}
	seen := make(map[string]bool)
	for _, obs := range observations {
		key := obs.NodeLogicalID + "/" + string(obs.Kind)
		if seen[key] || obs.Verdict != domain.VerdictAvailable || obs.Attempt == nil || !obs.Attempt.Executed {
			t.Fatalf("selected node was spuriously skipped or duplicated: %+v", obs)
		}
		seen[key] = true
		switch obs.Kind {
		case domain.ProbeKindBaseline:
			if obs.RiskScore != "" {
				t.Fatal("baseline invented a risk score")
			}
		case domain.ProbeKindIPRisk:
			if obs.RiskScore != "0" {
				t.Fatalf("public risk result lost: %+v", obs)
			}
		default:
			t.Fatalf("unexpected observation: %+v", obs)
		}
	}
	for _, id := range ids {
		if !seen[id+"/baseline"] || !seen[id+"/ip_risk"] {
			t.Fatalf("node did not complete both fresh baseline and risk: %s", id)
		}
	}
}

// Use the real migrations, startup registry, service, runner, SQLite and node
// HTTP reads. Only the node transport is controlled. Do not seed the public
// provider: fresh default readiness, FK linkage and fail-closed readback matter.
func TestApplicationStartupPublicRiskAndFiveKindHTTPResults(t *testing.T) {
	_, db := setupTestLifecycleDB(t)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	const nodeID = "node_aaaaaaaaaaaaaaaa"
	var phase, dials, queries, traces, baselines atomic.Int32
	fixtureIP := func(i int32) string { return fmt.Sprintf("198.51.100.%d", 50+i) }
	page := func(i int32) string {
		score := `"score":"0",`
		if i == 1 {
			score = ""
		}
		ip := fixtureIP(i)
		return `<h1>` + ip + ` Fraud Risk</h1><div><b>IP Fraud Risk API</b><pre>` + "\n" + `"ip":"` + ip + `",` + "\n" + score + "\n...\n" + `</pre></div><table><tr><th>Datacenter</th><td>Yes</td></tr><tr><th>Anonymizing VPN</th><td>Yes</td></tr></table>`
	}
	services, err := makeApplicationServices(ctx, db, appServiceOptions{probeRunnerOpts: []probe.DefaultRunnerOption{
		probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithPlatforms([]string{"netflix", "claude"}),
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			dials.Add(1)
			i := phase.Load()
			ip := fixtureIP(i)
			return &http.Client{Transport: startupRiskRoundTripper(func(req *http.Request) (*http.Response, error) {
				status, body := http.StatusServiceUnavailable, ""
				switch req.URL.Host {
				case "cp.cloudflare.com":
					baselines.Add(1)
					status = http.StatusNoContent
				case "api.ip.sb":
					status, body = 200, `{"ip":"`+ip+`","country_code":"US"}`
				case "cloudflare.com":
					traces.Add(1)
					status, body = 200, "ip="+ip+"\nloc=US\n"
				case "scamalytics.com":
					queries.Add(1)
					if req.Method != "GET" || req.URL.Path != "/ip/"+ip || req.URL.RawQuery != "" || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" || req.Header.Get("User-Agent") != "CSP/1.0" {
						t.Error("invalid public lookup: wrong session/address or authenticated request")
					}
					status, body = 200, page(i)
					if i == 2 {
						status = 429
					} else if i == 3 {
						status = 403
					}
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})}, nil, nil
		}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer services.probeScheduler.Close()
	if err := services.nodeRepo.UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, DisplayName: "Controlled node", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
		t.Fatal(err)
	}
	router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: "public-risk-test-admin", ProbeService: services.probeService, ProbeRunRepository: services.probeRunRepo, ProbeObservationRepository: services.probeObsRepo, InventoryService: services.invService})
	read := func(path string, result any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer public-risk-test-admin")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET %s: status=%d", path, rec.Code)
		}
		for _, unsafe := range []string{"198.51.100.", "<pre>", "Fraud Risk</h1>", "vault://"} {
			if strings.Contains(rec.Body.String(), unsafe) {
				t.Fatal("private provider input/body leaked through HTTP")
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}
	providerRepo := sqlite.NewIPRiskProviderSettingsRepository(db)
	for i, wantVerdict := range []domain.ProbeVerdict{domain.VerdictAvailable, domain.VerdictUnknown, domain.VerdictRestricted, domain.VerdictRestricted} {
		phase.Store(int32(i))
		kinds := []domain.ProbeKind{domain.ProbeKindIPRisk}
		if i == 0 {
			kinds = []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo, domain.ProbeKindStreaming, domain.ProbeKindAI, domain.ProbeKindIPRisk}
		}
		// Disabled or enabled credential-adapter settings are not a public lookup gate.
		if i == 1 || i == 2 {
			old := &domain.IPRiskProviderSettings{Provider: "scamalytics", SchemaVersion: "v1", Enabled: i == 2, SecretReference: "vault://fixture/opaque", MaxConcurrency: 1, RequestsPerMinute: 1, DailyRequestBudget: 1, PerRequestTimeout: time.Second, MaxResponseBytes: 10}
			if err := providerRepo.Upsert(ctx, old); err != nil {
				t.Fatal(err)
			}
		}
		run, err := services.probeService.Create(ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: fmt.Sprintf("public-%d", i), NodeLogicalIDs: []string{nodeID}, Kinds: kinds})
		if err != nil {
			t.Fatal(err)
		}
		if err := services.probeService.TriggerRun(ctx, run.ID, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		var lifecycle struct {
			Data domain.ProbeRun `json:"data"`
		}
		read("/api/v1/probes/runs/"+run.ID, &lifecycle)
		got := lifecycle.Data
		executionKinds := domain.ProbeExecutionKinds(kinds)
		if got.State != domain.ProbeRunStateSucceeded || got.Progress == nil || got.Progress.Total != len(executionKinds) || got.Progress.Completed != len(executionKinds) || got.Progress.Skipped != 0 {
			t.Fatalf("ordinary lifecycle %+v", got)
		}
		var items struct {
			Data transporthttp.PaginatedData[domain.ProbeItem] `json:"data"`
		}
		read("/api/v1/probes/runs/"+run.ID+"/items", &items)
		if len(items.Data.Items) != len(executionKinds) {
			t.Fatal("fresh baseline or independent probe item missing")
		}
		var obs domain.ProbeObservation
		baselineItems := 0
		for _, item := range items.Data.Items {
			if item.Kind == domain.ProbeKindBaseline {
				baselineItems++
			}
			if item.State != "completed" || item.ObservationID == nil || item.Verdict == nil {
				t.Fatalf("unexecuted item %+v", item)
			}
			var exact struct {
				Data domain.ProbeObservation `json:"data"`
			}
			read("/api/v1/probes/runs/"+run.ID+"/observations/"+*item.ObservationID, &exact)
			if exact.Data.ProbeRunID != run.ID || exact.Data.Kind != item.Kind || exact.Data.NodeLogicalID != nodeID || exact.Data.Verdict != *item.Verdict {
				t.Fatal("exact readback disagrees with item")
			}
			if item.Kind == domain.ProbeKindIPRisk {
				obs = exact.Data
			}
		}
		if baselineItems != 1 || baselines.Load() != int32(i+1) {
			t.Fatalf("fresh baseline must execute exactly once, including ordinary five-kind run: items=%d calls=%d phase=%d", baselineItems, baselines.Load(), i)
		}
		wantScore := ""
		if i == 0 {
			wantScore = "0"
		}
		if obs.Verdict != wantVerdict || obs.Attempt == nil || !obs.Attempt.Executed || obs.ConnectionRevision == nil || obs.RiskScore != wantScore {
			t.Fatalf("wrong public probe: %+v", obs)
		}
		wantClass := domain.NetworkClassDatacenter
		wantTraits := []domain.AnonymizerTrait{domain.TraitVPN, domain.TraitHosting}
		if i >= 2 {
			wantClass = ""
			wantTraits = nil
			reason := "rate_limited"
			if i == 3 {
				reason = "access_restricted"
			}
			if obs.Attempt.Reason != reason {
				t.Fatalf("restriction reason=%q", obs.Attempt.Reason)
			}
		}
		risks, total, err := services.riskObsRepo.List(ctx, domain.IPRiskObservationFilter{NodeLogicalID: nodeID})
		if err != nil || total != min(i+1, 2) {
			t.Fatalf("canonical count=%d err=%v", total, err)
		}
		if i < 2 {
			var linked *domain.IPRiskObservation
			for j := range risks {
				if risks[j].ProbeObservationID != nil && *risks[j].ProbeObservationID == obs.ID {
					linked = &risks[j]
				}
			}
			hash := sha256.Sum256([]byte(page(int32(i))))
			expectedDigest := "sha256:" + hex.EncodeToString(hash[:])
			expectedIdentity := identity.ComputeIdentityDigest(fixtureIP(int32(i)), "", nil)
			if linked == nil || linked.EvidenceDigest != expectedDigest || obs.EvidenceDigest != expectedDigest || linked.ExitIdentityDigest != expectedIdentity || !linked.ObservedAt.Equal(obs.ObservedAt) || linked.NetworkClass != wantClass || !slices.Equal(linked.AnonymizerTraits, wantTraits) {
				t.Fatal("same-response canonical linkage missing")
			}
			if (i == 0 && (linked.Status != domain.IPRiskStatusAvailable || linked.Score == nil || *linked.Score != 0)) || (i == 1 && (linked.Status != domain.IPRiskStatusUnknown || linked.Score != nil)) {
				t.Fatal("score/unknown conflated")
			}
		}
		var detail struct {
			Data transporthttp.NodeDetailResponse `json:"data"`
		}
		read("/api/v1/nodes/"+nodeID, &detail)
		cap := detail.Data.Node.Capabilities["ip_risk"]
		if cap.RiskScore != wantScore || cap.NetworkClass != wantClass || !slices.Equal(cap.AnonymizerTraits, wantTraits) || cap.Stale || cap.Verdict != wantVerdict {
			t.Fatalf("current detail=%+v", cap)
		}
		var list struct {
			Data struct {
				Total int `json:"total"`
				Items []struct {
					Capabilities map[string]struct {
						NetworkClass domain.NetworkClass      `json:"network_class"`
						Traits       []domain.AnonymizerTrait `json:"anonymizer_traits"`
					} `json:"capabilities"`
				} `json:"items"`
			} `json:"data"`
		}
		band := "unknown"
		if i == 0 {
			band = "low"
		}
		read("/api/v1/nodes?scope=all_assets&ip_risk_band="+band, &list)
		if list.Data.Total != 1 || len(list.Data.Items) != 1 {
			t.Fatal("expected current risk band not selected")
		}
		current := list.Data.Items[0].Capabilities["ip_risk"]
		if current.NetworkClass != wantClass || !slices.Equal(current.Traits, wantTraits) {
			t.Fatal("list type diverged from detail")
		}
		read("/api/v1/nodes?scope=all_assets&ip_risk_score_max=0", &list)
		wantCount := 0
		if i == 0 {
			wantCount = 1
		}
		if list.Data.Total != wantCount {
			t.Fatal("old or fabricated zero score admitted")
		}
		// First run reuses its geo identity; later risk-only runs resolve their own.
		if queries.Load() != int32(i+1) || traces.Load() != int32(i) {
			t.Fatalf("queries=%d traces=%d; wanted one score lookup per run", queries.Load(), traces.Load())
		}
	}
	if dials.Load() != 4 {
		t.Fatalf("expected one node session per run; got %d", dials.Load())
	}
	public, err := providerRepo.Get(ctx, "scamalytics", "public-v1")
	if err != nil || public.SecretReference != "" {
		t.Fatal("public settings were not credential-free")
	}
	old, err := providerRepo.Get(ctx, "scamalytics", "v1")
	if err != nil || !old.Enabled || old.SecretReference != "vault://fixture/opaque" {
		t.Fatal("unrelated deployment settings overwritten")
	}
}
