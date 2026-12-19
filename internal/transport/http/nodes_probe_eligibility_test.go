package http_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	transporthttp "clash-sub-parser/internal/transport/http"
)

type probeEligibilityFixture struct {
	id       string
	active   bool
	eligible bool
	reason   string
}

// All data are synthetic. Historical provenance, current fetch membership and
// durable classification intent are deliberately distinct in these fixtures.
func seedProbeEligibilityFixtures(t *testing.T, db *sql.DB) []probeEligibilityFixture {
	t.Helper()
	ctx := context.Background()
	fixtures := []probeEligibilityFixture{
		{"current", true, true, "eligible"},
		{"partial", true, true, "eligible"},
		{"old-fetch", true, false, "out_of_inventory"},
		{"disabled-source", true, false, "out_of_inventory"},
		{"refresh-removed", true, false, "out_of_inventory"},
		{"manual-confirmed", true, true, "eligible"},
		{"unconfirmed-orphan", true, false, "out_of_inventory"},
		{"inactive-current", false, false, "inactive"},
		{"inactive-removed", false, false, "inactive"},
		{"notice", true, false, "out_of_inventory"},
		{"proxy-override", true, true, "eligible"},
		{"notice-override", true, false, "out_of_inventory"},
		{"empty-fetch", true, false, "out_of_inventory"},
		{"disabled-notice", true, true, "eligible"},
		{"disabled-proxy-override", true, false, "out_of_inventory"},
		{"plain-proxy-not-rescue", true, false, "out_of_inventory"},
	}
	nodes := make([]domain.Node, 0, len(fixtures))
	for _, f := range fixtures {
		nodes = append(nodes, domain.Node{LogicalID: f.id, DisplayName: f.id, Protocol: domain.ProtocolSS, Server: "192.0.2.10", Port: 8388,
			Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "synthetic"}, Active: f.active})
	}
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, nodes); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const oldAt, currentAt, failedAt = "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", "2026-01-03T00:00:00Z"
	source := func(nodeID, suffix string, enabled bool, seen, kind, override, outcome string) {
		t.Helper()
		subID := nodeID + suffix
		exec(`INSERT INTO subscriptions(id,name,source_url_secret_ref,enabled,revision,created_at,updated_at) VALUES (?,?,?,?,'fixture',?,?)`, subID, subID, "secret://synthetic/"+subID, enabled, oldAt, oldAt)
		exec(`INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome) VALUES (?,?,?,?,'success')`, subID+"-old", subID, oldAt, oldAt)
		exec(`INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome) VALUES (?,?,?,?,?)`, subID+"-current", subID, currentAt, currentAt, outcome)
		fetchID := ""
		if seen != "" {
			fetchID = subID + "-" + seen
		}
		// No fetch membership is represented by absence, not a corrupt empty reference.
		if fetchID != "" {
			exec(`INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES (?,?,?)`, nodeID, subID, fetchID)
		}
		exec(`INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES (?,?,?,'synthetic',X'',?)`, subID+"-payload", subID, subID+"-current", currentAt)
		exec(`INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,raw_name,protocol,entry_kind,node_logical_id,created_at) VALUES (?,?,?,0,?,?,'ss',?,?,?)`, subID+"-entry", subID+"-payload", subID, subID+"-anchor", nodeID, kind, nodeID, currentAt)
		if override != "" {
			exec(`INSERT INTO subscription_entry_overrides(subscription_id,override_anchor,user_kind_override,override_at) VALUES (?,?,?,?)`, subID, subID+"-anchor", override, currentAt)
		}
		sqlitetest.AdoptSourceFixture(t, db, subID, subID+"-current")
	}
	source("current", "-sub", true, "current", "proxy", "", "success")
	source("partial", "-sub", true, "current", "proxy", "", "partial")
	// Failed attempts must not displace the last useful partial membership.
	exec(`INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome) VALUES ('partial-failed','partial-sub',?,?,'failed')`, failedAt, failedAt)
	exec(`UPDATE subscription_current_state SET last_attempt_fetch_id='partial-failed',last_attempt_status='failed' WHERE subscription_id='partial-sub'`)
	source("old-fetch", "-sub", true, "old", "proxy", "", "success")
	source("disabled-source", "-sub", false, "current", "proxy", "", "success")
	source("inactive-current", "-sub", true, "current", "proxy", "", "success")
	source("notice", "-sub", true, "current", "notice", "", "success")
	source("proxy-override", "-sub", true, "current", "notice", "proxy", "success")
	source("notice-override", "-sub", true, "current", "proxy", "notice", "success")
	source("empty-fetch", "-sub", true, "", "proxy", "", "success")
	source("disabled-notice", "-enabled", true, "current", "proxy", "", "success")
	source("disabled-notice", "-disabled", false, "current", "notice", "", "success")
	source("disabled-proxy-override", "-enabled", true, "current", "notice", "", "success")
	source("disabled-proxy-override", "-disabled", false, "current", "notice", "proxy", "success")
	source("plain-proxy-not-rescue", "-notice", true, "current", "notice", "", "success")
	source("plain-proxy-not-rescue", "-proxy", true, "current", "proxy", "", "success")
	for _, f := range []struct{ id, cause string }{{"refresh-removed", "refresh_removed"}, {"manual-confirmed", "manual_confirmed"}, {"inactive-removed", "refresh_removed"}} {
		exec(`INSERT INTO node_source_history(id,node_logical_id,source_identity,source_label,relation_state,cause,evidence_kind,evidence_key,created_at) VALUES (?,?,'synthetic','synthetic','verified',?,'fixture',?,?)`, f.id+"-history", f.id, f.cause, f.id, currentAt)
	}
	return fixtures
}

func eligibilityRequest(t *testing.T, router http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", domain.MustNewUUIDv7())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestNodesProbeEligibilityMatchesCanonicalAdmission(t *testing.T) {
	db := newCleanSQLiteDB(t)
	fixtures := seedProbeEligibilityFixtures(t, db)
	ctx := context.Background()
	nodes, runs := sqlite.NewNodeRepository(db), sqlite.NewProbeRunRepository(db)
	service := probe.NewService(runs, probe.WithNodeRepository(nodes))
	cfg := newTestRouterConfig(true)
	cfg.ProbeService, cfg.ProbeRunRepository = service, runs
	// Old successful evidence must not grant admission to a removed node or be
	// erased by an eligibility read. Health and eligibility are independent.
	removed, err := nodes.GetByLogicalID(ctx, "refresh-removed")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Minute)
	if err := runs.Create(ctx, &domain.ProbeRun{ID: "historical-success", IdempotencyKey: "historical-success", State: domain.ProbeRunStateSucceeded, DeadlineAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewProbeObservationRepository(db).Create(ctx, &domain.ProbeObservation{ID: "historical-baseline", ProbeRunID: "historical-success", NodeLogicalID: removed.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, LatencyMS: 17, ObservedAt: at, ConnectionRevision: &removed.ConnectionRevision}); err != nil {
		t.Fatal(err)
	}
	cfg.InventoryService = inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), nodes, sqlite.NewNodeSourceRepository(db), nil, inventory.WithProbeObservationRepository(sqlite.NewProbeObservationRepository(db)))
	router := transporthttp.NewRouter(cfg)
	rec, page := getNodesPaginated(t, router, "/api/v1/nodes?scope=all_assets&page_size=100", testAdminToken)
	if rec.Code != http.StatusOK || page.Data.Total != len(fixtures) || len(page.Data.Items) != len(fixtures) {
		t.Fatalf("asset list: %d %s", rec.Code, rec.Body.String())
	}
	var rawPage struct {
		Data struct {
			Items []map[string]json.RawMessage `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawPage); err != nil {
		t.Fatal(err)
	}
	for _, item := range rawPage.Data.Items {
		var qualification map[string]json.RawMessage
		if err := json.Unmarshal(item["probe_eligibility"], &qualification); err != nil || len(qualification) != 2 || qualification["eligible"] == nil || qualification["reason"] == nil {
			t.Fatalf("each NodeView must serialize both eligibility fields, including false: node=%s eligibility=%s err=%v", item["logical_id"], item["probe_eligibility"], err)
		}
	}
	byID := make(map[string]inventory.NodeView, len(page.Data.Items))
	for _, view := range page.Data.Items {
		byID[view.LogicalID] = view
	}
	for _, f := range fixtures {
		t.Run(f.id, func(t *testing.T) {
			want := inventory.NodeProbeEligibility{Eligible: f.eligible, Reason: f.reason}
			assertView := func(view inventory.NodeView) {
				t.Helper()
				if view.LogicalID != f.id || view.Active != f.active || view.ProbeEligibility != want {
					t.Fatalf("node=%s got eligibility=%+v active=%v want=%+v active=%v", view.LogicalID, view.ProbeEligibility, view.Active, want, f.active)
				}
			}
			assertView(byID[f.id])
			detailRec := eligibilityRequest(t, router, http.MethodGet, "/api/v1/nodes/"+f.id, "", testAdminToken)
			var detail nodeDetailResponse
			if err := json.Unmarshal(detailRec.Body.Bytes(), &detail); err != nil || detailRec.Code != http.StatusOK {
				t.Fatalf("detail: %d %s err=%v", detailRec.Code, detailRec.Body.String(), err)
			}
			assertView(detail.Data.Node)
			if f.id == "manual-confirmed" && len(detail.Data.Sources) != 0 {
				t.Fatal("manual fixture must have no sources")
			}
			if f.id == "refresh-removed" && (detail.Data.Node.HealthStatus != "healthy" || detail.Data.Node.LatencyMS == nil || *detail.Data.Node.LatencyMS != 17) {
				t.Fatalf("eligibility changed historical health: %+v", detail.Data.Node)
			}
			// Both existing update routes serialize the same enriched NodeView.
			for _, suffix := range []string{"", "/connection"} {
				patched := eligibilityRequest(t, router, http.MethodPatch, "/api/v1/nodes/"+f.id+suffix, `{"display_name":"edited synthetic node"}`, testAdminToken)
				var response nodeDetailResponse
				if err := json.Unmarshal(patched.Body.Bytes(), &response); err != nil || patched.Code != http.StatusOK {
					t.Fatalf("update %s: %d %s err=%v", suffix, patched.Code, patched.Body.String(), err)
				}
				assertView(response.Data.Node)
				if response.Data.Node.DisplayName != "edited synthetic node" {
					t.Fatalf("update did not persist: %+v", response.Data.Node)
				}
			}
			// Exercise the actual selected/baseline admission with the same real
			// repository. Do not start a runner or any external network operation.
			run, err := service.Create(ctx, probe.CreateRunCommand{ActorScope: "eligibility-test", IdempotencyKey: f.id, Target: "selected", NodeLogicalIDs: []string{f.id}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}})
			if f.eligible {
				if err != nil || run == nil {
					t.Fatalf("eligible DTO rejected by admission: run=%+v err=%v", run, err)
				}
				var planned int
				if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_run_items WHERE run_id=? AND node_logical_id=? AND kind='baseline'`, run.ID, f.id).Scan(&planned); err != nil || planned != 1 {
					t.Fatalf("baseline plan count=%d err=%v", planned, err)
				}
				if err := service.Cancel(ctx, run.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				de, ok := domain.AsDomainError(err)
				if !ok || de.Code != "invalid_probe_target" || run != nil {
					t.Fatalf("ineligible DTO admitted: run=%+v err=%v", run, err)
				}
			}
		})
	}
	rec, enabled := getNodesPaginated(t, router, "/api/v1/nodes?active_only=true&page_size=100", testAdminToken)
	wantEnabled := 0
	for _, f := range fixtures {
		if f.eligible {
			wantEnabled++
		}
	}
	if rec.Code != http.StatusOK || enabled.Data.Total != wantEnabled || len(enabled.Data.Items) != wantEnabled {
		t.Fatalf("enabled inventory differs from eligible DTOs: %d %s", rec.Code, rec.Body.String())
	}
	for _, view := range enabled.Data.Items {
		if view.ProbeEligibility != (inventory.NodeProbeEligibility{Eligible: true, Reason: "eligible"}) {
			t.Fatalf("enabled active row not eligible: %+v", view)
		}
	}
}

func TestNodesProbeEligibilityBrokenSourceReferenceFailsClosed(t *testing.T) {
	db := newCleanSQLiteDB(t)
	seedProbeEligibilityFixtures(t, db)
	if _, err := db.Exec(`INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES ('empty-fetch','empty-fetch-sub','')`); err != nil {
		t.Fatal(err)
	}
	router := setupRegressionTestRouter(t, db, nil)
	rec, failure := getNodesError(t, router, "/api/v1/nodes?page_size=100", testAdminToken)
	if rec.Code != http.StatusInternalServerError || failure.Code != "subscription_snapshot_inconsistent" {
		t.Fatalf("corrupt membership was treated as empty inventory: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"data"`) {
		t.Fatal("corrupt membership returned partial inventory")
	}
}

type eligibilityReadFailure struct{ domain.NodeRepository }

func (r eligibilityReadFailure) ListAll(context.Context, domain.NodeFilter) ([]domain.Node, error) {
	return nil, errors.New("SELECT synthetic_private_membership")
}

func TestNodesProbeEligibilityReadFailureIsExplicit(t *testing.T) {
	db := newCleanSQLiteDB(t)
	seedProbeEligibilityFixtures(t, db)
	cfg := newTestRouterConfig(true)
	cfg.InventoryService = inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), eligibilityReadFailure{sqlite.NewNodeRepository(db)}, sqlite.NewNodeSourceRepository(db), nil)
	router := transporthttp.NewRouter(cfg)
	// Current membership already comes from the enabled-scope page, so a
	// redundant ListAll must not be needed. Active is still row-specific.
	rec, page := getNodesPaginated(t, router, "/api/v1/nodes?include_summary=true&search=current", testAdminToken)
	if rec.Code != http.StatusOK || page.Data.Total != 2 || len(page.Data.Items) != 2 {
		t.Fatalf("enabled scope: status=%d total=%d rows=%d", rec.Code, page.Data.Total, len(page.Data.Items))
	}
	for _, view := range page.Data.Items {
		want := inventory.NodeProbeEligibility{Eligible: true, Reason: "eligible"}
		if view.LogicalID == "inactive-current" {
			want = inventory.NodeProbeEligibility{Reason: "inactive"}
		}
		if view.ProbeEligibility != want {
			t.Fatalf("%s: eligibility=%+v want %+v", view.LogicalID, view.ProbeEligibility, want)
		}
	}
	for _, path := range []string{"/api/v1/nodes?scope=all_assets", "/api/v1/nodes/current"} {
		rec := eligibilityRequest(t, router, http.MethodGet, path, "", testAdminToken)
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusInternalServerError || string(body["code"]) != `"node_evidence_unavailable"` || len(body) != 3 || body["data"] != nil || strings.Contains(rec.Body.String(), "synthetic_private_membership") {
			t.Fatalf("must return a safe explicit failure, not a guessed qualification: %d %s err=%v", rec.Code, rec.Body.String(), err)
		}
	}
}

func TestNodesProbeEligibilityRaceRejectsWholeSelection(t *testing.T) {
	db := newCleanSQLiteDB(t)
	fixtures := seedProbeEligibilityFixtures(t, db)
	ctx := context.Background()
	nodes, runs := sqlite.NewNodeRepository(db), sqlite.NewProbeRunRepository(db)
	cfg := newTestRouterConfig(true)
	cfg.InventoryService = inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), nodes, sqlite.NewNodeSourceRepository(db), nil)
	cfg.ProbeService, cfg.ProbeRunRepository = probe.NewService(runs, probe.WithNodeRepository(nodes)), runs
	cfg.ProbeObservationRepository = sqlite.NewProbeObservationRepository(db)
	router := transporthttp.NewRouter(cfg)
	get := func(token string) *httptest.ResponseRecorder {
		return eligibilityRequest(t, router, http.MethodGet, "/api/v1/nodes/current", "", token)
	}
	before := get(testAdminToken)
	var detail nodeDetailResponse
	if err := json.Unmarshal(before.Body.Bytes(), &detail); err != nil || before.Code != http.StatusOK || !detail.Data.Node.ProbeEligibility.Eligible {
		t.Fatalf("pre-race qualification: %d %s err=%v", before.Code, before.Body.String(), err)
	}
	// Simulate removal after GET. The old detail remains addressable and active.
	if _, err := db.ExecContext(ctx, `DELETE FROM node_sources WHERE node_logical_id='current'`); err != nil {
		t.Fatal(err)
	}
	counts := func() string {
		t.Helper()
		var runCount, itemCount, observationCount int
		for _, pair := range []struct {
			table string
			count *int
		}{{"probe_runs", &runCount}, {"probe_run_items", &itemCount}, {"probe_observations", &observationCount}} {
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+pair.table).Scan(pair.count); err != nil {
				t.Fatal(err)
			}
		}
		return fmt.Sprintf("%d/%d/%d", runCount, itemCount, observationCount)
	}
	initial := counts()
	body := `{"target":"selected","node_logical_ids":["manual-confirmed","current"],"kinds":["baseline"]}`
	rejected := eligibilityRequest(t, router, http.MethodPost, "/api/v1/probes/runs", body, testAdminToken)
	var problem map[string]json.RawMessage
	if err := json.Unmarshal(rejected.Body.Bytes(), &problem); err != nil || rejected.Code != http.StatusUnprocessableEntity || string(problem["code"]) != `"invalid_probe_target"` || len(problem) != 3 || problem["data"] != nil {
		t.Fatalf("expected flat 422 for entire selection: %d %s err=%v", rejected.Code, rejected.Body.String(), err)
	}
	if after := counts(); after != initial || after != "0/0/0" {
		t.Fatalf("rejection left a partial plan or observation: before=%s after=%s", initial, after)
	}
	after := get(testAdminToken)
	if err := json.Unmarshal(after.Body.Bytes(), &detail); err != nil || after.Code != http.StatusOK || !detail.Data.Node.Active || detail.Data.Node.ProbeEligibility != (inventory.NodeProbeEligibility{Reason: "out_of_inventory"}) {
		t.Fatalf("refreshed old detail must be disabled: %d %s err=%v", after.Code, after.Body.String(), err)
	}
	listRec, refreshed := getNodesPaginated(t, router, "/api/v1/nodes?scope=all_assets&page_size=100", testAdminToken)
	if listRec.Code != http.StatusOK || len(refreshed.Data.Items) != len(fixtures) {
		t.Fatalf("race refresh list: %d %s", listRec.Code, listRec.Body.String())
	}
	found := false
	for _, view := range refreshed.Data.Items {
		if view.LogicalID == "current" {
			found = true
			if view.ProbeEligibility != detail.Data.Node.ProbeEligibility {
				t.Fatalf("race refresh list/detail qualification differs: %+v %+v", view.ProbeEligibility, detail.Data.Node.ProbeEligibility)
			}
		}
	}
	if !found {
		t.Fatal("removed node must remain addressable in the asset list")
	}
	for _, path := range []string{"/api/v1/nodes?scope=all_assets", "/api/v1/nodes/current"} {
		if rec := eligibilityRequest(t, router, http.MethodGet, path, "", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("eligibility read bypassed authentication: %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := eligibilityRequest(t, router, http.MethodPost, "/api/v1/probes/runs", body, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("probe admission bypassed authentication: %d %s", rec.Code, rec.Body.String())
	}
}
