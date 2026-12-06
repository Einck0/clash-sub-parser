package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/resolver"
	"gopkg.in/yaml.v3"
)

func TestPolicyHandler_ConfiguredOrderSavesExportsAndOnlyWarnsOnValidation(t *testing.T) {
	ctx := context.Background()
	db := newCleanSQLiteDB(t)
	router, svc := setupPolicyTestRouter(t, db)
	request := func(method, path string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	rulesVersion, err := svc.ListRules(ctx, policy.ListRulesQuery{})
	if err != nil {
		t.Fatal(err)
	}
	ruleVersion := rulesVersion.RuleVersion
	create := func(expression, category string, position int) policy.PolicyRuleView {
		t.Helper()
		rec := request(http.MethodPost, "/api/v1/policies/rules", map[string]any{
			"expression": expression, "builtin_target": "DIRECT", "category_id": category, "position": position, "expected_version": ruleVersion,
		})
		var response struct {
			Data policy.PolicyRuleView `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusCreated || response.Data.ID == "" {
			t.Fatalf("create %s: %d %s (%v)", expression, rec.Code, rec.Body.String(), err)
		}
		ruleVersion++
		return response.Data
	}
	match := create("MATCH", "cat-14", 10)
	ordinary := create("DOMAIN,fixture.test", "", 0)
	duplicate := create("MATCH", "cat-14", 11)
	repo := sqlite.NewPolicyRepository(db)
	read := func() []domain.PolicyRule {
		t.Helper()
		rules, err := repo.ListPolicyRules(ctx, match.RevisionID)
		if err != nil {
			t.Fatal(err)
		}
		return rules
	}
	check := func(wantCodes ...string) {
		t.Helper()
		before := read()
		rec := request(http.MethodPost, "/api/v1/policies/validate", map[string]any{})
		var response struct {
			Data policy.ValidationResult `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK || !response.Data.Valid || len(response.Data.Errors) != 0 {
			t.Fatalf("order warning blocked validation: %d %s (%v)", rec.Code, rec.Body.String(), err)
		}
		var codes []string
		for _, issue := range response.Data.Issues {
			if issue.Severity != "warning" || issue.Message == "" {
				t.Fatalf("not a human-readable warning: %+v", issue)
			}
			codes = append(codes, issue.Code)
		}
		if !reflect.DeepEqual(codes, wantCodes) {
			t.Fatalf("warning codes = %v, want %v", codes, wantCodes)
		}
		if !reflect.DeepEqual(before, read()) {
			t.Fatal("validation changed stored order")
		}

		facts, err := sqlite.NewConsistentFactsLoader(db).LoadConsistentFacts(ctx, match.RevisionID, domain.TargetMihomo, domain.NowUTC())
		if err != nil || !reflect.DeepEqual(before, facts.PolicyRules) {
			t.Fatalf("preview/publication facts disagree: %+v, %v", facts, err)
		}
		snapshot, err := resolver.New().Resolve(ctx, resolver.ResolveInput{PolicyRules: facts.PolicyRules})
		if err != nil {
			t.Fatalf("preview resolution blocked by rule order: %v", err)
		}
		result, err := compiler.Compile(ctx, snapshot, domain.TargetMihomo)
		if err != nil {
			t.Fatalf("export blocked by rule order: %v", err)
		}
		var config struct {
			Rules []string `yaml:"rules"`
		}
		if err := yaml.Unmarshal(result.Content, &config); err != nil {
			t.Fatal(err)
		}
		var want []string
		for i, rule := range before {
			if snapshot.Rules[i].ID != rule.ID {
				t.Fatal("preview moved a rule")
			}
			want = append(want, rule.Expression+",DIRECT")
		}
		if !reflect.DeepEqual(config.Rules, want) {
			t.Fatalf("export = %v, configured = %v", config.Rules, want)
		}
	}
	check("match_not_last", "multiple_match_rules")
	if got := read(); got[0].ID != match.ID || got[2].ID != ordinary.ID {
		t.Fatalf("unexpected configured order: %+v", got)
	}

	// Category and rule edits remain ordinary writes even when they move catch-alls.
	if rec := request(http.MethodPut, "/api/v1/policies/rules/"+ordinary.ID, map[string]any{"category_id": "cat-14", "position": 12, "expected_version": ruleVersion}); rec.Code != http.StatusOK {
		t.Fatalf("update failed: %s", rec.Body.String())
	}
	ruleVersion++
	if rec := request(http.MethodPut, "/api/v1/policies/rules/reorder", map[string]any{"revision_id": match.RevisionID, "category_id": "cat-14", "order": []string{duplicate.ID, ordinary.ID, match.ID}, "expected_version": ruleVersion}); rec.Code != http.StatusOK {
		t.Fatalf("reorder failed: %s", rec.Body.String())
	}
	ruleVersion++
	categoryResult, err := svc.ListCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expectedVersion := categoryResult.CategoryVersion
	if err := svc.ReorderCategories(ctx, []string{"cat-14", "cat-13"}, &expectedVersion); err != nil {
		t.Fatal(err)
	}
	categoryResult, err = svc.ListCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expectedVersion = categoryResult.CategoryVersion
	if _, err := svc.UpdateCategory(ctx, policy.UpdateCategoryCommand{ID: "cat-14", Name: "default", SortOrder: -1, ExpectedVersion: &expectedVersion}); err != nil {
		t.Fatal(err)
	}
	categoryResult, err = svc.ListCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expectedVersion = categoryResult.CategoryVersion
	if err := svc.DeleteCategory(ctx, policy.DeleteCategoryCommand{ID: "cat-14", ExpectedVersion: &expectedVersion}); err != nil {
		t.Fatal(err)
	}
	categoryResult, err = svc.ListCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expectedVersion = categoryResult.CategoryVersion
	if _, err := svc.CreateCategory(ctx, policy.CreateCategoryCommand{Name: "default", SortOrder: -2, ExpectedVersion: &expectedVersion}); err != nil {
		t.Fatal(err)
	}
	check("match_not_last", "multiple_match_rules")

	// Relaxed order is not relaxed syntax, target validation or data scope.
	before := read()
	for _, payload := range []map[string]any{
		{"expression": "DOMAIN,", "builtin_target": "DIRECT", "expected_version": ruleVersion},
		{"expression": "DOMAIN,fixture.test", "target_group_id": domain.MustNewUUIDv7(), "expected_version": ruleVersion},
	} {
		if rec := request(http.MethodPost, "/api/v1/policies/rules", payload); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid record accepted: %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := request(http.MethodPut, "/api/v1/policies/rules/reorder", map[string]any{"revision_id": "other-revision", "order": []string{ordinary.ID}, "expected_version": ruleVersion}); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-revision reorder accepted: %d %s", rec.Code, rec.Body.String())
	}
	if !reflect.DeepEqual(before, read()) {
		t.Fatal("rejected record changed saved rules")
	}
	for _, id := range []string{match.ID, duplicate.ID} {
		if err := svc.DeletePolicyRule(ctx, policy.DeleteRuleCommand{ID: id, ExpectedVersion: &ruleVersion}); err != nil {
			t.Fatal(err)
		}
		ruleVersion++
	}
	check("missing_match_rule")
}
