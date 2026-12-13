package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/policy"
)

func TestPolicyRuleEmptyAndWhitespaceWritesAreRejectedBeforePersistence(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, svc := setupPolicyTestRouter(t, db)
	active, err := svc.EnsureActiveRevision(context.Background())
	if err != nil || active == nil {
		t.Fatalf("active revision setup failed: %v", err)
	}
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(string(encoded)))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	readRules := func() []policy.PolicyRuleView {
		t.Helper()
		rec := request(http.MethodGet, "/api/v1/policies/rules?revision_id="+active.ID, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET rules: %d %s", rec.Code, rec.Body.String())
		}
		var response struct {
			Data policy.ListRulesResult `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data.PolicyRules
	}
	assertRejected := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		var response testErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusUnprocessableEntity || response.Code != "invalid_expression" {
			t.Fatalf("expected invalid_expression/422, got %d: %s", rec.Code, rec.Body.String())
		}
	}
	created := request(http.MethodPost, "/api/v1/policies/rules", map[string]any{
		"revision_id": active.ID, "builtin_target": "DIRECT", "expression": "DOMAIN-SUFFIX,例子.测试", "name": "Keep saved name",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("valid Unicode create rejected: %d: %s", created.Code, created.Body.String())
	}
	before := readRules()
	if len(before) != 1 {
		t.Fatalf("expected one saved rule, got %+v", before)
	}
	for _, expr := range []string{"", "   ", "DOMAIN,", "DOMAIN-SUFFIX,", "DOMAIN, \t\u3000", "DOMAIN-SUFFIX,   ", "DOMAIN,exam ple.org", "DOMAIN-SUFFIX,例子.\u3000测试"} {
		t.Run(expr, func(t *testing.T) {
			assertRejected(request(http.MethodPost, "/api/v1/policies/rules", map[string]any{
				"revision_id": active.ID, "builtin_target": "DIRECT", "expression": expr,
			}))
			assertRejected(request(http.MethodPut, "/api/v1/policies/rules/"+before[0].ID, map[string]any{
				"expression": expr, "name": "Must not persist", "enabled": false,
			}))
			after := readRules()
			if len(after) != 1 || after[0] != before[0] {
				t.Fatalf("GET changed after rejected writes: before=%+v after=%+v", before, after)
			}
		})
	}
	corrected := "DOMAIN,bücher.example"
	updated := request(http.MethodPut, "/api/v1/policies/rules/"+before[0].ID, map[string]any{"expression": corrected})
	if updated.Code != http.StatusOK {
		t.Fatalf("valid correction rejected: %d: %s", updated.Code, updated.Body.String())
	}
	if after := readRules(); len(after) != 1 || after[0].Expression != corrected {
		t.Fatalf("valid correction not visible via GET: %+v", after)
	}
}

func TestPolicyRuleParameterErrorsReachHTTPWithoutWriting(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, svc := setupPolicyTestRouter(t, db)
	active, err := svc.EnsureActiveRevision(context.Background())
	if err != nil || active == nil {
		t.Fatalf("active revision setup failed: %v", err)
	}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	assertRejected := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d: %s", rec.Code, rec.Body.String())
		}
		var response testErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Code != "unsupported_rule_parameter" || !strings.Contains(response.Message, "remove the option") {
			t.Fatalf("missing actionable parameter diagnostic: %+v", response)
		}
	}

	assertRejected(request(http.MethodPost, "/api/v1/policies/rules", fmt.Sprintf(`{"revision_id":%q,"builtin_target":"DIRECT","expression":"DOMAIN-SUFFIX,example.org,no-resolve"}`, active.ID)))
	list, err := svc.ListRules(context.Background(), policy.ListRulesQuery{RevisionID: active.ID})
	if err != nil || len(list.PolicyRules) != 0 {
		t.Fatalf("rejected create changed rules: %+v, %v", list, err)
	}

	created := request(http.MethodPost, "/api/v1/policies/rules", fmt.Sprintf(`{"revision_id":%q,"builtin_target":"DIRECT","expression":"IP-CIDR,192.0.2.0/24,no-resolve"}`, active.ID))
	if created.Code != http.StatusCreated {
		t.Fatalf("legal IP no-resolve rejected: %d: %s", created.Code, created.Body.String())
	}
	var response struct {
		Data policy.PolicyRuleView `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	assertRejected(request(http.MethodPut, "/api/v1/policies/rules/"+response.Data.ID, `{"expression":"DOMAIN-SUFFIX,example.org,no-resolve"}`))
	list, err = svc.ListRules(context.Background(), policy.ListRulesQuery{RevisionID: active.ID})
	if err != nil || len(list.PolicyRules) != 1 || list.PolicyRules[0].Expression != "IP-CIDR,192.0.2.0/24,no-resolve" {
		t.Fatalf("rejected update changed saved rule: %+v, %v", list, err)
	}
}
