package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
)

func TestNodesIPRiskQueryValidationAndPagination(t *testing.T) {
	db := newCleanSQLiteDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Add(-time.Hour)
	repo := sqlite.NewNodeRepository(db)
	obsRepo := sqlite.NewProbeObservationRepository(db)
	if err := sqlite.NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: "http-risk-run", IdempotencyKey: "http-risk-run", State: domain.ProbeRunStateSucceeded, DeadlineAt: now}); err != nil {
		t.Fatal(err)
	}
	for i, score := range []string{"0", "24", "25", "64", "65", "100", "malformed"} {
		id := fmt.Sprintf("http-risk-%d", i)
		if err := repo.UpsertBatch(ctx, []domain.Node{{LogicalID: id, Protocol: domain.ProtocolSS, DisplayName: id, Server: "192.0.2.1", Port: 8388, Active: true, CreatedAt: now, UpdatedAt: now}}); err != nil {
			t.Fatal(err)
		}
		node, err := repo.GetByLogicalID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := obsRepo.Create(ctx, &domain.ProbeObservation{ID: "obs-" + id, ProbeRunID: "http-risk-run", NodeLogicalID: id, Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &node.ConnectionRevision, ObservedAt: now, RiskScore: score}); err != nil {
			t.Fatal(err)
		}
	}
	router := setupRegressionTestRouter(t, db, nil)
	for _, query := range []string{"ip_risk_score_max=-1", "ip_risk_score_max=101", "ip_risk_score_max=1.5", "ip_risk_score_max=garbage", "ip_risk_score_max=", "ip_risk_score_max=0&ip_risk_score_max=1", "ip_risk_band=critical", "ip_risk_band=", "ip_risk_band=low,garbage"} {
		rec, _ := getNodesError(t, router, "/api/v1/nodes?"+query, testAdminToken)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", query, rec.Code)
		}
	}
	for _, tc := range []struct {
		query string
		total int
		id    string
	}{
		{"ip_risk_score_max=0", 1, "http-risk-0"},
		{"ip_risk_band=low", 2, "http-risk-0"},
		{"ip_risk_band=medium", 2, "http-risk-2"},
		{"ip_risk_band=high", 2, "http-risk-4"},
		{"ip_risk_band=unknown", 1, "http-risk-6"},
		{"ip_risk_band=low,medium&ip_risk_score_max=25&page=2", 3, "http-risk-1"},
	} {
		rec, resp := getNodesPaginated(t, router, "/api/v1/nodes?scope=all_assets&active_only=true&protocol=ss&search=http-risk-&sort_by=display_name&page_size=1&"+tc.query, testAdminToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", tc.query, rec.Code, rec.Body.String())
		}
		if resp.Data.Total != tc.total || len(resp.Data.Items) != 1 || resp.Data.Items[0].LogicalID != tc.id {
			t.Errorf("%s: total=%d items=%+v", tc.query, resp.Data.Total, resp.Data.Items)
		}
	}
}

func TestNodesMultiSourceFacetAndPagination(t *testing.T) {
	db := newCleanSQLiteDB(t)
	seedPaginationRegressionNodes(t, db)
	ctx := context.Background()
	const sub = "01900000-0000-7000-8000-000000000002"
	const disabled = "01900000-0000-7000-8000-000000000003"
	const fetch = "class-second-fetch"
	const oldFetch = "class-disabled-old-fetch"
	const staleFetch = "class-second-old-fetch"
	stamp := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	if _, err := db.ExecContext(ctx, `INSERT INTO subscriptions (id,name,source_url_secret_ref,enabled,revision,created_at,updated_at) VALUES (?, 'second', 'secret://test/second', 1, 'rev', ?, ?)`, sub, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_fetches (id,subscription_id,started_at,finished_at,outcome) VALUES (?, ?, ?, ?, 'success')`, fetch, sub, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_fetches (id,subscription_id,started_at,finished_at,outcome) VALUES (?, ?, ?, ?, 'success')`, staleFetch, sub, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscriptions (id,name,source_url_secret_ref,enabled,revision,created_at,updated_at) VALUES (?, 'disabled', 'secret://test/disabled', 0, 'old-rev', ?, ?)`, disabled, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_fetches (id,subscription_id,started_at,finished_at,outcome) VALUES (?, ?, ?, ?, 'success')`, oldFetch, disabled, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id,subscription_id,last_seen_fetch_id) VALUES ('node-reg-0117', ?, ?)`, disabled, oldFetch); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id,subscription_id,last_seen_fetch_id) VALUES (?, ?, ?)`, "node-reg-0117", sub, fetch); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id,subscription_id,last_seen_fetch_id) VALUES (?, ?, ?)`, "node-reg-0115", sub, fetch); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id,subscription_id,last_seen_fetch_id) VALUES (?, ?, ?)`, "node-reg-0116", sub, fetch); err != nil {
		t.Fatal(err)
	}
	sqlitetest.AdoptSourceFixture(t, db, sub, fetch)
	if _, err := db.ExecContext(ctx, `UPDATE node_sources SET last_seen_fetch_id=? WHERE node_logical_id=? AND subscription_id=?`, staleFetch, "node-reg-0117", sub); err != nil {
		t.Fatal(err)
	}
	sqlitetest.AdoptSourceFixture(t, db, disabled, oldFetch)
	observations := sqlite.NewProbeObservationRepository(db)
	rev := int64(1)
	for i := 115; i <= 119; i++ {
		id := fmt.Sprintf("node-reg-%04d", i)
		region := "JP"
		if i%2 == 0 {
			region = "US"
		}
		if err := observations.Create(ctx, &domain.ProbeObservation{ID: "geo-" + id, ProbeRunID: "run-reg-001", NodeLogicalID: id, Kind: domain.ProbeKindGeo, Verdict: domain.VerdictAvailable, ConnectionRevision: &rev, ObservedAt: time.Now().UTC().Add(-time.Hour), Region: region}); err != nil {
			t.Fatal(err)
		}
	}
	router := setupRegressionTestRouter(t, db, nil)
	base := "/api/v1/nodes?scope=all_assets&subscription_id=sub-reg-001&subscription_id=" + sub + "&subscription_id=" + sub + "&subscription_id=" + disabled + "&protocol=ss&protocol=trojan&network_class=unknown&exit_region=JP&exit_region=US&health_status=healthy&include_summary=true&sort_by=display_name&page=2&page_size=1"
	for _, extra := range []string{"", "&risk_band=unknown"} {
		rec, result := getNodesPaginated(t, router, base+extra, testAdminToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", extra, rec.Code, rec.Body.String())
		}
		if result.Data.Total != 4 || len(result.Data.Items) != 1 || result.Data.Items[0].LogicalID != "node-reg-0116" {
			t.Errorf("%s: total=%d items=%+v", extra, result.Data.Total, result.Data.Items)
		}
		if result.Data.Summary == nil || result.Data.Summary.All != 5 || result.Data.Summary.Healthy != 4 || result.Data.Summary.Unhealthy != 1 {
			t.Errorf("%s: summary=%+v", extra, result.Data.Summary)
		}
	}
	// Default scope only admits current sources from enabled subscriptions.
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"disabled only", "subscription_id=" + disabled, nil},
		{"disabled then enabled", "subscription_id=" + disabled + "&subscription_id=" + sub, []string{"node-reg-0115", "node-reg-0116"}},
		{"enabled only", "subscription_id=" + sub, []string{"node-reg-0115", "node-reg-0116"}},
		{"other current source", "subscription_id=sub-reg-001&search=node-reg-0117", []string{"node-reg-0117"}},
	} {
		rec, result := getNodesPaginated(t, router, "/api/v1/nodes?"+tc.query+"&page_size=100", testAdminToken)
		if rec.Code != http.StatusOK || result.Data.Total != len(tc.want) || len(result.Data.Items) != len(tc.want) {
			t.Errorf("%s: status=%d total=%d items=%d want=%v", tc.name, rec.Code, result.Data.Total, len(result.Data.Items), tc.want)
			continue
		}
		want := map[string]bool{}
		for _, id := range tc.want {
			want[id] = true
		}
		for _, item := range result.Data.Items {
			if !want[item.LogicalID] {
				t.Errorf("%s: unexpected node %s", tc.name, item.LogicalID)
			}
			delete(want, item.LogicalID)
		}
		if len(want) != 0 {
			t.Errorf("%s: missing %v", tc.name, want)
		}
	}
	// Selecting only the second source exercises source membership independently
	// of the first source, while repeated IDs must not duplicate the results.
	path := "/api/v1/nodes?scope=all_assets&subscription_id=" + sub + "&subscription_id=" + sub + "&exit_region=JP&exit_region=US&sort_by=display_name&page_size=100"
	rec, result := getNodesPaginated(t, router, path, testAdminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("second source: %d %s", rec.Code, rec.Body.String())
	}
	if result.Data.Total != 3 || len(result.Data.Items) != 3 {
		t.Errorf("second source: total=%d items=%d, want 3", result.Data.Total, len(result.Data.Items))
	}
}

func TestNodesNetworkClassFilteringMatchesDisplay(t *testing.T) {
	db := newCleanSQLiteDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Add(-time.Hour)
	repo := sqlite.NewNodeRepository(db)
	observations := sqlite.NewProbeObservationRepository(db)
	if err := sqlite.NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: "class-run", IdempotencyKey: "class-run", State: domain.ProbeRunStateSucceeded, DeadlineAt: now}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, evidence, verdict, expected, reason string
		old, future, prior, missing               bool
	}{
		{"residential", `{"network_class":"residential"}`, "unknown", "residential", "", false, false, false, false},
		{"datacenter", `{"network_class":"datacenter"}`, "available", "datacenter", "", false, false, false, false},
		{"mobile_malformed_other_fields", `{"network_class":"mobile","anonymizer_traits":"invalid","risk_score":123}`, "available", "mobile", "", false, false, false, false},
		{"mobile", `{"network_class":"mobile"}`, "available", "mobile", "", false, false, false, false},
		{"business", `{"network_class":"business"}`, "available", "business", "", false, false, false, false},
		{"unknown", `{"network_class":"unknown"}`, "available", "unknown", "unknown", false, false, false, false},
		{"old", `{"network_class":"mobile"}`, "available", "unknown", "invalid_revision", true, false, false, false},
		{"future", `{"network_class":"mobile"}`, "available", "unknown", "invalid_time", false, true, false, false},
		{"failed", `{"network_class":"mobile"}`, "error", "unknown", "failed", false, false, true, false},
		{"stale", `{"network_class":"mobile"}`, "stale", "unknown", "stale", false, false, false, false},
		{"invalid", `{"network_class":"bogus"}`, "available", "unknown", "invalid_class", false, false, false, false},
		{"missing", "", "", "unknown", "missing", false, false, false, true},
	}
	for _, tc := range cases {
		id := "class-" + tc.name
		if err := repo.UpsertBatch(ctx, []domain.Node{{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, CreatedAt: now, UpdatedAt: now}}); err != nil {
			t.Fatal(err)
		}
		node, err := repo.GetByLogicalID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if tc.missing {
			continue
		}
		revision := node.ConnectionRevision
		if tc.old {
			revision--
		}
		at := now
		if tc.future {
			at = time.Now().UTC().Add(24 * time.Hour)
		}
		obs := domain.ProbeObservation{ID: "obs-" + id, ProbeRunID: "class-run", NodeLogicalID: id, Kind: domain.ProbeKindIPRisk, Verdict: domain.ProbeVerdict(tc.verdict), ConnectionRevision: &revision, ObservedAt: at, EvidenceData: tc.evidence}
		if tc.prior {
			prior := obs
			prior.ID += "-prior"
			prior.Verdict = domain.VerdictAvailable
			prior.ObservedAt = now.Add(-time.Hour)
			if err := observations.Create(ctx, &prior); err != nil {
				t.Fatal(err)
			}
		}
		if err := observations.Create(ctx, &obs); err != nil {
			t.Fatal(err)
		}
	}
	router := setupRegressionTestRouter(t, db, nil)
	for _, query := range []string{"protocol=ss&protocol=invalid", "network_class=mobile&network_class=bogus", "health_status=unknown&health_status=bogus", "exit_region=JP&exit_region=invalid", "ip_risk_band=low&ip_risk_band=bogus", "risk_status=available&risk_status=bogus", "risk_band=low&risk_band=bogus", "risk_decision=allow&risk_decision=bogus"} {
		rec, _ := getNodesError(t, router, "/api/v1/nodes?"+query, testAdminToken)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", query, rec.Code)
		}
	}
	for _, class := range []string{"residential", "datacenter", "mobile", "business", "unknown"} {
		path := "/api/v1/nodes?scope=all_assets&search=class-&network_class=" + class + "&sort_by=display_name&page_size=100"
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", class, rec.Code, rec.Body.String())
		}
		var result struct {
			Data struct {
				Total int `json:"total"`
				Items []struct {
					LogicalID          string `json:"logical_id"`
					NetworkClass       string `json:"network_class"`
					NetworkClassReason string `json:"network_class_reason"`
				} `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{}
		for _, tc := range cases {
			if tc.expected == class {
				want["class-"+tc.name] = true
			}
		}
		if result.Data.Total != len(want) || len(result.Data.Items) != len(want) {
			t.Errorf("%s: total=%d items=%d want=%d", class, result.Data.Total, len(result.Data.Items), len(want))
		}
		for _, item := range result.Data.Items {
			if !want[item.LogicalID] || item.NetworkClass != class {
				t.Errorf("%s: unexpected item %+v", class, item)
			}
			for _, tc := range cases {
				if item.LogicalID == "class-"+tc.name && item.NetworkClassReason != tc.reason {
					t.Errorf("%s: reason=%q want %q", item.LogicalID, item.NetworkClassReason, tc.reason)
				}
			}
			delete(want, item.LogicalID)
		}
		if len(want) != 0 {
			t.Errorf("%s: missing %v", class, want)
		}
	}
	rec, result := getNodesPaginated(t, router, "/api/v1/nodes?scope=all_assets&search=class-&network_class=mobile&network_class=business&page_size=100", testAdminToken)
	if rec.Code != http.StatusOK || result.Data.Total != 3 || len(result.Data.Items) != 3 {
		t.Fatalf("mobile OR business: status=%d total=%d items=%d", rec.Code, result.Data.Total, len(result.Data.Items))
	}
	want := map[string]bool{"class-mobile": true, "class-mobile_malformed_other_fields": true, "class-business": true}
	for _, item := range result.Data.Items {
		if !want[item.LogicalID] {
			t.Errorf("mobile OR business: unexpected %s", item.LogicalID)
		}
		delete(want, item.LogicalID)
	}
	if len(want) != 0 {
		t.Errorf("mobile OR business: missing %v", want)
	}
}
