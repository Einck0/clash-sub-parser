package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

type receiptFetcher struct {
	hits atomic.Int32
	fail bool
}

func (f *receiptFetcher) Fetch(context.Context, fetch.Options) (*fetch.Response, error) {
	f.hits.Add(1)
	if f.fail {
		e := domain.NewInternalError("http_error", "fixture provider failed")
		e.Details = map[string]string{"http_status": "400"}
		return nil, e
	}
	return &fetch.Response{StatusCode: 200, ContentDigest: "synthetic", Body: []byte("proxies:\n - {name: Synthetic, type: ss, server: 192.0.2.3, port: 8388, cipher: aes-128-gcm, password: fixture}\n")}, nil
}

func TestRefreshReceiptSurvivesReassemblyPruningAndReplaysFailure(t *testing.T) {
	db, manager, _ := setupOriginalConfigTestDB(t)
	client := &receiptFetcher{}
	wire := func() http.Handler {
		inv := inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), sqlite.NewNodeRepository(db), sqlite.NewNodeSourceRepository(db), client)
		manager = subscription.NewService(sqlite.NewSubscriptionRepository(db), sqlite.NewAuditRepository(db))
		manager.SetReconciler(inv)
		return setupOriginalConfigRouter(t, manager, inv, false)
	}
	router := wire()
	id := seedTestSubscription(t, manager, "Synthetic", "https://fixture.invalid/feed")
	other := seedTestSubscription(t, manager, "Other", "https://fixture.invalid/other")
	post := func(target, key string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+target+"/refresh", nil)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("X-Request-ID", domain.MustNewUUIDv7())
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	var initial transporthttp.SuccessResponse[map[string]any]
	first := post(id, "synthetic-one")
	if first.Code != http.StatusOK || json.Unmarshal(first.Body.Bytes(), &initial) != nil {
		t.Fatalf("first refresh: %d %s", first.Code, first.Body)
	}
	// A second generation evicts the first fetch slot; replay must not depend on it.
	if rec := post(id, "synthetic-two"); rec.Code != 200 {
		t.Fatalf("replacement: %d", rec.Code)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM subscription_fetches WHERE id=?`, initial.Data["fetch_id"]).Scan(&n); err != nil || n != 0 {
		t.Fatalf("old slot not pruned: n=%d %v", n, err)
	}
	router = wire()
	again := post(id, "synthetic-one")
	if again.Code != 200 || again.Body.String() != first.Body.String() || client.hits.Load() != 2 {
		t.Fatalf("replay changed result or fetched again: status=%d hits=%d", again.Code, client.hits.Load())
	}
	if rec := post(other, "synthetic-one"); rec.Code != 409 || client.hits.Load() != 2 {
		t.Fatal("same key different target must conflict")
	}
	client.fail = true
	failed := post(id, "synthetic-failure")
	if failed.Code != 500 {
		t.Fatalf("failed: %d", failed.Code)
	}
	// The next failure rotates the failed-attempt slot as well. The original
	// failure receipt must retain its safe error envelope after that pruning.
	if rec := post(id, "synthetic-next-failure"); rec.Code != 500 {
		t.Fatalf("replacement failure: %d", rec.Code)
	}
	client.fail = false
	router = wire()
	failedReplay := post(id, "synthetic-failure")
	var a, b transporthttp.ErrorResponse
	if json.Unmarshal(failed.Body.Bytes(), &a) != nil || json.Unmarshal(failedReplay.Body.Bytes(), &b) != nil || failedReplay.Code != 500 || b.Code != a.Code || b.Details["reason_code"] != a.Details["reason_code"] || b.Details["http_status"] != float64(400) || b.RequestID == a.RequestID || client.hits.Load() != 4 {
		t.Fatal("saved failure was retried or lost safe diagnostics")
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='subscription.refresh'`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("duplicate audit: n=%d %v", n, err)
	}
	var appliedBefore, attemptBefore string
	if err := db.QueryRow(`SELECT applied_fetch_id,last_attempt_fetch_id FROM subscription_current_state WHERE subscription_id=?`, id).Scan(&appliedBefore, &attemptBefore); err != nil {
		t.Fatal(err)
	}
	// A transaction that cannot commit its audit must not adopt a generation.
	if _, err := db.Exec(`CREATE TRIGGER fail_refresh_audit BEFORE INSERT ON audit_events WHEN NEW.action='subscription.refresh' BEGIN SELECT RAISE(ABORT,'synthetic audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	rollback := post(id, "synthetic-rollback")
	if rollback.Code != 500 || client.hits.Load() != 5 {
		t.Fatal("audit failure did not abort refresh")
	}
	client.fail = true
	failedRollback := post(id, "synthetic-failure-rollback")
	if failedRollback.Code != 500 || client.hits.Load() != 6 {
		t.Fatal("audit failure did not abort failure-slot persistence")
	}
	client.fail = false
	if _, err := db.Exec(`DROP TRIGGER fail_refresh_audit`); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"synthetic-rollback", "synthetic-failure-rollback"} {
		replayUnknown := post(id, key)
		if replayUnknown.Code != 409 || client.hits.Load() != 6 {
			t.Fatal("unconfirmed outcome reissued network request")
		}
	}
	var appliedAfter, attemptAfter, result string
	if err := db.QueryRow(`SELECT applied_fetch_id,last_attempt_fetch_id,last_attempt_status FROM subscription_current_state WHERE subscription_id=?`, id).Scan(&appliedAfter, &attemptAfter, &result); err != nil || result != "failed" || appliedAfter != appliedBefore || attemptAfter != attemptBefore {
		t.Fatalf("audit failure committed generation or attempt: applied=%q attempt=%q status=%q err=%v", appliedAfter, attemptAfter, result, err)
	}
}

func TestRefreshRollbackWithAvailableAuditDoesNotClaimTerminalFailure(t *testing.T) {
	db, manager, _ := setupOriginalConfigTestDB(t)
	client := &receiptFetcher{}
	inv := inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), sqlite.NewNodeRepository(db), sqlite.NewNodeSourceRepository(db), client)
	manager.SetReconciler(inv)
	id := seedTestSubscription(t, manager, "Synthetic", "https://fixture.invalid/feed")
	router := setupOriginalConfigRouter(t, manager, inv, false)
	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+id+"/refresh", nil)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Idempotency-Key", "rollback-with-working-audit")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// Fail the business write, NOT audit_events. This distinguishes a rolled
	// back unknown result from a committed provider-failure result.
	if _, err := db.Exec(`CREATE TRIGGER fail_payload BEFORE INSERT ON subscription_payloads BEGIN SELECT RAISE(ABORT,'synthetic payload failure'); END`); err != nil {
		t.Fatal(err)
	}
	if rec := post(); rec.Code != 500 || client.hits.Load() != 1 {
		t.Fatalf("injected payload rollback: status=%d hits=%d", rec.Code, client.hits.Load())
	}
	if _, err := db.Exec(`DROP TRIGGER fail_payload`); err != nil {
		t.Fatal(err)
	}
	if rec := post(); rec.Code != 409 || client.hits.Load() != 1 {
		t.Fatalf("unknown result retried: status=%d hits=%d", rec.Code, client.hits.Load())
	}
	var terminalAudits, requestAudits, unknowns, payloads, fetches int
	for _, check := range []struct {
		query string
		out   *int
		want  int
	}{
		{`SELECT count(*) FROM audit_events WHERE action='subscription.refresh'`, &terminalAudits, 0},
		{`SELECT count(*) FROM audit_events WHERE action='subscription.refresh.request_failed'`, &requestAudits, 0},
		{`SELECT count(*) FROM subscription_refresh_receipts WHERE result_json IS NULL`, &unknowns, 1},
		{`SELECT count(*) FROM subscription_payloads`, &payloads, 0},
		{`SELECT count(*) FROM subscription_fetches`, &fetches, 0},
	} {
		if err := db.QueryRow(check.query).Scan(check.out); err != nil || *check.out != check.want {
			t.Fatalf("rollback/audit boundary: got=%d want=%d err=%v", *check.out, check.want, err)
		}
	}
	// Repeated corrupt-receipt reads likewise cannot invent terminal audits.
	if _, err := db.Exec(`UPDATE subscription_refresh_receipts SET result_json='{'`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if rec := post(); rec.Code != 500 || client.hits.Load() != 1 {
			t.Fatalf("corrupt receipt retried: status=%d hits=%d", rec.Code, client.hits.Load())
		}
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action LIKE 'subscription.refresh%'`).Scan(&terminalAudits); err != nil || terminalAudits != 0 {
		t.Fatalf("unknown/corrupt result invented terminal audit: %d %v", terminalAudits, err)
	}
}

type interruptedReceiptFetcher struct {
	hits    atomic.Int32
	entered chan struct{}
}

func (f *interruptedReceiptFetcher) Fetch(ctx context.Context, _ fetch.Options) (*fetch.Response, error) {
	if f.hits.Add(1) != 1 {
		return nil, domain.NewInternalError("unexpected_refetch", "unexpected fixture fetch")
	}
	close(f.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRefreshPendingReceiptSurvivesServiceReassemblyAndCancellation(t *testing.T) {
	db, seedManager, _ := setupOriginalConfigTestDB(t)
	id := seedTestSubscription(t, seedManager, "Synthetic", "https://fixture.invalid/feed")
	client := &interruptedReceiptFetcher{entered: make(chan struct{})}
	wire := func() http.Handler {
		manager := subscription.NewService(sqlite.NewSubscriptionRepository(db), sqlite.NewAuditRepository(db))
		inv := inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), sqlite.NewNodeRepository(db), sqlite.NewNodeSourceRepository(db), client)
		manager.SetReconciler(inv)
		return setupOriginalConfigRouter(t, manager, inv, false)
	}
	post := func(ctx context.Context, router http.Handler) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+id+"/refresh", nil).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Idempotency-Key", "pending-synthetic")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan *httptest.ResponseRecorder, 1)
	firstRouter := wire()
	go func() { done <- post(ctx, firstRouter) }()
	select {
	case <-client.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// A separate manager has no in-memory busy map from the first request.
	restartedRouter := wire()
	if rec := post(ctx, restartedRouter); rec.Code != 409 || client.hits.Load() != 1 {
		t.Fatalf("pending replay started new work: status=%d hits=%d", rec.Code, client.hits.Load())
	}
	cancel()
	select {
	case rec := <-done:
		if rec.Code == 200 {
			t.Fatal("canceled unconfirmed attempt became a success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled refresh did not exit")
	}
	if rec := post(context.Background(), wire()); rec.Code != 409 || client.hits.Load() != 1 {
		t.Fatalf("canceled unconfirmed attempt was retried: status=%d hits=%d", rec.Code, client.hits.Load())
	}
}
