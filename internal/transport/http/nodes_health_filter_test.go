package http_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	transporthttp "clash-sub-parser/internal/transport/http"
)

// Exercise real SQLite selection, application enrichment and the HTTP response.
// Expected health is explicit: reproducing the SQL in this test could hide the
// exact time precision/parse mismatch that this regression protects against.
func TestNodesHealthFilterCanonicalEvidenceParity(t *testing.T) {
	db := newCleanSQLiteDB(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 7, 12, 0, 0, 123456789, time.UTC)
	at := now.Format(time.RFC3339Nano)
	cases := []struct {
		id, verdict, stamp, health string
		revision                   any
		advanceHead                bool
	}{
		{"equal", "available", at, "healthy", int64(1), false},
		{"past-nanosecond", "available", now.Add(-time.Nanosecond).Format(time.RFC3339Nano), "healthy", int64(1), false},
		{"restricted", "restricted", at, "healthy", int64(1), false},
		{"offset", "available", "2026-11-07T18:00:00.123456789+06:00", "healthy", int64(1), false},
		{"old-no-ttl", "available", now.Add(-60 * 24 * time.Hour).Format(time.RFC3339Nano), "healthy", int64(1), false},
		{"current-error", "error", at, "unhealthy", int64(1), false},
		{"unexecuted", "available", at, "unknown", int64(1), false},
		{"future-same-second", "available", "2026-11-07T12:00:00.9Z", "unknown", int64(1), false},
		{"future-nanosecond", "available", now.Add(time.Nanosecond).Format(time.RFC3339Nano), "unknown", int64(1), false},
		{"future-error-nanosecond", "error", now.Add(time.Nanosecond).Format(time.RFC3339Nano), "unknown", int64(1), false},
		{"calendar-invalid", "available", "2026-11-31T12:00:00Z", "unknown", int64(1), false},
		{"space-invalid", "available", "2026-11-07 12:00:00Z", "unknown", int64(1), false},
		{"date-only", "available", "2026-11-07", "unknown", int64(1), false},
		{"zero-time", "available", "0001-01-01T00:00:00Z", "unknown", int64(1), false},
		{"missing-revision", "available", at, "unknown", nil, false},
		{"stale-verdict", "stale", at, "unknown", int64(1), false},
		{"tie-stale-verdict", "stale", at, "unknown", int64(1), false},
		{"head-mismatch-available", "available", at, "unknown", int64(1), true},
		{"head-mismatch-error", "error", at, "unknown", int64(1), true},
		{"head-current", "available", at, "healthy", int64(2), true},
		{"missing-baseline", "", "", "unknown", nil, false},
	}
	if _, err := db.Exec(`INSERT INTO subscriptions (id,name,source_url_secret_ref,enabled,revision,created_at,updated_at)
		VALUES ('health-sub','Synthetic health','secret://test/health',1,'rev-1',?,?)`, at, at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO subscription_fetches (id,subscription_id,started_at,finished_at,outcome)
		VALUES ('health-fetch','health-sub',?,?,'success')`, at, at); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: "health-run", IdempotencyKey: "health-run", State: domain.ProbeRunStateSucceeded, DeadlineAt: now}); err != nil {
		t.Fatal(err)
	}
	nodes := sqlite.NewNodeRepository(db)
	versions := sqlite.NewNodeConnectionVersionRepository(db)
	const insertObservation = `INSERT INTO probe_observations
		(id,probe_run_id,node_logical_id,kind,verdict,connection_revision,observed_at,latency_ms,redacted_summary)
		VALUES (?,'health-run',?,'baseline',?,?,?,25,'synthetic baseline')`
	wantByHealth := map[string][]string{"healthy": {}, "unhealthy": {}, "unknown": {}}
	wantHealth := make(map[string]string, len(cases))
	for _, tc := range cases {
		id := "health-" + tc.id
		node := domain.Node{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, CreatedAt: now, UpdatedAt: now}
		if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES (?,'health-sub','health-fetch')`, id); err != nil {
			t.Fatal(err)
		}
		wantByHealth[tc.health] = append(wantByHealth[tc.health], id)
		wantHealth[id] = tc.health
		if tc.verdict == "" {
			continue
		}
		// Latest invalid evidence must supersede an older current success.
		// The zero timestamp is older than every valid RFC3339 time, so it has
		// no predecessor. All other rows have a real older successful record.
		if tc.id != "zero-time" {
			olderAt := "2024-01-01T00:00:00Z"
			if tc.id == "tie-stale-verdict" {
				olderAt = at // Latest-by-ID must win even at the same timestamp.
			}
			if _, err := db.Exec(insertObservation, "a-"+id, id, "available", 1, olderAt); err != nil {
				t.Fatal(err)
			}
		}
		// Raw insertion is deliberate: Create formats timestamps to seconds.
		// Stored fractional/invalid legacy evidence must be classified exactly
		// as ListLatestByNodes hydrates it, without precision lost by SQLite.
		if _, err := db.Exec(insertObservation, "z-"+id, id, tc.verdict, tc.revision, tc.stamp); err != nil {
			t.Fatal(err)
		}
		if tc.id == "unexecuted" {
			if _, err := db.Exec(`UPDATE probe_observations SET evidence_data='{"attempt":{"executed":false,"category":"environment"}}' WHERE id=?`, "z-"+id); err != nil {
				t.Fatal(err)
			}
		}
		if tc.advanceHead {
			if err := versions.Save(ctx, &domain.NodeConnectionVersion{NodeLogicalID: id, ConnectionRevision: 2, EffectiveConfigJSON: `{"server":"192.0.2.2","port":8388,"credentials":{}}`, ConfigFingerprint: "synthetic-head-2", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if err := versions.SetHead(ctx, id, 2, now); err != nil {
				t.Fatal(err)
			}
			var baseRevision int64
			if err := db.QueryRow(`SELECT connection_revision FROM nodes WHERE logical_id=?`, id).Scan(&baseRevision); err != nil || baseRevision != 1 {
				t.Fatalf("fixture must keep base revision1: got %d err=%v", baseRevision, err)
			}
		}
	}
	sqlitetest.AdoptSourceFixture(t, db, "health-sub", "health-fetch")
	for _, ids := range wantByHealth {
		slices.Sort(ids)
	}
	// This unlinked healthy node matches search/protocol but must remain out
	// of the enabled-subscription scope and the subscription-specific filter.
	if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: "health-unlinked", DisplayName: "health-unlinked", Protocol: domain.ProtocolSS, Server: "192.0.2.3", Port: 8388, Active: true, CreatedAt: now, UpdatedAt: now}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(insertObservation, "unlinked-observation", "health-unlinked", "available", 1, at); err != nil {
		t.Fatal(err)
	}

	cfg := newTestRouterConfig(true)
	cfg.InventoryService = inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), nodes, sqlite.NewNodeSourceRepository(db), nil,
		inventory.WithProbeObservationRepository(sqlite.NewProbeObservationRepository(db)), inventory.WithClock(func() time.Time { return now }))
	router := transporthttp.NewRouter(cfg)
	const baseURL = "/api/v1/nodes?scope=enabled_subscriptions&subscription_id=health-sub&active_only=true&search=health-&protocol=ss&sort_by=display_name"
	checkRows := func(t *testing.T, items []inventory.NodeView) []string {
		t.Helper()
		ids := make([]string, len(items))
		for i, item := range items {
			ids[i] = item.LogicalID
			if item.HealthStatus != wantHealth[item.LogicalID] {
				t.Fatalf("%s health=%s want=%s", item.LogicalID, item.HealthStatus, wantHealth[item.LogicalID])
			}
			if strings.HasPrefix(item.LogicalID, "health-head-") && item.Server != "192.0.2.2" {
				t.Fatalf("head revision must project its own server, got %q", item.Server)
			}
			if item.LogicalID == "health-head-current" && item.ConnectionRevision != 2 {
				t.Fatalf("matching head observation must project revision2: %+v", item)
			}
			if item.LogicalID == "health-head-mismatch-available" || item.LogicalID == "health-head-mismatch-error" {
				if item.ConnectionRevision != 2 || !item.ProbeStale || item.Capabilities["baseline"].Verdict == "" {
					t.Fatalf("head mismatch must retain historical baseline on current revision2: %+v", item)
				}
			}
		}
		return ids
	}
	checkPaths := func(t *testing.T, riskQuery string, riskBands []domain.RiskBand) {
		t.Helper()
		rec, unfiltered := getNodesPaginated(t, router, baseURL+riskQuery+"&page_size=100", testAdminToken)
		if rec.Code != http.StatusOK || unfiltered.Data.Total != len(cases) || len(unfiltered.Data.Items) != len(cases) {
			t.Fatalf("unfiltered status=%d total=%d rows=%d body=%s", rec.Code, unfiltered.Data.Total, len(unfiltered.Data.Items), rec.Body.String())
		}
		checkRows(t, unfiltered.Data.Items)
		// Every synthetic baseline has latency 25, but only the current,
		// healthy ones (including restricted) expose that value in NodeView.
		for _, maxMS := range []int{0, 24, 25} {
			var want []string
			if maxMS == 25 {
				want = wantByHealth["healthy"]
			}
			rec, page := getNodesPaginated(t, router, baseURL+riskQuery+fmt.Sprintf("&latency_max_ms=%d&speed_status=unmeasured", maxMS), testAdminToken)
			if rec.Code != http.StatusOK || page.Data.Total != len(want) || !slices.Equal(checkRows(t, page.Data.Items), want) {
				t.Fatalf("latency max %d: status=%d total=%d want=%v", maxMS, rec.Code, page.Data.Total, want)
			}
			for _, item := range page.Data.Items {
				if item.LatencyMS == nil || *item.LatencyMS != 25 {
					t.Fatalf("%s: missing or incorrect baseline latency", item.LogicalID)
				}
			}
		}
		for _, status := range []string{"healthy", "unhealthy", "unknown"} {
			want := wantByHealth[status]
			var got []string
			for page := 1; page <= (len(want)+1)/2+1; page++ {
				rec, response := getNodesPaginated(t, router, baseURL+riskQuery+fmt.Sprintf("&health_status=%s&page_size=2&page=%d", status, page), testAdminToken)
				start := min((page-1)*2, len(want))
				end := min(start+2, len(want))
				if rec.Code != http.StatusOK || response.Data.Total != len(want) || response.Data.Page != page || response.Data.PageSize != 2 {
					t.Fatalf("%s page%d status=%d response=%+v body=%s", status, page, rec.Code, response.Data, rec.Body.String())
				}
				ids := checkRows(t, response.Data.Items)
				if !slices.Equal(ids, want[start:end]) {
					t.Fatalf("%s page%d ids=%v want=%v", status, page, ids, want[start:end])
				}
				got = append(got, ids...)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s accumulated=%v want=%v", status, got, want)
			}
			// The shared predicate also serves non-HTTP consumers. Verify the
			// same membership and totals for List and unpaginated ListAll.
			filter := domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, SubscriptionID: "health-sub", ActiveOnly: true, SearchText: "health-", Protocols: []domain.Protocol{domain.ProtocolSS}, HealthStatuses: []string{status}, RiskBands: riskBands, Now: &now, SortBy: "display_name", Pagination: domain.Pagination{Page: 1, PageSize: 100}}
			rows, total, err := nodes.List(ctx, filter)
			if err != nil || total != len(want) {
				t.Fatalf("List %s: total=%d err=%v", status, total, err)
			}
			all, err := nodes.ListAll(ctx, filter)
			if err != nil {
				t.Fatal(err)
			}
			for _, result := range [][]domain.Node{rows, all} {
				ids := make([]string, len(result))
				for i, node := range result {
					ids[i] = node.LogicalID
				}
				if !slices.Equal(ids, want) {
					t.Fatalf("repository %s ids=%v want=%v", status, ids, want)
				}
			}
		}
	}
	t.Run("no-policy", func(t *testing.T) { checkPaths(t, "", nil) })
	if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, &domain.IPRiskProviderSettings{Provider: "fixture", SchemaVersion: "v1", Enabled: true, SecretReference: "secret://test/health", MaxConcurrency: 1, RequestsPerMinute: 60, DailyRequestBudget: 100, PerRequestTimeout: time.Second, MaxResponseBytes: 1024}); err != nil {
		t.Fatal(err)
	}
	policy := domain.RiskPolicy{RevisionID: domain.MustNewUUIDv7(), ProviderSelection: domain.RiskProviderSelection{Mode: domain.RiskFusionSingleProvider, Providers: []domain.ProviderRef{{Provider: "fixture", SchemaVersion: "v1"}}}, MaxObservationAge: time.Hour, ScoreBands: []domain.ScoreBand{{Min: 0, Max: 100, Band: domain.RiskBandLow, Action: domain.RiskActionAllow}}, UnknownAction: domain.RiskActionReview}
	policies := sqlite.NewRiskPolicyRevisionRepository(db)
	if err := policies.Create(ctx, &domain.RiskPolicyRevision{RiskPolicy: policy, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := policies.SetActive(ctx, policy.RevisionID, true); err != nil {
		t.Fatal(err)
	}
	t.Run("active-policy-fast", func(t *testing.T) { checkPaths(t, "", nil) })
	t.Run("health-plus-risk-cte", func(t *testing.T) { checkPaths(t, "&risk_band=unknown", []domain.RiskBand{domain.RiskBandUnknown}) })
	for _, invalid := range []string{"degraded", "undetermined", "bad"} {
		rec, failure := getNodesError(t, router, baseURL+"&health_status="+invalid, testAdminToken)
		if rec.Code != http.StatusBadRequest || failure.Code != "invalid_health_status" {
			t.Fatalf("invalid health %s: %d/%s", invalid, rec.Code, failure.Code)
		}
	}
	// Reading/filtering must leave exact observation provenance intact.
	for _, tc := range cases {
		if tc.verdict == "" {
			continue
		}
		id := "health-" + tc.id
		var runID, nodeID, kind, verdict, stamp string
		if err := db.QueryRow(`SELECT probe_run_id,node_logical_id,kind,verdict,observed_at FROM probe_observations WHERE id=?`, "z-"+id).Scan(&runID, &nodeID, &kind, &verdict, &stamp); err != nil {
			t.Fatal(err)
		}
		if runID != "health-run" || nodeID != id || kind != "baseline" || verdict != tc.verdict || stamp != tc.stamp {
			t.Fatalf("evidence tuple changed for %s: %s/%s/%s/%s/%s", id, runID, nodeID, kind, verdict, stamp)
		}
		if tc.id != "zero-time" {
			var count int
			if err := db.QueryRow(`SELECT COUNT(*) FROM probe_observations WHERE node_logical_id=?`, id).Scan(&count); err != nil || count != 2 {
				t.Fatalf("%s history count=%d err=%v", id, count, err)
			}
		}
	}
}
