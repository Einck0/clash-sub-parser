package inventory_test

import (
	"context"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
)

func TestRefreshRuleDecisionsPreserveRawAnchorsAndFilterCounts(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	f := newMockFetcher()
	const url = "https://rules.invalid/feed"
	sub := createTestSub(t, subs, "rules", "Rules", url, true)
	sub.Config.RenameRules = []domain.RenameRule{
		{Pattern: `^site-(.*)$`, Replace: `pool-$1`},
		{Pattern: `[`, Replace: `-`},
	}
	sub.Config.FilterRules = []domain.FilterRule{
		{Type: "include", Pattern: `^SITE-raw`},
		{Type: "include", Pattern: `^POOL-ok`},
		{Type: "exclude", Pattern: `[skip`},
		{Type: "exclude", Pattern: `^pool-raw-deny`},
	}
	if err := subs.Update(ctx, sub); err != nil {
		t.Fatal(err)
	}
	body := `proxies:
  - {name: "site-raw[west", type: ss, server: 192.0.2.1, port: 8388, cipher: aes-128-gcm, password: fixture}
  - {name: "site-ok", type: ss, server: 192.0.2.2, port: 8388, cipher: aes-128-gcm, password: fixture}
  - {name: "site-ok[SKIP", type: ss, server: 192.0.2.3, port: 8388, cipher: aes-128-gcm, password: fixture}
  - {name: "site-raw[deny", type: ss, server: 192.0.2.4, port: 8388, cipher: aes-128-gcm, password: fixture}
  - {name: "site-none", type: ss, server: 192.0.2.5, port: 8388, cipher: aes-128-gcm, password: fixture}
`
	f.setResponse(url, &fetch.Response{StatusCode: 200, Body: []byte(body), ContentDigest: "rules"})
	svc := inventory.NewService(db, subs, fetches, nodes, sources, f)
	result, err := svc.ReconcileSubscription(ctx, sub.ID)
	if err != nil || result.NodesParsed != 5 || result.NodesValid != 2 || result.NodesFiltered == nil || *result.NodesFiltered != 3 {
		t.Fatalf("refresh=%+v err=%v", result, err)
	}
	var anchor string
	if err := db.QueryRowContext(ctx, `SELECT source_key FROM subscription_entries WHERE subscription_id=? AND ordinal=0`, sub.ID).Scan(&anchor); err != nil || !strings.HasSuffix(anchor, "|site-raw[west") {
		t.Fatalf("raw anchor lost: %v", err)
	}
	got, err := nodes.ListAll(ctx, domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, SortBy: "display_name"})
	if err != nil || len(got) != 2 || got[0].DisplayName != "pool-ok" || got[1].DisplayName != "pool-raw-west" {
		t.Fatalf("wrong admitted names: rows=%d err=%v", len(got), err)
	}
}
