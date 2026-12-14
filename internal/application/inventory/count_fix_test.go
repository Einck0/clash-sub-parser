package inventory_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestReconcileCountsKeepRefreshCategoriesDistinct(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	const subID, url = "sub-refresh-counts", "https://counts.invalid/feed"
	sub := createTestSub(t, subs, subID, "Dogegg Count", url, true)
	sub.Config.FilterRules = []domain.FilterRule{{Type: "include", Pattern: `^Keep`}}
	if err := subs.Update(ctx, sub); err != nil {
		t.Fatal(err)
	}

	// Different overrides sharing a source key make the incoming entry ambiguous.
	const key = "ss|192.0.2.30|8388|Keep Conflict"
	at := domain.NowUTC().Format(time.RFC3339)
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_entry_overrides
		(subscription_id, override_anchor, source_key, raw_name, user_kind_override, override_at)
		VALUES (?, 'a', ?, 'Keep Conflict', 'proxy', ?), (?, 'b', ?, 'Keep Conflict', 'notice', ?)`,
		subID, key, at, subID, key, at); err != nil {
		t.Fatal(err)
	}
	const proxy = "  - {name: Keep Proxy, type: ss, server: 192.0.2.20, port: 8388, cipher: aes-128-gcm, password: fixture}\n"
	const others = `  - {name: Keep 通知, type: ss, server: 127.0.0.1, port: 1, cipher: aes-128-gcm, password: 00000000-0000-4000-8000-000000000000}
  - {name: Drop Filtered, type: ss, server: 192.0.2.21, port: 8388, cipher: aes-128-gcm, password: fixture}
  - {name: Keep Conflict, type: ss, server: 192.0.2.30, port: 8388, cipher: aes-128-gcm, password: fixture}
  - invalid
`
	fetcher := newMockFetcher()
	svc := inventory.NewService(db, subs, fetches, nodes, sources, fetcher)
	manager := subscription.NewService(subs, sqlite.NewAuditRepository(db), subscription.WithReconciler(svc))
	check := func(label string, wantValid, parsed, valid int, rejected, filtered, notices, conflicts *int) {
		t.Helper()
		if parsed != 4+wantValid || valid != wantValid {
			t.Fatalf("%s: parsed=%d valid=%d, want %d/%d", label, parsed, valid, 4+wantValid, wantValid)
		}
		for category, count := range map[string]*int{"rejected": rejected, "filtered": filtered, "notices": notices, "conflicts": conflicts} {
			if count == nil || *count != 1 {
				t.Fatalf("%s: expected exactly one %s entry", label, category)
			}
		}
	}
	var appliedID string
	for _, tc := range []struct {
		outcome string
		extra   string
		valid   int
	}{{"partial", proxy, 1}, {"failed", "", 0}} {
		fetcher.setResponse(url, &fetch.Response{StatusCode: 200, ContentDigest: tc.outcome, Body: []byte("proxies:\n" + tc.extra + others)})
		res, err := manager.Refresh(ctx, subID, tc.outcome, domain.ActorKindAdmin)
		if (err != nil) != (tc.valid == 0) || res == nil || res.Outcome != tc.outcome || res.FetchID == "" {
			t.Fatalf("%s: refresh=%+v err=%v", tc.outcome, res, err)
		}
		if tc.valid > 0 {
			appliedID = res.FetchID
		}
		check("immediate", tc.valid, res.ParsedCount, res.ValidCount, res.ErrorCount, res.FilteredCount, res.NoticesCount, res.ConflictsCount)
		stored, err := fetches.GetByID(ctx, res.FetchID)
		if err != nil {
			t.Fatal(err)
		}
		check("stored", tc.valid, stored.NodesParsed, stored.NodesValid, stored.NodesRejected, stored.NodesFiltered, stored.NodesNotices, stored.NodesConflicts)
		got, err := subs.GetByID(ctx, subID)
		if err != nil {
			t.Fatal(err)
		}
		a, b := got.LastAttempt, got.AppliedSnapshot
		if a == nil || a.FetchID != res.FetchID || b == nil || b.FetchID != appliedID || got.SourceNodeCount != 1 {
			t.Fatalf("%s: attempt=%+v applied=%+v members=%d", tc.outcome, a, b, got.SourceNodeCount)
		}
		check("attempt", tc.valid, a.ParsedCount, a.ValidCount, a.ErrorCount, a.FilteredCount, a.NoticesCount, a.ConflictsCount)
		check("applied", 1, b.ParsedCount, b.ValidCount, b.ErrorCount, b.FilteredCount, b.NoticesCount, b.ConflictsCount)
	}

	// The last response is still the failed candidate; maintenance must report
	// its actual categories, not those of the retained generation.
	orchestrator, _, _, _ := setupTestMaintenanceOrchestrator(t, db, nil, fetcher)
	report, err := orchestrator.Run(ctx, inventory.MaintenanceConfig{
		TargetDBPath: ":memory:", Operation: inventory.OperationRefresh, ReportDir: t.TempDir(),
	})
	if err != nil || report.Refresh == nil || len(report.Refresh.Sources) != 1 {
		t.Fatalf("maintenance report unavailable: %v", err)
	}
	r := report.Refresh
	s := r.Sources[0]
	if s.Status != "failed" || s.NodesParsed != 4 || s.NodesValid != 0 || s.NodesRejected != 1 || s.NodesFiltered != 1 || s.NoticesCount != 1 || s.ConflictsCount != 1 ||
		r.TotalNodesParsed != 4 || r.TotalNodesValid != 0 || r.TotalNodesRejected != 1 || r.TotalNodesFiltered != 1 || r.TotalNotices != 1 || r.TotalConflicts != 1 {
		t.Fatalf("maintenance mixed categories: %+v", r)
	}
}
