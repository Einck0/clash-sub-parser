package inventory_test

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

type resetBarrierFetcher struct {
	entered  chan struct{}
	release  chan struct{}
	response *fetch.Response
	calls    atomic.Int32
}

func (f *resetBarrierFetcher) Fetch(ctx context.Context, _ fetch.Options) (*fetch.Response, error) {
	f.calls.Add(1)
	close(f.entered)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.release:
		return f.response, nil
	}
}

func TestInventoryReset_FencesLateRefreshPreservesReplayAndRaw(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	const subID, url = "reset-fence-sub", "https://synthetic.invalid/reset"
	createTestSub(t, subs, subID, "Reset fence", url, true)
	body := []byte("proxies:\n  - name: Synthetic\n    type: ss\n    server: 192.0.2.10\n    port: 443\n    cipher: aes-128-gcm\n    password: synthetic-only\n")
	mock := newMockFetcher()
	mock.setResponse(url, &fetch.Response{StatusCode: 200, Body: body, ContentDigest: "reset-original-digest"})
	svc := inventory.NewService(db, subs, fetches, nodes, sources, mock)
	request := domain.RefreshRequest{Actor: domain.ActorKindAdmin, RequestID: "before-reset", KeyDigest: "reset-replay-key"}
	before, err := svc.RefreshSubscription(ctx, subID, request)
	if err != nil {
		t.Fatal(err)
	}
	var receiptBefore, originalBefore []byte
	if err := db.QueryRowContext(ctx, `SELECT result_json FROM subscription_refresh_receipts WHERE request_key=?`, request.KeyDigest).Scan(&receiptBefore); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT body_blob FROM subscription_original_configs WHERE subscription_id=?`, subID).Scan(&originalBefore); err != nil {
		t.Fatal(err)
	}
	slow := &resetBarrierFetcher{entered: make(chan struct{}), release: make(chan struct{}), response: &fetch.Response{StatusCode: 200, Body: body, ContentDigest: "must-not-commit"}}
	other := inventory.NewService(db, subs, fetches, nodes, sources, slow)
	done := make(chan error, 1)
	go func() { _, err := other.ReconcileSubscription(ctx, subID); done <- err }()
	select {
	case <-slow.entered:
	case <-ctx.Done():
		t.Fatal("refresh did not enter fetch")
	}
	if _, err := inventory.RunResetNodeInventory(ctx, db, inventory.ResetOptions{}); err != nil {
		close(slow.release)
		t.Fatal(err)
	}
	close(slow.release)
	select {
	case err := <-done:
		var de *domain.DomainError
		if !errors.As(err, &de) || de.Code != "subscription_refresh_conflict" {
			t.Fatalf("late refresh result: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("late refresh stuck")
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM nodes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("late refresh resurrected nodes: %d %v", n, err)
	}
	// Replaying the pre-reset operation must not fetch or re-adopt its content.
	replay, err := svc.RefreshSubscription(ctx, subID, request)
	if err != nil {
		t.Fatal(err)
	}
	if replay == nil || before == nil || replay.FetchID != before.FetchID || replay.Outcome != before.Outcome || replay.ContentDigest != before.ContentDigest {
		t.Fatalf("historical replay changed: before=%+v after=%+v", before, replay)
	}
	var receiptAfter, originalAfter []byte
	if err := db.QueryRowContext(ctx, `SELECT result_json FROM subscription_refresh_receipts WHERE request_key=?`, request.KeyDigest).Scan(&receiptAfter); err != nil || string(receiptBefore) != string(receiptAfter) {
		t.Fatalf("receipt was rewritten %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT body_blob FROM subscription_original_configs WHERE subscription_id=?`, subID).Scan(&originalAfter); err != nil || string(originalBefore) != string(originalAfter) {
		t.Fatalf("raw changed %v", err)
	}
	// A normal newly admitted failure may replace attempt evidence, never applied.
	mock.setError(url, domain.NewValidationError("synthetic_fetch_failed", "synthetic failure"))
	if _, err := svc.ReconcileSubscription(ctx, subID); err == nil {
		t.Fatal("expected new fetch failure")
	}
	var appliedFetch, appliedPayload sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT applied_fetch_id,applied_payload_id FROM subscription_current_state WHERE subscription_id=?`, subID).Scan(&appliedFetch, &appliedPayload); err != nil {
		t.Fatal(err)
	}
	if appliedFetch.Valid || appliedPayload.Valid {
		t.Fatal("new failed attempt readopted old raw")
	}
	listed, err := nodes.ListAll(ctx, domain.NodeFilter{})
	if err != nil || len(listed) != 0 {
		t.Fatalf("replay/failure resurrected inventory: %v %v", listed, err)
	}
}

func TestInventoryReset_SourceRepairRequiresExplicitArchiveAndDryRunDoesNotInventResult(t *testing.T) {
	if _, err := inventory.RunResetNodeInventory(context.Background(), nil, inventory.ResetOptions{RestoreSourceTokens: true}); err == nil {
		t.Fatal("implicit archive accepted")
	}
	db, subs, _, _, _ := setupTestEnv(t)
	createTestSub(t, subs, "reset-dry-sub", "Synthetic", "https://synthetic.invalid/source", true)
	report, err := inventory.RunResetNodeInventory(context.Background(), db, inventory.ResetOptions{DryRun: true, RestoreSourceTokens: true, ArchiveDBPath: "/nonexistent/synthetic-archive.db"})
	if err != nil {
		t.Fatal(err)
	}
	if report.SourceURLsRestored != nil || report.SourceTokenRepair != nil {
		t.Fatalf("dryrun invented token repair: %+v", report)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM subscription_current_state`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("dryrun wrote state %v", err)
	}
}
