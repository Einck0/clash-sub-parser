package http_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

type racingReceiptFetcher struct {
	hits    atomic.Int32
	release chan struct{}
}

func (f *racingReceiptFetcher) Fetch(ctx context.Context, opts fetch.Options) (*fetch.Response, error) {
	f.hits.Add(1)
	select {
	case <-f.release:
		return (&receiptFetcher{}).Fetch(ctx, opts)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestRefreshReceiptConcurrentAdmissionAcrossIndependentConnections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "concurrent-receipts.db"))
	db, err := sqlite.OpenAndMigrate(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seed := subscription.NewService(sqlite.NewSubscriptionRepository(db), sqlite.NewAuditRepository(db))
	id := seedTestSubscription(t, seed, "Concurrent synthetic", "https://fixture.invalid/feed")
	otherDB, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer otherDB.Close()
	client := &racingReceiptFetcher{release: make(chan struct{})}
	wire := func(manager *subscription.Service, inv *inventory.Service) http.Handler {
		manager.SetReconciler(inv)
		return setupOriginalConfigRouter(t, manager, inv, false)
	}
	routers := []http.Handler{
		wire(subscription.NewService(sqlite.NewSubscriptionRepository(db), sqlite.NewAuditRepository(db)), inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), sqlite.NewNodeRepository(db), sqlite.NewNodeSourceRepository(db), client)),
		wire(subscription.NewService(sqlite.NewSubscriptionRepository(otherDB), sqlite.NewAuditRepository(otherDB)), inventory.NewService(otherDB, sqlite.NewSubscriptionRepository(otherDB), sqlite.NewSubscriptionFetchRepository(otherDB), sqlite.NewNodeRepository(otherDB), sqlite.NewNodeSourceRepository(otherDB), client)),
	}
	post := func(router http.Handler) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+id+"/refresh", nil).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Idempotency-Key", "race-key")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	done := make(chan *httptest.ResponseRecorder, 2)
	for _, router := range routers {
		go func(router http.Handler) {
			ready <- struct{}{}
			<-start
			done <- post(router)
		}(router)
	}
	<-ready
	<-ready
	close(start)
	// Neither request waits for the other to enter Fetch before competing.
	// The winner's Fetch stays blocked until the loser has observed admission.
	var loser *httptest.ResponseRecorder
	select {
	case loser = <-done:
	case <-ctx.Done():
		close(client.release)
		t.Fatal(ctx.Err())
	}
	close(client.release)
	var winner *httptest.ResponseRecorder
	select {
	case winner = <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if loser.Code != 409 {
		t.Fatalf("competing admission did not reject duplicate: %d %s", loser.Code, loser.Body)
	}
	if winner.Code != 200 || client.hits.Load() != 1 {
		t.Fatalf("concurrent duplicate fetched or failed: status=%d hits=%d body=%s", winner.Code, client.hits.Load(), winner.Body)
	}
	if replay := post(routers[0]); replay.Code != 200 || replay.Body.String() != winner.Body.String() || client.hits.Load() != 1 {
		t.Fatalf("completed race did not replay: %d hits=%d", replay.Code, client.hits.Load())
	}
	var sequence, terminalAudits, reservations, payloads int
	if err := db.QueryRow(`SELECT attempt_sequence FROM subscription_current_state WHERE subscription_id=?`, id).Scan(&sequence); err != nil || sequence != 1 {
		t.Fatalf("duplicate admission changed fence: %d %v", sequence, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='subscription.refresh'`).Scan(&terminalAudits); err != nil || terminalAudits != 1 {
		t.Fatalf("race duplicated audit: %d %v", terminalAudits, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM subscription_refresh_receipts WHERE result_json IS NOT NULL`).Scan(&reservations); err != nil || reservations != 1 {
		t.Fatalf("race duplicated terminal receipt: %d %v", reservations, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM subscription_payloads WHERE subscription_id=?`, id).Scan(&payloads); err != nil || payloads != 1 {
		t.Fatalf("race changed adopted generation count: %d %v", payloads, err)
	}
}
