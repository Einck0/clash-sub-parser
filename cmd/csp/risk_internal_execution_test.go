package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/identity"
	proberisk "clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	transporthttp "clash-sub-parser/internal/transport/http"
)

const internalRiskSecret = "controlled-credential-sentinel-84dd"

// This is an invented test-only protocol, NOT a Scamalytics response fixture.
// Registering it explicitly proves generic internal boundary behavior. The
// separate startup test exercises the default public-page adapter.
type controlledInternalRiskProvider struct{ mode string }

func (controlledInternalRiskProvider) Name() string          { return "scamalytics" }
func (controlledInternalRiskProvider) SchemaVersion() string { return "v1" }
func (controlledInternalRiskProvider) ValidateCredentials(data []byte) error {
	if string(data) != internalRiskSecret {
		return errors.New("invalid controlled credential")
	}
	return nil
}
func (p controlledInternalRiskProvider) Probe(ctx context.Context, client *http.Client, input proberisk.ProbeInput) (*proberisk.NormalizedRiskCandidate, error) {
	if input.Identity.Validate() != nil || input.Identity.IdentityDigest != identity.ComputeIdentityDigest(input.IP, "", nil) {
		return nil, errors.New("invalid controlled identity")
	}
	if p.mode == "error_with_secret" {
		return nil, fmt.Errorf("controlled raw error %s %s", string(input.Credential), input.IP)
	}
	if p.mode == "zero_http" {
		score := 40
		hash := sha256.Sum256([]byte("40"))
		return &proberisk.NormalizedRiskCandidate{Provider: p.Name(), ProviderSchemaVersion: p.SchemaVersion(), Score: &score, Status: domain.IPRiskStatusAvailable, NetworkClass: domain.NetworkClassUnknown, EvidenceDigest: "sha256:" + hex.EncodeToString(hash[:])}, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://risk-fixture.invalid/score?ip="+input.IP, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Controlled-Credential", string(input.Credential))
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if p.mode == "two_requests" || p.mode == "two_requests_one_budget" || p.mode == "swallowed_budget_error" {
		second, secondErr := client.Do(req.Clone(ctx))
		if secondErr != nil && p.mode != "swallowed_budget_error" {
			return nil, secondErr
		}
		if secondErr == nil {
			defer second.Body.Close()
			body, err = io.ReadAll(second.Body)
			if err != nil {
				return nil, err
			}
		}
	}
	score, err := strconv.Atoi(string(body))
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(body)
	candidate := &proberisk.NormalizedRiskCandidate{
		Provider: p.Name(), ProviderSchemaVersion: p.SchemaVersion(), Score: &score,
		Status: domain.IPRiskStatusAvailable, NetworkClass: domain.NetworkClassUnknown,
		EvidenceDigest: "sha256:" + hex.EncodeToString(hash[:]),
	}
	if p.mode == "summary_with_secret" {
		candidate.RawSummary = internalRiskSecret
	}
	if p.mode == "summary_with_ip" {
		candidate.RawSummary = input.IP
	}
	if p.mode == "wrong_provider" {
		candidate.Provider = "unregistered"
	}
	if p.mode == "missing_digest" {
		candidate.EvidenceDigest = ""
	}
	if p.mode == "wrong_digest" {
		candidate.EvidenceDigest = "sha256:" + strings.Repeat("0", 64)
	}
	switch p.mode {
	case "duplicate_trait":
		candidate.AnonymizerTraits = []domain.AnonymizerTrait{domain.TraitVPN, domain.TraitVPN}
	case "unknown_mixed_trait":
		candidate.AnonymizerTraits = []domain.AnonymizerTrait{domain.TraitUnknown, domain.TraitVPN}
	}
	return candidate, nil
}

func TestInternalRiskCandidateThroughStartupRunnerAndConsumers(t *testing.T) {
	_, db := setupTestLifecycleDB(t)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(path, []byte(internalRiskSecret), 0600); err != nil {
		t.Fatal(err)
	}
	settings := &domain.IPRiskProviderSettings{Provider: "scamalytics", SchemaVersion: "v1", Enabled: true,
		SecretReference: "secret://controlled/risk", MaxConcurrency: 1, RequestsPerMinute: 20,
		DailyRequestBudget: 20, PerRequestTimeout: time.Second, MaxResponseBytes: 100}
	if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, settings); err != nil {
		t.Fatal(err)
	}
	registry := proberisk.NewRegistry()
	if err := registry.Register(controlledInternalRiskProvider{mode: "two_requests"}); err != nil {
		t.Fatal(err)
	}
	var score, queries, identities, baselines, dials atomic.Int32
	var currentExit atomic.Value
	services, err := makeApplicationServices(ctx, db, appServiceOptions{probeRunnerOpts: []probe.DefaultRunnerOption{
		probe.WithIPRiskRuntime(registry, proberisk.FileCredentials{Reference: settings.SecretReference, Path: path}, sqlite.NewIPRiskRequestBudget(db)),
		probe.WithNodeDialer(func(_ context.Context, node domain.Node) (*http.Client, func() error, error) {
			if node.LogicalID != "node_aaaaaaaaaaaaaaaa" {
				return nil, nil, errors.New("wrong node client")
			}
			// Each new node session sees a different egress; both requests in it
			// must use that run's address, never a previous run's identity.
			exit := currentExit.Load().(string)
			dials.Add(1)
			return &http.Client{Transport: startupRiskRoundTripper(func(req *http.Request) (*http.Response, error) {
				var body string
				switch req.URL.Host {
				case "cp.cloudflare.com":
					if req.URL.Path != "/generate_204" {
						return nil, errors.New("unexpected baseline path")
					}
					baselines.Add(1)
					return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Request: req, Body: http.NoBody}, nil
				case "cloudflare.com":
					identities.Add(1)
					body = "ip=" + exit + "\nloc=US\n"
				case "risk-fixture.invalid":
					queries.Add(1)
					if req.URL.Query().Get("ip") != exit || req.Header.Get("X-Controlled-Credential") != internalRiskSecret {
						return nil, errors.New("controlled input lost")
					}
					body = strconv.Itoa(int(score.Load()))
				default:
					return nil, errors.New("unexpected outbound in isolated test")
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}, nil, nil
		}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer services.probeScheduler.Close()
	const nodeID = "node_aaaaaaaaaaaaaaaa"
	now := time.Now().UTC()
	node := domain.Node{LogicalID: nodeID, DisplayName: "Internal controlled node", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true,
		Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "controlled-node-password"}, CreatedAt: now, UpdatedAt: now}
	if err := services.nodeRepo.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	// Real enabled-source qualification, used by policy preview and export.
	stamp := now.Format(time.RFC3339Nano)
	sourceID, otherSource := domain.MustNewUUIDv7(), domain.MustNewUUIDv7()
	if _, err := db.ExecContext(ctx, `INSERT INTO subscriptions(id,name,source_url_secret_ref,enabled,revision,created_at,updated_at) VALUES(?,'Controlled','secret://fixture/source',1,'one',?,?)`, sourceID, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome) VALUES('risk-fetch',?,?,?,'success')`, sourceID, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES(?,?,'risk-fetch')`, nodeID, sourceID); err != nil {
		t.Fatal(err)
	}
	sqlitetest.AdoptSourceFixture(t, db, sourceID, "risk-fetch")
	stored, err := services.nodeRepo.GetByLogicalID(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: "internal-risk-admin", InventoryService: services.invService, PolicyService: services.policyService, PublicationService: services.pubService})
	read := func(path string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer internal-risk-admin")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != 200 {
			t.Fatalf("internal consumer %s: %d %s", path, response.Code, response.Body.String())
		}
		for _, secret := range []string{internalRiskSecret, "198.51.100.", "secret://controlled/risk"} {
			if strings.Contains(response.Body.String(), secret) {
				t.Fatal("transient risk input leaked into HTTP response")
			}
		}
		return response.Body.String()
	}
	type filterCase struct {
		source          string
		threshold, want int
	}
	for i, value := range []int{0, 40, 100} {
		exit := fmt.Sprintf("198.51.100.%d", 9+i)
		currentExit.Store(exit)
		score.Store(int32(value))
		run, err := services.probeService.Create(ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: fmt.Sprintf("internal-risk-%d", i), NodeLogicalIDs: []string{nodeID}, Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk}})
		if err != nil {
			t.Fatal(err)
		}
		if err := services.probeService.TriggerRun(ctx, run.ID, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		observations, err := services.probeObsRepo.ListByRun(ctx, run.ID)
		if err != nil || len(observations) != 2 {
			t.Fatalf("probe rows=%d err=%v", len(observations), err)
		}
		var obs domain.ProbeObservation
		for _, observation := range observations {
			switch observation.Kind {
			case domain.ProbeKindBaseline:
				if observation.Verdict != domain.VerdictAvailable || observation.Attempt == nil || !observation.Attempt.Executed {
					t.Fatalf("fresh baseline did not pass: %+v", observation)
				}
			case domain.ProbeKindIPRisk:
				obs = observation
			default:
				t.Fatalf("unexpected observation: %+v", observation)
			}
		}
		if obs.Verdict != domain.VerdictAvailable || obs.RiskScore != strconv.Itoa(value) || obs.Attempt == nil || !obs.Attempt.Executed || obs.ConnectionRevision == nil || *obs.ConnectionRevision != stored.ConnectionRevision {
			t.Fatalf("internal execution lost: %+v", obs)
		}
		responses, ok := obs.Attempt.Responses.([]any)
		if !ok || len(responses) != 3 {
			t.Fatalf("persisted response evidence: type=%T count=%d, want array of 3", obs.Attempt.Responses, len(responses))
		}
		risks, total, err := services.riskObsRepo.List(ctx, domain.IPRiskObservationFilter{NodeLogicalID: nodeID})
		if err != nil || total != i+1 {
			t.Fatalf("canonical count=%d err=%v", total, err)
		}
		var linked *domain.IPRiskObservation
		for j := range risks {
			if risks[j].ProbeObservationID != nil && *risks[j].ProbeObservationID == obs.ID {
				linked = &risks[j]
			}
		}
		if linked == nil || linked.Score == nil || *linked.Score != value || linked.Confidence != nil || len(linked.AnonymizerTraits) != 0 || linked.NetworkClass != domain.NetworkClassUnknown || !linked.ObservedAt.Equal(obs.ObservedAt) || linked.ObservedAt.Before(run.CreatedAt) || linked.ExitIdentityDigest != identity.ComputeIdentityDigest(exit, "", nil) || linked.EvidenceDigest != obs.EvidenceDigest || linked.ExitIdentityDigest == linked.EvidenceDigest {
			t.Fatalf("candidate linkage invalid: %+v", linked)
		}
		var listResponse struct {
			Data struct {
				Total int `json:"total"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(read("/api/v1/nodes?scope=all_assets&ip_risk_score_max="+strconv.Itoa(value))), &listResponse); err != nil || listResponse.Data.Total != 1 {
			t.Fatalf("numeric list did not consume current score: %+v %v", listResponse, err)
		}
		detail, err := services.invService.GetNodeDetail(ctx, nodeID)
		if err != nil || detail.Capabilities["ip_risk"].RiskScore != strconv.Itoa(value) || len(detail.RecentObservations) != i+1 {
			t.Fatalf("detail missed new projections: %+v %v", detail, err)
		}
		var detailResponse struct {
			Data transporthttp.NodeDetailResponse `json:"data"`
		}
		if err := json.Unmarshal([]byte(read("/api/v1/nodes/"+nodeID)), &detailResponse); err != nil || detailResponse.Data.Node.Capabilities["ip_risk"].RiskScore != strconv.Itoa(value) {
			t.Fatal("detail HTTP readback lost the current score")
		}
		cases := []filterCase{{sourceID, value, 1}, {otherSource, value, 0}}
		if value > 0 {
			cases = append(cases, filterCase{sourceID, value - 1, 0})
		}
		for _, tc := range cases {
			threshold, want := tc.threshold, tc.want
			if err := json.Unmarshal([]byte(read("/api/v1/nodes?subscription_id="+tc.source+"&ip_risk_score_max="+strconv.Itoa(threshold))), &listResponse); err != nil || listResponse.Data.Total != want {
				t.Fatalf("list source/score filter: want=%d got=%d err=%v", want, listResponse.Data.Total, err)
			}
			spec := domain.NodeFilterSpec{Conditions: []domain.FilterCondition{
				{Field: domain.FilterFieldSourceSubscriptions, Op: domain.FilterOpContains, Value: tc.source},
				{Field: domain.FilterFieldIPRiskScore, Op: domain.FilterOpLTE, Value: strconv.Itoa(threshold)},
			}}
			preview, err := services.policyService.PreviewGroup(ctx, policy.PreviewGroupCommand{Sources: []domain.MemberSource{{ID: domain.MustNewUUIDv7(), Operation: domain.OperationAdd, Kind: domain.SourceKindFilter, FilterSpec: &spec}}})
			if err != nil || preview.NodeCount != want {
				t.Fatalf("preview threshold=%d want=%d got=%+v %v", threshold, want, preview, err)
			}
			if err := services.nodeFilterRepo.SetGlobalFilter(ctx, &domain.GlobalNodeFilter{Spec: spec}); err != nil {
				t.Fatal(err)
			}
			for _, target := range []domain.CompilerTarget{domain.TargetMihomo, domain.TargetSingBox, domain.TargetSurge, domain.TargetQuantumultX} {
				facts, err := services.factsLoader.LoadConsistentFacts(ctx, "", target, time.Now().UTC())
				if err != nil {
					t.Fatal(err)
				}
				// Mihomo exports routing as well as nodes; supply a valid explicit
				// source from the same facts and a terminal route for all scores.
				groupID := domain.MustNewUUIDv7()
				memberID := nodeID
				facts.Groups = []domain.NodeGroup{{ID: groupID, Name: "Controlled Risk Route", GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true}}
				facts.GroupSources = map[string][]domain.MemberSource{groupID: {{ID: domain.MustNewUUIDv7(), GroupID: groupID, Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &memberID}}}
				facts.GroupEdges = map[string][]domain.GroupEdge{}
				facts.PolicyRules = []domain.PolicyRule{{ID: domain.MustNewUUIDv7(), RevisionID: facts.Revision.ID, TargetGroupID: groupID, Expression: "MATCH", Enabled: true}}
				strict := false
				facts.GlobalEmptyFallbackPass = &strict
				artifact, snapshot, err := services.pubService.BuildCurrentArtifact(ctx, facts, target)
				if want == 0 {
					var rejected *publication.PreflightError
					if !errors.As(err, &rejected) || rejected.Result.Allowed || artifact != nil || snapshot == nil || len(snapshot.Nodes) != 0 {
						t.Fatalf("target %s export did not enforce source/score selection: %v", target, err)
					}
					found := false
					for _, diagnostic := range rejected.Result.Diagnostics {
						found = found || diagnostic.Code == "filtered_nodes_empty"
					}
					if !found {
						t.Fatalf("target %s rejection lost filter exhaustion diagnostic", target)
					}
					if target == domain.TargetMihomo {
						pass := true
						facts.GlobalEmptyFallbackPass = &pass
						passArtifact, passSnapshot, passErr := services.pubService.BuildCurrentArtifact(ctx, facts, target)
						if passErr != nil || passArtifact == nil || passSnapshot == nil || len(passSnapshot.Nodes) != 0 || !strings.Contains(string(passArtifact.Content), "PASS") {
							t.Fatalf("explicit empty PASS must preserve empty inventory: %v", passErr)
						}
					}
				} else if err != nil || snapshot == nil || artifact == nil || len(snapshot.Nodes) != 1 || snapshot.Nodes[0].LogicalID != nodeID || len(artifact.Content) == 0 {
					t.Fatalf("target %s export did not consume accepted fresh score: %v", target, err)
				}
			}
			if err := services.nodeFilterRepo.SetGlobalFilter(ctx, &domain.GlobalNodeFilter{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if queries.Load() != 6 || identities.Load() != 3 || baselines.Load() != 3 || dials.Load() != 3 {
		t.Fatalf("not the same single node session per run: query=%d identity=%d baseline=%d dials=%d", queries.Load(), identities.Load(), baselines.Load(), dials.Load())
	}
	var minuteUsed, dayUsed int
	if err := db.QueryRowContext(ctx, "SELECT minute_used, day_used FROM ip_risk_request_counters WHERE provider='scamalytics' AND schema_version='v1'").Scan(&minuteUsed, &dayUsed); err != nil || dayUsed != 6 || minuteUsed > 6 {
		t.Fatalf("supplier requests not counted separately from identity: minute=%d day=%d err=%v", minuteUsed, dayUsed, err)
	}
}
