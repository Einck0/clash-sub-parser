package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

type refreshFixture struct {
	err  error
	body string
}

func (f *refreshFixture) Fetch(context.Context, fetch.Options) (*fetch.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &fetch.Response{StatusCode: 200, Body: []byte(f.body)}, nil
}

func TestRefreshFailureEnvelopeIsBoundedAndRedacted(t *testing.T) {
	db, subscriptions, _ := setupOriginalConfigTestDB(t)
	client := &refreshFixture{}
	svc := inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), sqlite.NewNodeRepository(db), sqlite.NewNodeSourceRepository(db), client)
	subscriptions.SetReconciler(svc)
	router := setupOriginalConfigRouter(t, subscriptions, svc, false)
	const secret = "https://private.invalid/fixture-private"
	id := seedTestSubscription(t, subscriptions, "Source", secret)
	upstream := domain.NewInternalError("http_error", secret)
	upstream.Details = map[string]string{"http_status": "400", "reason_code": "fixture-private", "url": secret}
	connection := domain.NewInternalError("fetch_failed", secret)
	connection.Details = map[string]string{"reason_code": "connection_refused", "stage": secret}
	for _, tc := range []struct {
		err                error
		body, code, reason string
		status             int
	}{
		{upstream, "", "http_error", "http_error", 500},
		{connection, "", "fetch_failed", "connection_refused", 500},
		{context.DeadlineExceeded, "", "fetch_timeout", "fetch_timeout", 500},
		{nil, "", "empty_subscription_content", "empty_subscription_content", 422},
		{nil, "proxies: []", "empty_subscription", "empty_subscription", 422},
		{nil, "proxies:\n - fixture-private\n", "no_supported_nodes", "parse_failed", 422},
	} {
		client.err, client.body = tc.err, tc.body
		req := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+id+"/refresh", nil)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Idempotency-Key", domain.MustNewUUIDv7())
		req.Header.Set("X-Request-ID", domain.MustNewUUIDv7())
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var envelope transporthttp.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil || rec.Code != tc.status || envelope.Code != tc.code || envelope.RequestID == "" || envelope.RequestID != rec.Header().Get("X-Request-ID") || envelope.Details["reason_code"] != tc.reason || strings.Contains(rec.Body.String(), "private") {
			t.Fatalf("unsafe or incorrect %s envelope (HTTP %d)", tc.reason, rec.Code)
		}
		if tc.reason == "http_error" {
			if len(envelope.Details) != 2 || envelope.Details["http_status"] != float64(400) {
				t.Fatal("upstream status missing")
			}
		} else if len(envelope.Details) != 1 {
			t.Fatal("unexpected diagnostic detail")
		}
		var stored string
		if err := db.QueryRow(`SELECT redacted_error FROM subscription_fetches WHERE subscription_id=?`, id).Scan(&stored); err != nil || strings.Contains(stored, "private") {
			t.Fatalf("unsafe stored failure for %s", tc.reason)
		}
	}
}
