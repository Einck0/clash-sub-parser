package inventory_test

import (
	"context"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
)

func TestReconcileConnectionRevisionTracksSemanticConnectionChanges(t *testing.T) {
	ctx := context.Background()
	db, subscriptions, fetches, nodes, sources := setupTestEnv(t)
	fetcher := newMockFetcher()
	subscriptionID := domain.MustNewUUIDv7()
	url := "https://revision-semantics.invalid/feed"
	createTestSub(t, subscriptions, subscriptionID, "Revision semantics", url, true)
	svc := inventory.NewService(db, subscriptions, fetches, nodes, sources, fetcher)

	const initial = `proxies:
  - {name: Stable node, type: ss, server: EXAMPLE.com, port: 8388, cipher: aes-128-gcm, password: same-secret}
`
	fetcher.setResponse(url, &fetch.Response{StatusCode: 200, Body: []byte(initial), ContentDigest: "revision-semantic-1"})
	if _, err := svc.ReconcileSubscription(ctx, subscriptionID); err != nil {
		t.Fatal(err)
	}
	first, _, err := svc.ListNodes(ctx, domain.NodeFilter{ActiveOnly: true})
	if err != nil || len(first) != 1 || first[0].ConnectionRevision != 1 {
		t.Fatalf("initial node=%+v err=%v; want one node at revision 1", first, err)
	}
	logicalID := first[0].LogicalID

	const equivalent = `proxies:
  - {name: Stable node, type: ss, server: example.COM, port: 8388, cipher: aes-128-gcm, password: same-secret}
`
	fetcher.setResponse(url, &fetch.Response{StatusCode: 200, Body: []byte(equivalent), ContentDigest: "revision-semantic-2"})
	if _, err := svc.ReconcileSubscription(ctx, subscriptionID); err != nil {
		t.Fatal(err)
	}
	unchanged, err := nodes.GetByLogicalID(ctx, logicalID)
	if err != nil || unchanged == nil || unchanged.ConnectionRevision != 1 {
		t.Fatalf("semantically equivalent refresh changed connection revision: node=%+v err=%v", unchanged, err)
	}

	const changed = `proxies:
  - {name: Stable node, type: ss, server: example.COM, port: 8388, cipher: aes-128-gcm, password: changed-secret}
`
	fetcher.setResponse(url, &fetch.Response{StatusCode: 200, Body: []byte(changed), ContentDigest: "revision-semantic-3"})
	if _, err := svc.ReconcileSubscription(ctx, subscriptionID); err != nil {
		t.Fatal(err)
	}
	updated, err := nodes.GetByLogicalID(ctx, logicalID)
	if err != nil || updated == nil || updated.ConnectionRevision != 2 || updated.Credentials.Password != "changed-secret" {
		t.Fatalf("real credential change did not advance connection revision: node=%+v err=%v", updated, err)
	}
}
