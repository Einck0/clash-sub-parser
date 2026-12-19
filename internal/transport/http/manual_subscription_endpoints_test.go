package http_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func TestManualHTTPImportManagementSecurityAndSafeResponse(t *testing.T) {
	db, err := sqlite.OpenAndMigrate(context.Background(), sqlite.DefaultConfig(filepath.Join(t.TempDir(), "manual.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := sqlite.NewSubscriptionRepository(db)
	cfg := newTestRouterConfig(true)
	cfg.SubscriptionService = subscription.NewService(repo, sqlite.NewAuditRepository(db))
	cfg.InventoryService = inventory.NewService(db, repo, sqlite.NewSubscriptionFetchRepository(db), sqlite.NewNodeRepository(db), sqlite.NewNodeSourceRepository(db), nil)
	router := transporthttp.NewRouter(cfg)
	body := `{"name":"Synthetic manual","nodes":[{"name":"美国·梅萨","server":"proxy.synthetic.invalid","port":44445,"username":"synthetic-user","password":"synthetic-password"}]}`
	for _, withCookie := range []bool{false, true} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/manual", strings.NewReader(body))
		r.Header.Set("Idempotency-Key", "synthetic-key")
		if withCookie {
			r.AddCookie(&http.Cookie{Name: transporthttp.SessionCookieName, Value: testValidSessionID})
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		want := 401
		if withCookie {
			want = 403
		}
		if w.Code != want {
			t.Fatalf("security status=%d want=%d", w.Code, want)
		}
	}
	var id string
	for i := 0; i < 2; i++ {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/manual", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+testAdminToken)
		r.Header.Set("Idempotency-Key", "synthetic-key")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != 201 {
			t.Fatalf("manual import status=%d (body withheld)", w.Code)
		}
		var response struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if len(response.Data) != 3 || response.Data["source_kind"] != "manual" || response.Data["imported_count"] != float64(1) {
			t.Fatal("unexpected response fields")
		}
		got := response.Data["id"].(string)
		if i == 1 && got != id {
			t.Fatal("replay changed id")
		}
		id = got
		if strings.Contains(w.Body.String(), "synthetic-password") {
			t.Fatal("credential echoed")
		}
		if !strings.Contains(w.Result().Header.Get("Cache-Control"), "no-store") {
			t.Fatal("manual response is cacheable")
		}
	}
	for _, suffix := range []string{"/refresh", "/original-config"} {
		method := http.MethodPost
		if suffix == "/original-config" {
			method = http.MethodGet
		}
		r := httptest.NewRequest(method, "/api/v1/subscriptions/"+id+suffix, nil)
		r.Header.Set("Authorization", "Bearer "+testAdminToken)
		r.Header.Set("Idempotency-Key", "synthetic-refresh")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != 422 {
			t.Fatalf("manual remote operation status=%d", w.Code)
		}
	}
}

const manualRouteBody = `{"name":"Synthetic manual","nodes":[{"name":"美国·梅萨","server":"proxy.synthetic.invalid","port":44445,"username":"synthetic-user","password":"synthetic-password"}]}`

func manualRouteConfig(t *testing.T) (*sql.DB, transporthttp.RouterConfig) {
	t.Helper()
	db, err := sqlite.OpenAndMigrate(context.Background(), sqlite.DefaultConfig(filepath.Join(t.TempDir(), "manual-route.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	repo := sqlite.NewSubscriptionRepository(db)
	cfg := newTestRouterConfig(true)
	cfg.SubscriptionService = subscription.NewService(repo, sqlite.NewAuditRepository(db))
	cfg.InventoryService = inventory.NewService(db, repo, sqlite.NewSubscriptionFetchRepository(db), sqlite.NewNodeRepository(db), sqlite.NewNodeSourceRepository(db), nil)
	return db, cfg
}

func manualRouteRequest(router http.Handler, body, key, bearer, session, csrf, requestID string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/manual", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", key)
	r.Header.Set("X-Request-ID", requestID)
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if session != "" {
		r.AddCookie(&http.Cookie{Name: transporthttp.SessionCookieName, Value: session})
		r.Header.Set(transporthttp.CSRFHeader, csrf)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func assertManualHandlerResponse(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	response := w.Result()
	defer response.Body.Close()
	if response.StatusCode != status {
		t.Fatalf("manual handler status=%d want=%d (body withheld)", response.StatusCode, status)
	}
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("committed manual handler response must forbid storage")
	}
	for _, secret := range []string{"synthetic-user", "synthetic-password", "synthetic-principal-a", "synthetic-principal-b", "synthetic-route-key"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("manual handler response echoed sensitive input")
		}
	}
}

func manualCreatedID(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	assertManualHandlerResponse(t, w, http.StatusCreated)
	var response struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	id, ok := response.Data["id"].(string)
	if !ok || id == "" || len(response.Data) != 3 || response.Data["source_kind"] != "manual" || response.Data["imported_count"] != float64(1) {
		t.Fatal("manual result must retain exactly its three safe fields")
	}
	return id
}

func TestManualHTTPNoStoreOnValidationConflictAndInternalFailures(t *testing.T) {
	for _, scenario := range []string{"bad row", "same scope content conflict", "import storage failure", "service unavailable", "client subject field"} {
		t.Run(scenario, func(t *testing.T) {
			db, cfg := manualRouteConfig(t)
			body, status := manualRouteBody, http.StatusInternalServerError
			switch scenario {
			case "bad row":
				body = strings.Replace(body, `"port":44445`, `"port":0`, 1)
				status = http.StatusUnprocessableEntity
			case "same scope content conflict":
				manualCreatedID(t, manualRouteRequest(transporthttp.NewRouter(cfg), body, "synthetic-route-key", testAdminToken, "", "", "synthetic-first"))
				body = strings.Replace(body, "Synthetic manual", "Synthetic changed", 1)
				status = http.StatusConflict
			case "import storage failure":
				if _, err := db.Exec(`CREATE TRIGGER fail_manual_route BEFORE INSERT ON subscription_entries BEGIN SELECT RAISE(ABORT,'synthetic write failure'); END`); err != nil {
					t.Fatal(err)
				}
			case "service unavailable":
				cfg.InventoryService = nil
			case "client subject field":
				body = strings.Replace(body, `{"name":`, `{"actor_subject":"synthetic-principal-a","name":`, 1)
				status = http.StatusUnprocessableEntity
			}
			w := manualRouteRequest(transporthttp.NewRouter(cfg), body, "synthetic-route-key", testAdminToken, "", "", "synthetic-outcome")
			assertManualHandlerResponse(t, w, status)
			want := 0
			if scenario == "same scope content conflict" {
				want = 1
			}
			for _, table := range []string{"subscriptions", "subscription_manual_receipts", "audit_events"} {
				var count int
				if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != want {
					t.Fatalf("rejected handler outcome changed %s count: got=%d want=%d", table, count, want)
				}
			}
		})
	}
}

func TestManualHTTPReplayIsScopedToVerifiedSubjectNotSession(t *testing.T) {
	db, cfg := manualRouteConfig(t)
	sessions := map[string]*transporthttp.SessionInfo{
		"synthetic-session-a":  {Subject: "synthetic-principal-a", CSRFToken: "synthetic-csrf-a"},
		"synthetic-session-a2": {Subject: "synthetic-principal-a", CSRFToken: "synthetic-csrf-a2"},
		"synthetic-session-b":  {Subject: "synthetic-principal-b", CSRFToken: "synthetic-csrf-b"},
		"synthetic-blank":      {Subject: "   ", CSRFToken: "synthetic-csrf-blank"},
	}
	cfg.SessionValidator = func(id string) (*transporthttp.SessionInfo, bool) { s, ok := sessions[id]; return s, ok }
	router := transporthttp.NewRouter(cfg)
	request := func(session, body, key, requestID string) *httptest.ResponseRecorder {
		return manualRouteRequest(router, body, key, "", session, sessions[session].CSRFToken, requestID)
	}
	const key = "synthetic-route-key"
	first := manualCreatedID(t, request("synthetic-session-a", manualRouteBody, key, "synthetic-a-first"))
	second := manualCreatedID(t, request("synthetic-session-b", manualRouteBody, key, "synthetic-b-first"))
	if first == second {
		t.Fatal("distinct verified subjects must not replay another subject's creation")
	}
	if manualCreatedID(t, request("synthetic-session-a2", manualRouteBody, key, "synthetic-a-new-session")) != first || manualCreatedID(t, request("synthetic-session-b", manualRouteBody, key, "synthetic-b-new-request")) != second {
		t.Fatal("same subject must replay its original ID across sessions/request IDs")
	}
	changed := strings.Replace(manualRouteBody, "Synthetic manual", "Synthetic changed", 1)
	const otherKey = "synthetic-independent-key"
	third := manualCreatedID(t, request("synthetic-session-a", manualRouteBody, otherKey, "synthetic-a-other"))
	fourth := manualCreatedID(t, request("synthetic-session-b", changed, otherKey, "synthetic-b-other"))
	if third == fourth {
		t.Fatal("distinct subjects with different content must create independent results")
	}
	assertManualHandlerResponse(t, request("synthetic-session-a2", changed, otherKey, "synthetic-a-conflict"), http.StatusConflict)
	if manualCreatedID(t, request("synthetic-session-b", changed, otherKey, "synthetic-b-replay")) != fourth {
		t.Fatal("conflict from another subject must not change a successful receipt")
	}
	assertManualHandlerResponse(t, request("synthetic-blank", manualRouteBody, key, "synthetic-blank-request"), http.StatusForbidden)
	for _, table := range []string{"subscriptions", "subscription_manual_receipts", "audit_events"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 4 {
			t.Fatalf("subject-scoped creations/replays changed %s count: got=%d", table, count)
		}
	}
	var successfulAudits int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='subscription.manual.create' AND result='success'`).Scan(&successfulAudits); err != nil || successfulAudits != 4 {
		t.Fatal("each scoped creation must record exactly one successful manual-create audit")
	}
}

func TestManualHTTPBuiltinAdminReplaysAcrossAuthenticationMethods(t *testing.T) {
	db, cfg := manualRouteConfig(t)
	const key = "synthetic-route-key"
	id := manualCreatedID(t, manualRouteRequest(transporthttp.NewRouter(cfg), manualRouteBody, key, testAdminToken, "", "", "synthetic-bearer"))
	cookieID := manualCreatedID(t, manualRouteRequest(transporthttp.NewRouter(cfg), manualRouteBody, key, "", testValidSessionID, testValidCSRFToken, "synthetic-cookie"))
	cfg.AdminToken = "synthetic-rotated-admin-token"
	rotatedID := manualCreatedID(t, manualRouteRequest(transporthttp.NewRouter(cfg), manualRouteBody, key, cfg.AdminToken, "", "", "synthetic-rotated-bearer"))
	cfg.AdminToken = ""
	cfg.TokenHolder = nil
	openID := manualCreatedID(t, manualRouteRequest(transporthttp.NewRouter(cfg), manualRouteBody, key, "synthetic-stale-bearer", "", "", "synthetic-open"))
	if cookieID != id || rotatedID != id || openID != id {
		t.Fatal("verified built-in admin must retain one replay scope across authentication methods")
	}
	for _, table := range []string{"subscriptions", "subscription_manual_receipts", "audit_events"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("built-in admin replays changed %s count", table)
		}
	}
	var successfulAudits int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='subscription.manual.create' AND result='success'`).Scan(&successfulAudits); err != nil || successfulAudits != 1 {
		t.Fatal("built-in admin replays must not add manual-create audits")
	}
}
