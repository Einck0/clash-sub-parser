package inventory_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

const routeTestYAML = "proxies:\n  - {name: Route, type: ss, server: node.example, port: 8388, cipher: aes-128-gcm, password: fixture}\n"

func TestSubscriptionFetchRouteLiveSQLiteHTTP(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	settings := sqlite.NewSettingsRepository(db)
	var originHits, envHits, savedHits atomic.Int32
	hits := func() [3]int32 { return [3]int32{originHits.Load(), envHits.Load(), savedHits.Load()} }
	var block, unavailable atomic.Bool
	entered, release := make(chan struct{}, 1), make(chan struct{})
	endpoint := func(counter *atomic.Int32, auth string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.Add(1)
			if r.Header.Get("Proxy-Authorization") != auth {
				t.Error("wrong proxy authorization boundary")
			}
			if counter == &envHits && block.CompareAndSwap(true, false) {
				entered <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			if counter == &savedHits && unavailable.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			fmt.Fprint(w, routeTestYAML)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	origin := endpoint(&originHits, "")
	env := endpoint(&envHits, "")
	saved := endpoint(&savedHits, "Basic "+base64.StdEncoding.EncodeToString([]byte("fixture-user:fixture-password")))
	saved = strings.Replace(saved, "://", "://fixture-user:fixture-password@", 1)
	t.Setenv("HTTP_PROXY", env)
	t.Setenv("HTTPS_PROXY", env)
	// Only the isolated target is exempted. Relay trust must be rebuilt per attempt.
	policy := fetch.DefaultPolicy()
	policy.AllowedHosts = []string{"127.0.0.1"}
	client := fetch.NewClientWithPolicy(policy)
	service := func(startup string) *inventory.Service {
		return inventory.NewService(db, subs, fetches, nodes, sources, client, inventory.WithFetchSettingsRepository(settings), inventory.WithDefaultFetchProxy(startup))
	}
	svc := service(env)
	sub := createTestSub(t, subs, domain.MustNewUUIDv7(), "Route", origin, true)
	set := func(mode string, url *string) {
		t.Helper()
		if err := settings.UpdateSubscriptionFetch(ctx, mode, url, nil); err != nil {
			t.Fatal(err)
		}
	}
	route := func(choice domain.FetchRoute) {
		t.Helper()
		sub.RefreshPolicy.FetchRoute = choice
		sub.Revision = domain.MustNewUUIDv7()
		if err := subs.Update(ctx, sub); err != nil {
			t.Fatal(err)
		}
	}
	run := func(s *inventory.Service, want [3]int32, code string) {
		t.Helper()
		before := hits()
		result, err := s.ReconcileSubscription(ctx, sub.ID)
		delta := hits()
		for i := range delta {
			delta[i] -= before[i]
		}
		if delta != want {
			t.Fatalf("hits (origin, environment, saved) = %v, want %v", delta, want)
		}
		if code == "" {
			if err != nil || result == nil || result.NodesValid != 1 {
				t.Fatalf("reconcile: %+v %v", result, err)
			}
			return
		}
		de, ok := domain.AsDomainError(err)
		if !ok || de.Code != code || result == nil || result.Outcome != domain.FetchOutcomeFailed || strings.Contains(result.RedactedError+err.Error(), "fixture-") {
			t.Fatalf("expected sanitized failure %s", code)
		}
		latest, readErr := subs.GetByID(ctx, sub.ID)
		if readErr != nil || latest.LastAttempt == nil || latest.LastAttempt.FetchID != result.FetchID || latest.AppliedSnapshot == nil || latest.AppliedSnapshot.Outcome != domain.FetchOutcomeSuccess || latest.NodeCount != 1 {
			t.Fatal("failed attempt not recorded or last success lost")
		}
		if code == "http_error" && (latest.LastAttempt.ReasonCode != "http_error" || latest.LastAttempt.HTTPStatus != 502) {
			t.Fatal("missing upstream HTTP status")
		}
	}
	direct, startup, system, none := [3]int32{1, 0, 0}, [3]int32{0, 1, 0}, [3]int32{0, 0, 1}, [3]int32{}
	run(svc, startup, "")
	set("proxy", &saved)
	for _, tc := range []struct {
		choice domain.FetchRoute
		want   [3][3]int32
	}{
		{domain.FetchRouteInherit, [3][3]int32{system, startup, direct}},
		{domain.FetchRouteDirect, [3][3]int32{direct, direct, direct}},
		{domain.FetchRouteProxy, [3][3]int32{system, startup, system}},
	} {
		route(tc.choice)
		for i, mode := range []string{"proxy", "environment", "direct"} {
			set(mode, nil)
			run(svc, tc.want[i], "")
		}
	}
	// Missing or invalid selected source and a failed relay must never switch routes.
	unavailable.Store(true)
	run(svc, system, "http_error")
	unavailable.Store(false)
	set("environment", nil)
	run(service(""), none, "fetch_proxy_required")
	run(service("http://fixture-user:fixture-password@invalid.test:8080/fixture-path"), none, "invalid_proxy_url")
	empty := ""
	set("direct", &empty)
	run(service(""), none, "fetch_proxy_required")
	run(svc, startup, "")
	// Retry after configuring a proxy, without rewriting the subscription.
	set("direct", &saved)
	run(service(""), system, "")
	route(domain.FetchRouteInherit)
	set("environment", nil)
	run(service(""), direct, "")
	block.Store(true)
	done := make(chan error, 1)
	go func() { _, err := svc.ReconcileSubscription(ctx, sub.ID); done <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("in-flight proxy not reached")
	}
	err := settings.UpdateSubscriptionFetch(ctx, "proxy", nil, nil)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	run(svc, system, "")
	if len(policy.AllowedProxyHosts) != 0 {
		t.Fatal("request-specific trust leaked into shared policy")
	}
}

func TestFetchUserAgentResolvesEveryAttemptEvenOnDirectRoute(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	settings := sqlite.NewSettingsRepository(db)
	received := make(chan string, 8)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received <- r.UserAgent(); fmt.Fprint(w, routeTestYAML) }))
	defer origin.Close()
	policy := fetch.DefaultPolicy()
	policy.AllowedHosts = []string{"127.0.0.1"}
	svc := inventory.NewService(db, subs, fetches, nodes, sources, fetch.NewClientWithPolicy(policy), inventory.WithFetchSettingsRepository(settings))
	sub := createTestSub(t, subs, domain.MustNewUUIDv7(), "UA", origin.URL, true)
	for _, tc := range []struct{ system, override, want string }{
		{"", "default", "clash-verge/v2.5.6"}, {"Example/1", " DEFAULT ", "Example/1"}, {"Example/2", "Custom/3", "Custom/3"}, {"Example/2", "", "Example/2"},
	} {
		if err := settings.UpdateSubscriptionFetch(ctx, "direct", nil, &tc.system); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE subscriptions SET refresh_fetch_route='direct', refresh_user_agent_policy=? WHERE id=?`, tc.override, sub.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ReconcileSubscription(ctx, sub.ID); err != nil {
			t.Fatal(err)
		}
		select {
		case ua := <-received:
			if ua != tc.want {
				t.Fatalf("UA=%q want %q", ua, tc.want)
			}
		default:
			t.Fatal("missing request")
		}
	}
}
