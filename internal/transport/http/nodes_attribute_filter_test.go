package http_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestNodeAttributeFilterValidation(t *testing.T) {
	router := setupRegressionTestRouter(t, newCleanSQLiteDB(t), nil)
	for name, values := range map[string][]string{
		"latency_max_ms": {"", "-1", "-0", "%2B1", "1.5", "1e2", "9223372036854775808", "1&latency_max_ms=2"},
		"speed_status":   {"", "unknown", "measured,unmeasured", "measured&speed_status=measured"},
	} {
		for _, value := range values {
			query := name + "=" + value
			rec, failure := getNodesError(t, router, "/api/v1/nodes?"+query, testAdminToken)
			if rec.Code != http.StatusBadRequest || failure.Code != "invalid_"+name {
				t.Errorf("%s: got %d/%s", query, rec.Code, failure.Code)
			}
		}
	}
}

func TestNodeAttributeFiltersBeforePagingAndSummary(t *testing.T) {
	db := newCleanSQLiteDB(t)
	seedPaginationRegressionNodes(t, db)
	// The 125 matching protocol rows are beyond the first unfiltered page.
	stamp := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	if _, err := db.Exec(`INSERT INTO probe_observations
		(id,probe_run_id,node_logical_id,kind,verdict,connection_revision,observed_at,latency_ms)
		SELECT 'lat-'||logical_id,'run-reg-001',logical_id,'baseline','available',1,?,
		CASE logical_id WHEN 'node-reg-0121' THEN 0 WHEN 'node-reg-0122' THEN 46 ELSE 45 END
		FROM nodes WHERE protocol='vmess'`, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO probe_observations
		(id,probe_run_id,node_logical_id,kind,verdict,connection_revision,observed_at,evidence_data)
		SELECT 'speed-'||logical_id,'run-reg-001',logical_id,'speed','available',1,?,'{"throughput":100}'
		FROM nodes WHERE protocol='vmess' AND logical_id != 'node-reg-0123'`, stamp); err != nil {
		t.Fatal(err)
	}
	nodes := sqlite.NewNodeRepository(db)
	pool := probe.NewService(sqlite.NewProbeRunRepository(db), probe.WithNodeRepository(nodes))
	router := setupRegressionTestRouter(t, db, pool)
	const query = "/api/v1/nodes?include_summary=true&active_only=true&subscription_id=sub-reg-001&protocol=vmess,ss&search=NODE-REG-&latency_max_ms=45&speed_status=measured&ip_risk_band=unknown"
	for _, tc := range []struct {
		suffix      string
		total, size int
		firstID     string
	}{
		{"&health_status=healthy&page_size=100", 122, 100, "node-reg-0124"},
		{"&page=2&page_size=100", 122, 22, "node-reg-0224"},
		{"&page=3&page_size=100", 122, 0, ""},
		{"&health_status=unknown", 0, 0, ""},
		{"&probe_state=active", 0, 0, ""},
	} {
		rec, page := getNodesPaginated(t, router, query+tc.suffix, testAdminToken)
		data := page.Data
		if rec.Code != http.StatusOK || data.Total != tc.total || len(data.Items) != tc.size || (tc.size > 0 && data.Items[0].LogicalID != tc.firstID) {
			t.Fatalf("%s: status=%d total=%d rows=%d", tc.suffix, rec.Code, data.Total, len(data.Items))
		}
		s := data.Summary
		if s == nil || s.All != 122 || s.Healthy != 122 || s.Unhealthy != 0 || s.Unknown != 0 || s.Probing == nil || *s.Probing != 0 {
			t.Fatalf("%s: summary=%+v", tc.suffix, s)
		}
	}
	for suffix, want := range map[string]int{
		"search=NODE-REG-0123&speed_status=unmeasured&latency_max_ms=45": 1,
		"search=NODE-REG-0123&subscription_id=other":                     0,
		"search=NODE-REG-0001&active_only=true":                          0,
		"search=NODE_REG_0123":                                           0,
		"search=%25":                                                     0,
		"search=Combined&speed_status=measured&latency_max_ms=45":        122,
	} {
		rec, page := getNodesPaginated(t, router, "/api/v1/nodes?"+suffix, testAdminToken)
		if rec.Code != http.StatusOK || page.Data.Total != want {
			t.Fatalf("%s: status=%d total=%d want=%d", suffix, rec.Code, page.Data.Total, want)
		}
	}

	// The activity slice and its overlapping facet must intersect the same
	// inventory predicates, regardless of page size.
	ctx := context.Background()
	maxMS := int64(45)
	filter := domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, ActiveOnly: true, LatencyMaxMS: &maxMS, SpeedStatus: domain.SpeedStatusMeasured, Pagination: domain.Pagination{Page: 1, PageSize: 1}}
	active := []string{"node-reg-0121", "node-reg-0122", "node-reg-0123", "node-reg-0124", "node-reg-0245"}
	facet, err := nodes.(domain.NodeSummaryRepository).SummarizeNodes(ctx, filter, active)
	if err != nil || facet == nil || facet.All != 122 || facet.Probing == nil || *facet.Probing != 2 {
		t.Fatalf("active facet=%+v err=%v", facet, err)
	}
	filter.LogicalIDs = active
	rows, total, err := nodes.List(ctx, filter)
	if err != nil || total != 2 || len(rows) != 1 || rows[0].LogicalID != "node-reg-0124" {
		t.Fatalf("active page: rows=%d total=%d err=%v", len(rows), total, err)
	}
	all, err := nodes.ListAll(ctx, filter)
	if err != nil || len(all) != 2 || all[1].LogicalID != "node-reg-0245" {
		t.Fatalf("all active: rows=%d err=%v", len(all), err)
	}
}

func TestNodeAttributeFiltersRejectSupersededPage(t *testing.T) {
	const base = "/api/v1/nodes?search=node-reg-0115&"
	for _, tc := range []struct {
		query, kind, verdict, code string
	}{
		{"speed_status=unmeasured", "speed", "available", "speed_evidence_changed"},
		{"latency_max_ms=45", "baseline", "error", "latency_evidence_changed"},
		{"health_status=healthy,unknown&include_summary=true", "baseline", "error", "health_evidence_changed"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			db := newCleanSQLiteDB(t)
			seedPaginationRegressionNodes(t, db)
			beforeRead := func() error {
				stamp := time.Now().UTC().Add(-time.Minute)
				_, err := db.Exec(`INSERT INTO probe_observations
					(id,probe_run_id,node_logical_id,kind,verdict,connection_revision,observed_at,evidence_data)
					VALUES (?,'run-reg-001','node-reg-0115',?,?,1,?,'{"throughput":100}')`, "new-"+tc.code, tc.kind, tc.verdict, stamp.Format(time.RFC3339Nano))
				return err
			}
			router := speedTestRouter(db, inventory.WithProbeObservationRepository(speedReadBoundary{sqlite.NewProbeObservationRepository(db), beforeRead}))
			rec, failure := getNodesError(t, router, base+tc.query, testAdminToken)
			if rec.Code != http.StatusConflict || failure.Code != tc.code {
				t.Fatalf("%s: got %d/%s", tc.query, rec.Code, failure.Code)
			}
		})
	}
}
