package inventory_test

import (
	"context"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestAddressChangeRetainsGenerationUntilUsableCommit(t *testing.T) {
	ctx := context.Background()
	db, subs, svc, client := setupOriginalTestDB(t)
	manager := subscription.NewService(subs, sqlite.NewAuditRepository(db), subscription.WithReconciler(svc))
	a := createOrigSub(t, subs, domain.MustNewUUIDv7(), "A", "https://old.invalid/feed")
	b := createOrigSub(t, subs, domain.MustNewUUIDv7(), "B", "https://other.invalid/feed")
	seed := func(sub *domain.Subscription, body string) string {
		t.Helper()
		client.setResponse(sub.SourceURLSecretRef, &fetch.Response{StatusCode: 200, Body: []byte(body), ContentDigest: sub.ID})
		got, err := svc.ReconcileSubscription(ctx, sub.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.FetchID
	}
	first := seed(a, clashYAMLSub1WithTwoNodes)
	other := seed(b, clashYAMLSharedNode)
	type generation struct{ payload, fetch, revision, at, links string }
	read := func() generation {
		t.Helper()
		var g generation
		err := db.QueryRow(`SELECT c.applied_payload_id,c.applied_fetch_id,c.source_revision,c.applied_at,
 (SELECT group_concat(link) FROM (SELECT node_logical_id||':'||last_seen_fetch_id AS link FROM node_sources WHERE subscription_id=? ORDER BY node_logical_id))
 FROM subscription_current_state c JOIN subscription_payloads p ON p.id=c.applied_payload_id AND p.fetch_id=c.applied_fetch_id WHERE c.subscription_id=?`, a.ID, a.ID).Scan(&g.payload, &g.fetch, &g.revision, &g.at, &g.links)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	prior := read()
	if prior.fetch != first || strings.Count(prior.links, first) != 2 {
		t.Fatal("invalid seed")
	}
	retained := func(reason string) {
		t.Helper()
		if read() != prior {
			t.Fatal("applied generation changed")
		}
		view, err := manager.Get(ctx, subscription.GetSubscriptionQuery{ID: a.ID})
		if err != nil || view.AppliedSnapshot == nil || view.AppliedSnapshot.FetchID != first || view.NodeCount != 2 || view.SourceNodeCount != 2 || view.LastAttempt == nil || view.LastAttempt.ReasonCode != reason {
			t.Fatalf("readback after %s: %v", reason, err)
		}
	}
	reject := func(reason string) {
		t.Helper()
		res, err := svc.ReconcileSubscription(ctx, a.ID)
		if err == nil || res == nil || res.Outcome != domain.FetchOutcomeFailed || res.NodesValid != 0 {
			t.Fatalf("expected rejection %s", reason)
		}
		retained(reason)
	}
	client.setError(a.SourceURLSecretRef, context.DeadlineExceeded)
	reject("fetch_timeout")
	next := "https://new.invalid/feed"
	edit, err := manager.Update(ctx, subscription.UpdateSubscriptionCommand{ID: a.ID, Revision: a.Revision, SourceURLSecretRef: &next, ActorKind: domain.ActorKindAdmin})
	if err != nil || edit.NodeCount != 2 || edit.Revision == a.Revision {
		t.Fatalf("update: %v", err)
	}
	retained("fetch_timeout")
	plan, err := sqlite.InspectSubscriptionCompaction(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := sqlite.VerifySubscriptionCompaction(ctx, db, plan)
	if err != nil || !verified.Verified {
		t.Fatalf("retained generation failed integrity verification: %+v %v", verified, err)
	}
	if _, err := svc.GetOriginalConfig(ctx, a.ID); err == nil {
		t.Fatal("old raw exposed after address change")
	}
	client.setError(next, domain.NewInternalError("fetch_failed", "sensitive upstream error"))
	reject("network_error")
	for _, tc := range []struct {
		status       int
		body, reason string
	}{
		{400, "private response", "http_error"}, {200, "", "empty_subscription_content"}, {200, "proxies: []", "empty_subscription"}, {200, "proxies:\n - invalid\n", "parse_failed"},
	} {
		client.setResponse(next, &fetch.Response{StatusCode: tc.status, Body: []byte(tc.body)})
		reject(tc.reason)
	}
	current, err := subs.GetByID(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	current.Config.FilterRules = []domain.FilterRule{{Type: "include", Pattern: "^unmatched$"}}
	if err := subs.Update(ctx, current); err != nil {
		t.Fatal(err)
	}
	client.setResponse(next, &fetch.Response{StatusCode: 200, Body: []byte(clashYAMLPartialRejected), ContentDigest: "partial"})
	reject("filtered_all")
	latest, err := subs.GetByID(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	attempt := latest.LastAttempt
	if attempt.ErrorCount == nil || *attempt.ErrorCount != 1 || attempt.FilteredCount == nil || *attempt.FilteredCount != 1 {
		t.Fatal("filter and rejection counts conflated")
	}
	if n, err := sqlite.PurgeOrphanNodesDB(ctx, db); err != nil || n != 0 {
		t.Fatalf("premature orphan cleanup: %d %v", n, err)
	}
	current.Config.FilterRules = nil
	if err := subs.Update(ctx, current); err != nil {
		t.Fatal(err)
	}
	// Simulate a second edit with an outstanding B request. A late failure
	// must not claim the new configuration's attempt slot.
	third := "https://third.invalid/feed"
	client.onFetch = func(url string) {
		if url != next {
			t.Fatal("request used wrong address")
		}
		current.SourceURLSecretRef, current.Revision = third, domain.MustNewUUIDv7()
		if err := subs.Update(ctx, current); err != nil {
			t.Fatal(err)
		}
	}
	client.setError(next, context.DeadlineExceeded)
	stale, staleErr := svc.ReconcileSubscription(ctx, a.ID)
	client.onFetch = nil
	if de, ok := domain.AsDomainError(staleErr); !ok || de.Code != "subscription_refresh_conflict" || stale != nil {
		t.Fatal("stale failed attempt was accepted")
	}
	retained("filtered_all")
	client.setResponse(third, &fetch.Response{StatusCode: 200, Body: []byte(clashYAMLPartialRejected), ContentDigest: "third"})
	if err := subs.Delete(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	// Restore B's shared membership using a separate subscription; do not
	// conflate explicit deletion with pruning A's shared edge.
	b = createOrigSub(t, subs, domain.MustNewUUIDv7(), "Other", "https://second.invalid/feed")
	other = seed(b, clashYAMLSharedNode)
	retained("filtered_all")
	// Abort the candidate after generation replacement has started: no partial commit.
	if _, err := db.Exec(`CREATE TRIGGER reject_candidate BEFORE INSERT ON subscription_entries BEGIN SELECT RAISE(ABORT,'reject candidate'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReconcileSubscription(ctx, a.ID); err == nil || !strings.Contains(err.Error(), "reject candidate") {
		t.Fatalf("expected rollback: %v", err)
	}
	retained("filtered_all")
	if _, err := db.Exec(`DROP TRIGGER reject_candidate`); err != nil {
		t.Fatal(err)
	}
	replacement, err := svc.ReconcileSubscription(ctx, a.ID)
	if err != nil || replacement.Outcome != domain.FetchOutcomePartial || replacement.NodesValid != 1 {
		t.Fatalf("replace: %v", err)
	}
	after := read()
	if after.payload == prior.payload || after.fetch != replacement.FetchID || after.revision != current.Revision || strings.Contains(after.links, first) || !strings.Contains(after.links, after.fetch) {
		t.Fatal("replacement did not swap membership")
	}
	raw, err := svc.GetOriginalConfig(ctx, a.ID)
	if err != nil || raw.FetchID != after.fetch || string(raw.Body) != clashYAMLPartialRejected {
		t.Fatalf("raw not replaced: %v", err)
	}
	if err := subs.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var residual int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM node_sources WHERE subscription_id=?) + (SELECT count(*) FROM subscription_current_state WHERE subscription_id=?) + (SELECT count(*) FROM subscription_payloads WHERE subscription_id=?)`, a.ID, a.ID, a.ID).Scan(&residual); err != nil || residual != 0 {
		t.Fatalf("deleted source retained current rows: %d %v", residual, err)
	}
	if n, err := sqlite.PurgeOrphanNodesDB(ctx, db); err != nil || n != 2 {
		t.Fatalf("explicit purge of old and new exclusive nodes: %d %v", n, err)
	}
	shared, err := subs.GetByID(ctx, b.ID)
	if err != nil || shared.NodeCount != 1 || shared.AppliedSnapshot == nil || shared.AppliedSnapshot.FetchID != other {
		t.Fatalf("shared node lost: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&residual); err != nil || residual != 0 {
		t.Fatalf("dangling references: %d %v", residual, err)
	}
}
