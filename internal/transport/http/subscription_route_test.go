package http_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestSubscriptionFetchRouteAPI(t *testing.T) {
	router := subscriptionTestRouter(t)
	const collection = "/api/v1/subscriptions"
	const create = `{"name":"Route","enabled":true,"source_url_secret_ref":"https://source.invalid/feed"`
	request := func(method, path, body, revision string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		if revision != "" {
			req.Header.Set("If-Match", revision)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s expected %d got %d", method, want, rec.Code)
		}
		for _, forbidden := range []string{"fetch_proxy_ref", "fixture-private", "proxy_url"} {
			if strings.Contains(rec.Body.String(), forbidden) {
				t.Fatal("subscription response leaked proxy input")
			}
		}
		return rec.Body.Bytes()
	}
	type view struct {
		ID       string               `json:"id"`
		Revision string               `json:"revision"`
		Policy   domain.RefreshPolicy `json:"refresh_policy"`
	}
	read := func(data []byte, route domain.FetchRoute) view {
		t.Helper()
		var resp testDataResponse[view]
		if err := json.Unmarshal(data, &resp); err != nil || resp.Data.Policy.FetchRoute != route || resp.Data.Revision == "" {
			t.Fatalf("expected saved route %s: %v", route, err)
		}
		return resp.Data
	}
	first := read(request(http.MethodPost, collection, create+`,"refresh_policy":{"user_agent_policy":"default"}}`, "", 201), domain.FetchRouteInherit)
	if first.Policy.UserAgentPolicy != "" {
		t.Fatal("literal default must follow system")
	}
	firstPath := collection + "/" + first.ID
	first = read(request(http.MethodPatch, firstPath, `{"refresh_policy":{"user_agent_policy":"Example/1"}}`, first.Revision, 200), domain.FetchRouteInherit)
	first = read(request(http.MethodPatch, firstPath, `{"refresh_policy":{"timeout_seconds":20}}`, first.Revision, 200), domain.FetchRouteInherit)
	if first.Policy.UserAgentPolicy != "Example/1" {
		t.Fatal("override lost on PATCH")
	}
	first = read(request(http.MethodPatch, firstPath, `{"refresh_policy":{"user_agent_policy":""}}`, first.Revision, 200), domain.FetchRouteInherit)
	if first.Policy.UserAgentPolicy != "" || first.Policy.TimeoutSeconds != 20 {
		t.Fatal("cannot restore UA inheritance independently")
	}
	saved := read(request(http.MethodPost, collection, create+`,"refresh_policy":{"fetch_route":"proxy","interval_seconds":901,"timeout_seconds":31}}`, "", 201), domain.FetchRouteProxy)
	path := collection + "/" + saved.ID
	saved = read(request(http.MethodPatch, path, `{"refresh_policy":{"timeout_seconds":42}}`, saved.Revision, 200), domain.FetchRouteProxy)
	for _, bad := range []string{
		`{"user_agent_policy":null}`, `{"user_agent_policy":"fixture-private\r\nInjected: yes"}`, `{"user_agent_policy":"https://fixture-private.invalid"}`, `{"user_agent_policy":"token=fixture-private"}`, `{"user_agent_policy":"ok","user_agent_policy":"bad"}`,
		`null`, `{"fetch_route":null}`, `{"fetch_route":""}`, `{"fetch_route":" proxy"}`, `{"fetch_route":"DIRECT"}`, `{"fetch_route":"other"}`, `{"fetch_route":true}`, `{"fetch_route":"http://fixture-private.invalid:8080"}`, `{"fetch_proxy_ref":""}`, `{"fetch_proxy_ref":"fixture-private"}`, `{"fetch_route":"direct","fetch_route":"proxy"}`, `{"fetch_route":"direct"},"refresh_policy":{}`,
	} {
		request(http.MethodPost, collection, create+`,"refresh_policy":`+bad+`}`, "", 422)
		request(http.MethodPatch, path, `{"refresh_policy":`+bad+`}`, saved.Revision, 422)
	}
	current := read(request(http.MethodGet, path, "", "", 200), domain.FetchRouteProxy)
	if current.Revision != saved.Revision {
		t.Fatal("rejected edit changed revision")
	}
	saved = read(request(http.MethodPatch, path, `{"refresh_policy":{"fetch_route":"direct"}}`, saved.Revision, 200), domain.FetchRouteDirect)
	if saved.Policy.IntervalSeconds != 901 || saved.Policy.TimeoutSeconds != 42 {
		t.Fatal("partial route edit reset refresh settings")
	}
	var list testDataResponse[struct {
		Items []view `json:"items"`
	}]
	if err := json.Unmarshal(request(http.MethodGet, collection, "", "", 200), &list); err != nil {
		t.Fatal(err)
	}
	routes := map[string]domain.FetchRoute{}
	for _, v := range list.Data.Items {
		routes[v.ID] = v.Policy.FetchRoute
	}
	if len(routes) != 2 || routes[first.ID] != domain.FetchRouteInherit || routes[saved.ID] != domain.FetchRouteDirect {
		t.Fatal("list did not preserve distinct subscription routes")
	}
	read(request(http.MethodPatch, path, `{"refresh_policy":{"fetch_route":"inherit"}}`, saved.Revision, 200), domain.FetchRouteInherit)
}
