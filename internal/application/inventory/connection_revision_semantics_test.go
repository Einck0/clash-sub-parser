package inventory_test

import (
	"context"
	"errors"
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

func TestUpdateNodeConnectionGuardedEditAndOmittedGuards(t *testing.T) {
	ctx := context.Background()
	db, subscriptions, fetches, nodes, sources := setupTestEnv(t)
	fetcher := newMockFetcher()
	subscriptionID := domain.MustNewUUIDv7()
	url := "https://guarded-edit.invalid/feed"
	createTestSub(t, subscriptions, subscriptionID, "Guarded edit", url, true)
	svc := inventory.NewService(db, subscriptions, fetches, nodes, sources, fetcher)
	fetcher.setResponse(url, &fetch.Response{StatusCode: 200, Body: []byte(`proxies:
  - {name: Guarded node, type: ss, server: 192.0.2.1, port: 8388, cipher: aes-128-gcm, password: same-secret}
`), ContentDigest: "guarded-edit"})
	if _, err := svc.ReconcileSubscription(ctx, subscriptionID); err != nil {
		t.Fatal(err)
	}
	initial, _, err := svc.ListNodes(ctx, domain.NodeFilter{ActiveOnly: true})
	if err != nil || len(initial) != 1 {
		t.Fatalf("initial nodes=%+v err=%v", initial, err)
	}
	id := initial[0].LogicalID
	revision := initial[0].ConnectionRevision
	name := "Renamed guarded node"
	updated, err := svc.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{
		LogicalID: id,
		Patch:     inventory.NodePatchRequest{DisplayName: &name, ExpectedConnectionRevision: &revision, ExpectedDisplayName: &initial[0].DisplayName},
	})
	if err != nil || updated == nil || updated.Node.DisplayName != name || updated.Node.ConnectionRevision != revision {
		t.Fatalf("guarded rename=%+v err=%v", updated, err)
	}
	var displayOverride string
	if err := db.QueryRowContext(ctx, `SELECT override_value_json FROM node_overrides WHERE node_logical_id=? AND field_path='display_name'`, id).Scan(&displayOverride); err != nil || displayOverride != `"Renamed guarded node"` {
		t.Fatalf("rename override=%q err=%v", displayOverride, err)
	}

	newServer := "192.0.2.2"
	updated, err = svc.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{
		LogicalID: id, Patch: inventory.NodePatchRequest{Server: &newServer},
	})
	if err != nil || updated == nil || updated.Node.Server != newServer || updated.Node.ConnectionRevision != revision+1 {
		t.Fatalf("unguarded existing caller edit=%+v err=%v", updated, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT override_value_json FROM node_overrides WHERE node_logical_id=? AND field_path='display_name'`, id).Scan(&displayOverride); err != nil || displayOverride != `"Renamed guarded node"` {
		t.Fatalf("connection edit lost rename override=%q err=%v", displayOverride, err)
	}
	memberships, err := sources.ListByNodes(ctx, []string{id})
	if err != nil || len(memberships[id]) != 1 || memberships[id][0].SubscriptionID != subscriptionID {
		t.Fatalf("connection edit changed source membership=%+v err=%v", memberships, err)
	}
}

func TestUpdateNodeConnectionRejectsStaleGuardsWithoutMutation(t *testing.T) {
	ctx := context.Background()
	db, subscriptions, fetches, nodes, sources := setupTestEnv(t)
	fetcher := newMockFetcher()
	subscriptionID := domain.MustNewUUIDv7()
	url := "https://stale-guard.invalid/feed"
	createTestSub(t, subscriptions, subscriptionID, "Stale guard", url, true)
	svc := inventory.NewService(db, subscriptions, fetches, nodes, sources, fetcher)
	fetcher.setResponse(url, &fetch.Response{StatusCode: 200, Body: []byte(`proxies:
  - {name: Original node, type: ss, server: 192.0.2.1, port: 8388, cipher: aes-128-gcm, password: same-secret}
`), ContentDigest: "stale-guard"})
	if _, err := svc.ReconcileSubscription(ctx, subscriptionID); err != nil {
		t.Fatal(err)
	}
	initial, _, err := svc.ListNodes(ctx, domain.NodeFilter{ActiveOnly: true})
	if err != nil || len(initial) != 1 {
		t.Fatalf("initial nodes=%+v err=%v", initial, err)
	}
	id := initial[0].LogicalID
	original := initial[0]
	name := "Current name"
	if _, err := svc.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{LogicalID: id, Patch: inventory.NodePatchRequest{DisplayName: &name}}); err != nil {
		t.Fatal(err)
	}
	changedServer := "192.0.2.8"
	if _, err := svc.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{LogicalID: id, Patch: inventory.NodePatchRequest{Server: &changedServer}}); err != nil {
		t.Fatal(err)
	}
	attempt := func(patch inventory.NodePatchRequest) {
		t.Helper()
		before, err := nodes.GetByLogicalID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		_, err = svc.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{LogicalID: id, Patch: patch})
		var domainErr *domain.DomainError
		if !errors.As(err, &domainErr) || domainErr.Code != "node_connection_conflict" {
			t.Fatalf("expected node_connection_conflict, got %T %v", err, err)
		}
		after, readErr := nodes.GetByLogicalID(ctx, id)
		if readErr != nil || after.Server != before.Server || after.DisplayName != before.DisplayName || after.ConnectionRevision != before.ConnectionRevision {
			t.Fatalf("stale guard mutated node: before=%+v after=%+v readErr=%v", before, after, readErr)
		}
	}
	staleRevision := original.ConnectionRevision
	server := "192.0.2.9"
	attempt(inventory.NodePatchRequest{Server: &server, ExpectedConnectionRevision: &staleRevision})
	staleName := original.DisplayName
	attempt(inventory.NodePatchRequest{Server: &server, ExpectedDisplayName: &staleName})
}
