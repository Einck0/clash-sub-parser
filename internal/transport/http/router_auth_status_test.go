package http_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	transporthttp "clash-sub-parser/internal/transport/http"
)

func TestAuthStatusEndpoint_OpenMode(t *testing.T) {
	testCases := []struct {
		name       string
		adminToken string
		authHeader string
	}{
		{name: "empty admin token, anonymous", adminToken: "", authHeader: ""},
		{name: "whitespace admin token, anonymous", adminToken: "   \t\n  ", authHeader: ""},
		{name: "open mode with garbage bearer token", adminToken: "", authHeader: "Bearer invalid-garbage-token"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newTestRouterConfig(true)
			cfg.AdminToken = tc.adminToken
			router := transporthttp.NewRouter(cfg)

			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected status 200 OK, got %d. Body: %s", rec.Code, rec.Body.String())
			}

			var resp testDataResponse[transporthttp.AuthStatusData]
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("failed to decode response: %v", err)
			}

			if resp.Data.Mode != transporthttp.SecurityModeOpen {
				t.Errorf("expected mode to be 'open', got %q", resp.Data.Mode)
			}
			if !resp.Data.Authenticated {
				t.Errorf("expected authenticated to be true in open mode")
			}
			if resp.Data.Subject != "admin" {
				t.Errorf("expected subject to be 'admin', got %q", resp.Data.Subject)
			}
		})
	}
}

func TestAuthStatusEndpoint_ProtectedMode_Anonymous(t *testing.T) {
	cfg := newTestRouterConfig(true)
	cfg.AdminToken = "super-secret-admin-token"
	router := transporthttp.NewRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d. Body: %s", rec.Code, rec.Body.String())
	}

	var resp testDataResponse[transporthttp.AuthStatusData]
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp.Data.Mode != transporthttp.SecurityModeProtected {
		t.Errorf("expected mode to be 'protected', got %q", resp.Data.Mode)
	}
	if resp.Data.Authenticated {
		t.Errorf("expected authenticated to be false for anonymous request in protected mode")
	}
	if resp.Data.Subject != "" {
		t.Errorf("expected subject to be empty, got %q", resp.Data.Subject)
	}
}

func TestAuthStatusEndpoint_ProtectedMode_WithBearer(t *testing.T) {
	secretToken := "my-secret-admin-pass-999"
	cfg := newTestRouterConfig(true)
	cfg.AdminToken = secretToken
	router := transporthttp.NewRouter(cfg)

	t.Run("valid_bearer", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
		req.Header.Set("Authorization", "Bearer "+secretToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rec.Code)
		}
		var resp testDataResponse[transporthttp.AuthStatusData]
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode: %v", err)
		}
		if resp.Data.Mode != transporthttp.SecurityModeProtected || !resp.Data.Authenticated || resp.Data.Subject != "admin" {
			t.Errorf("unexpected status data: %+v", resp.Data)
		}
	})

	t.Run("invalid_bearer", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
		req.Header.Set("Authorization", "Bearer wrong-password")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rec.Code)
		}
		var resp testDataResponse[transporthttp.AuthStatusData]
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode: %v", err)
		}
		if resp.Data.Authenticated {
			t.Errorf("expected authenticated to be false for invalid bearer")
		}
	})
}

func TestAuthStatusEndpoint_ProtectedMode_WithSessionCookie(t *testing.T) {
	store := transporthttp.NewMemorySessionStore(1 * time.Hour)
	info, err := store.Create("admin-session-user")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	cfg := newTestRouterConfig(true)
	cfg.AdminToken = "any-admin-token"
	cfg.SessionStore = store
	router := transporthttp.NewRouter(cfg)

	t.Run("valid_cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
		req.AddCookie(&http.Cookie{Name: transporthttp.SessionCookieName, Value: info.SessionID})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rec.Code)
		}
		var resp testDataResponse[transporthttp.AuthStatusData]
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode: %v", err)
		}
		if resp.Data.Mode != transporthttp.SecurityModeProtected || !resp.Data.Authenticated || resp.Data.Subject != "admin-session-user" {
			t.Errorf("unexpected status data: %+v", resp.Data)
		}
	})

	t.Run("invalid_cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
		req.AddCookie(&http.Cookie{Name: transporthttp.SessionCookieName, Value: "invalid-or-revoked-id"})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rec.Code)
		}
		var resp testDataResponse[transporthttp.AuthStatusData]
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode: %v", err)
		}
		if resp.Data.Authenticated {
			t.Errorf("expected authenticated to be false for invalid session cookie")
		}
	})
}

func TestAuthStatusEndpoint_CredentialPrecedenceMatchesAdministration(t *testing.T) {
	store := transporthttp.NewMemorySessionStore(time.Hour)
	info, err := store.Create("synthetic-cookie-admin")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	const adminToken = "synthetic-current-admin-token"
	testCases := []struct {
		name          string
		adminToken    string
		authHeader    string
		cookie        bool
		authenticated bool
		subject       string
	}{
		{"invalid bearer with valid cookie", adminToken, "Bearer synthetic-stale-token", true, false, ""},
		{"valid bearer with valid cookie", adminToken, "Bearer " + adminToken, true, true, "admin"},
		{"cookie only", adminToken, "", true, true, "synthetic-cookie-admin"},
		{"valid bearer only", adminToken, "Bearer " + adminToken, false, true, "admin"},
		{"invalid bearer only", adminToken, "Bearer synthetic-stale-token", false, false, ""},
		{"anonymous protected", adminToken, "", false, false, ""},
		{"open anonymous", "", "", false, true, "admin"},
		{"open ignores stale bearer and uses open access", "", "Bearer synthetic-stale-token", true, true, "admin"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newTestRouterConfig(true)
			cfg.AdminToken = tc.adminToken
			cfg.SessionStore = store
			cfg.TokenHolder = transporthttp.NewDynamicTokenHolder(transporthttp.TokenHolderConfig{
				InitialToken: tc.adminToken,
				SessionStore: store,
				HashCost:     transporthttp.MinHashCost,
			})
			router := transporthttp.NewRouter(cfg)
			request := func(method, path string) *http.Request {
				req := httptest.NewRequest(method, path, nil)
				req.Header.Set("Authorization", tc.authHeader)
				if tc.cookie {
					req.AddCookie(&http.Cookie{Name: transporthttp.SessionCookieName, Value: info.SessionID})
				}
				return req
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, request(http.MethodGet, "/api/v1/auth/status"))
			if rec.Code != http.StatusOK {
				t.Fatalf("status endpoint returned %d", rec.Code)
			}
			var status testDataResponse[transporthttp.AuthStatusData]
			if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
				t.Fatalf("decode status: %v", err)
			}
			if status.Data.Authenticated != tc.authenticated || status.Data.Subject != tc.subject {
				t.Fatalf("unexpected status: %+v", status.Data)
			}
			wantMode := transporthttp.SecurityModeProtected
			if tc.adminToken == "" {
				wantMode = transporthttp.SecurityModeOpen
			}
			if status.Data.Mode != wantMode {
				t.Fatalf("expected mode %s, got %s", wantMode, status.Data.Mode)
			}

			// Exercise the actual strict middleware, not a second credentials parser.
			admin := transporthttp.AdminAuthMiddleware(cfg)(transporthttp.CSRFMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				auth := transporthttp.GetAuthContext(r.Context())
				if auth == nil || auth.Subject != tc.subject {
					t.Errorf("unexpected admin context: %+v", auth)
				}
				w.WriteHeader(http.StatusNoContent)
			})))
			adminResult := httptest.NewRecorder()
			admin.ServeHTTP(adminResult, request(http.MethodGet, "/api/v1/synthetic-admin"))
			wantRead := http.StatusUnauthorized
			if tc.authenticated {
				wantRead = http.StatusNoContent
			}
			if adminResult.Code != wantRead {
				t.Fatalf("status authenticated=%v disagrees with admin read %d", status.Data.Authenticated, adminResult.Code)
			}

			writeResult := httptest.NewRecorder()
			admin.ServeHTTP(writeResult, request(http.MethodPost, "/api/v1/synthetic-admin"))
			wantWrite := wantRead
			if tc.adminToken != "" && tc.authenticated && tc.authHeader == "" {
				wantWrite = http.StatusForbidden // Cookie authentication still requires CSRF.
			}
			if writeResult.Code != wantWrite {
				t.Fatalf("write without CSRF: expected %d, got %d", wantWrite, writeResult.Code)
			}
			if wantWrite == http.StatusForbidden {
				withCSRF := request(http.MethodPost, "/api/v1/synthetic-admin")
				withCSRF.Header.Set("X-CSRF-Token", info.CSRFToken)
				confirmed := httptest.NewRecorder()
				admin.ServeHTTP(confirmed, withCSRF)
				if confirmed.Code != http.StatusNoContent {
					t.Fatalf("cookie with matching CSRF: expected 204, got %d", confirmed.Code)
				}
			}
		})
	}
}

func TestAuthLoginEndpoint(t *testing.T) {
	secretToken := "valid-admin-secret-key"
	store := transporthttp.NewMemorySessionStore(1 * time.Hour)

	cfg := newTestRouterConfig(true)
	cfg.AdminToken = secretToken
	cfg.SessionStore = store
	router := transporthttp.NewRouter(cfg)

	t.Run("login_open_mode", func(t *testing.T) {
		openCfg := newTestRouterConfig(true)
		openCfg.AdminToken = ""
		openRouter := transporthttp.NewRouter(openCfg)

		body := []byte(`{"token":""}`)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		openRouter.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK in open mode, got %d", rec.Code)
		}
		var resp testDataResponse[transporthttp.LoginResponseData]
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode: %v", err)
		}
		if resp.Data.Mode != transporthttp.SecurityModeOpen || !resp.Data.Authenticated {
			t.Errorf("unexpected open mode login response: %+v", resp.Data)
		}
	})

	t.Run("login_invalid_json", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader([]byte(`invalid-json`)))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 Bad Request, got %d", rec.Code)
		}
	})

	t.Run("login_invalid_token", func(t *testing.T) {
		payload, _ := json.Marshal(transporthttp.LoginRequest{Token: "wrong-pass"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(payload))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 Unauthorized for wrong token, got %d", rec.Code)
		}
	})

	t.Run("login_valid_token", func(t *testing.T) {
		payload, _ := json.Marshal(transporthttp.LoginRequest{Token: secretToken})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(payload))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for valid login, got %d. Body: %s", rec.Code, rec.Body.String())
		}

		var resp testDataResponse[transporthttp.LoginResponseData]
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode: %v", err)
		}
		if !resp.Data.Authenticated || resp.Data.Subject != "admin" {
			t.Errorf("expected authenticated=true subject=admin, got %+v", resp.Data)
		}
		if strings.Contains(rec.Body.String(), secretToken) || strings.Contains(rec.Body.String(), `"token"`) {
			t.Fatalf("login response must not echo token: %s", rec.Body.String())
		}
		if resp.Data.CSRFToken == "" {
			t.Error("expected non-empty CSRFToken in login response")
		}

		// Verify cookie was set
		cookies := rec.Result().Cookies()
		var sessionCookie *http.Cookie
		for _, c := range cookies {
			if c.Name == transporthttp.SessionCookieName {
				sessionCookie = c
				break
			}
		}
		if sessionCookie == nil {
			t.Fatal("expected csp_session cookie to be set")
		}
		if sessionCookie.Value == "" {
			t.Fatal("expected non-empty csp_session cookie value")
		}
		if !sessionCookie.HttpOnly {
			t.Error("expected HttpOnly cookie")
		}
		if sessionCookie.SameSite != http.SameSiteLaxMode {
			t.Errorf("expected SameSite=Lax, got %v", sessionCookie.SameSite)
		}
	})
}

func TestAuthLogoutEndpoint(t *testing.T) {
	store := transporthttp.NewMemorySessionStore(1 * time.Hour)
	info, err := store.Create("admin")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	cfg := newTestRouterConfig(true)
	cfg.SessionStore = store
	router := transporthttp.NewRouter(cfg)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: transporthttp.SessionCookieName, Value: info.SessionID})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for logout, got %d", rec.Code)
	}

	// Verify session was revoked in store
	if _, ok := store.Get(info.SessionID); ok {
		t.Error("expected session to be revoked in store upon logout")
	}

	// Verify clearing cookie was sent
	cookies := rec.Result().Cookies()
	var sessionCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == transporthttp.SessionCookieName {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil {
		t.Fatal("expected csp_session clearing cookie to be set")
	}
	if sessionCookie.MaxAge != -1 {
		t.Errorf("expected cookie MaxAge -1, got %d", sessionCookie.MaxAge)
	}
}
