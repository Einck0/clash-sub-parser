package http_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

// These tests intentionally exercise the public JSON/header contract through the
// native router. They are not a substitute for database-level transaction tests.
func rulebookRouterWithActiveRevision(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	router, _ := setupPolicyTestRouter(t, db)
	rev := &domain.ConfigurationRevision{ID: "rulebook-active-fixture", ContentDigest: "rulebook-fixture", State: domain.RevisionStateActive, CreatedAt: domain.NowUTC()}
	if err := sqlite.NewRevisionRepository(db).CreateActive(context.Background(), rev); err != nil {
		t.Fatalf("create empty active revision without seed: %v", err)
	}
	return router
}

func rulebookRequest(t *testing.T, router http.Handler, method, path, version string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &body)
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if version != "" {
		req.Header.Set("If-Rulebook-Version", version)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func rulebookData(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response (%d): %v", rec.Code, err)
	}
	return envelope.Data
}

func rulebookWorkspace(t *testing.T, router http.Handler) map[string]any {
	t.Helper()
	rec := rulebookRequest(t, router, http.MethodGet, "/api/v1/policies/rules?kind=policy&workspace=true", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("workspace GET: %d %s", rec.Code, rec.Body.String())
	}
	return rulebookData(t, rec)
}

func rulebookVersion(t *testing.T, workspace map[string]any) string {
	t.Helper()
	v, ok := workspace["workspace_version"].(string)
	if !ok || v == "" {
		t.Fatalf("workspace_version must be a nonempty opaque string; got %#v", workspace["workspace_version"])
	}
	return v
}

func TestRulebookWorkspaceReturnsCompleteOrderedSnapshotAndCategoryCounts(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router := rulebookRouterWithActiveRevision(t, db)
	ctx := context.Background()
	revisionID := rulebookWorkspace(t, router)["revision_id"].(string)
	if _, err := db.ExecContext(ctx, `UPDATE rule_categories SET sort_order = 100`); err != nil {
		t.Fatal(err)
	}
	for id, weight := range map[string]int{"cat-03": 10, "cat-01": 20, "cat-02": 20} {
		if _, err := db.ExecContext(ctx, `UPDATE rule_categories SET sort_order = ? WHERE id = ?`, weight, id); err != nil {
			t.Fatalf("set category weight %s: %v", id, err)
		}
	}
	categoryNames := make(map[string]string)
	for _, id := range []string{"cat-01", "cat-02", "cat-03"} {
		var name string
		if err := db.QueryRowContext(ctx, `SELECT name FROM rule_categories WHERE id = ?`, id).Scan(&name); err != nil {
			t.Fatalf("read category %s: %v", id, err)
		}
		categoryNames[id] = name
	}
	for i := 0; i < 1002; i++ {
		catID := []string{"cat-01", "cat-02", "cat-03"}[i%3]
		stableID := any(catID)
		if (i/3)%2 == 1 {
			stableID = nil // legacy name-only association must count identically
		}
		id := fmt.Sprintf("workspace-large-%04d", i)
		enabled := 1
		if i == 0 {
			enabled = 0
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category_id, category, builtin_target, expression, position, enabled) VALUES (?, ?, ?, ?, 'DIRECT', ?, ?, ?)`, id, revisionID, stableID, categoryNames[catID], "DOMAIN-SUFFIX,workspace-fixture.invalid", i%2, enabled); err != nil {
			t.Fatalf("insert workspace row %d: %v", i, err)
		}
	}
	rec := rulebookRequest(t, router, http.MethodGet, "/api/v1/policies/rules?kind=policy&workspace=true&page=1&page_size=1", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete workspace GET: %d %s", rec.Code, rec.Body.String())
	}
	data := rulebookData(t, rec)
	rules, ok := data["policy_rules"].([]any)
	if !ok || len(rules) != 1002 || int(data["total"].(float64)) != 1002 {
		t.Fatalf("workspace was paginated or incomplete: records=%d total=%v", len(rules), data["total"])
	}
	if rules[0].(map[string]any)["id"] != "workspace-large-0002" {
		t.Fatalf("workspace did not sort by category weight, position, then ID: %#v", rules[0])
	}
	disabledFound := false
	positionZero := 0
	for _, raw := range rules {
		rule := raw.(map[string]any)
		if rule["id"] == "workspace-large-0000" && rule["enabled"] == false {
			disabledFound = true
		}
		if rule["position"].(float64) == 0 {
			positionZero++
		}
	}
	if !disabledFound {
		t.Fatal("workspace omitted disabled rule")
	}
	if positionZero < 2 {
		t.Fatalf("fixture/result did not preserve duplicate positions: %d rows at position zero", positionZero)
	}
	categories := data["categories"].([]any)
	wantIDs := []string{"cat-03", "cat-01", "cat-02"}
	for i, id := range wantIDs {
		cat := categories[i].(map[string]any)
		if cat["id"] != id || int(cat["rule_count"].(float64)) != 334 {
			t.Fatalf("category %d order/count = %v/%v, want %s/334", i, cat["id"], cat["rule_count"], id)
		}
	}
	if len(categories) != 14 {
		t.Fatalf("workspace category list incomplete: got %d categories, want 14", len(categories))
	}
}

func TestRulebookCategoryReorderRequiresCompleteGuardedOrderAndKeepsLegacyPartial(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router := rulebookRouterWithActiveRevision(t, db)
	initial := rulebookWorkspace(t, router)
	version := rulebookVersion(t, initial)
	var categoryIDs []string
	for _, raw := range initial["categories"].([]any) {
		categoryIDs = append(categoryIDs, raw.(map[string]any)["id"].(string))
	}
	for _, order := range [][]string{categoryIDs[:len(categoryIDs)-1], {categoryIDs[0], categoryIDs[0]}} {
		rec := rulebookRequest(t, router, http.MethodPut, "/api/v1/policies/categories/reorder", version, map[string]any{"order": order})
		if rec.Code < 400 || rec.Code >= 500 {
			t.Fatalf("guarded incomplete/duplicate category reorder accepted: %d %s", rec.Code, rec.Body.String())
		}
		if rulebookVersion(t, rulebookWorkspace(t, router)) != version {
			t.Fatal("rejected guarded category reorder changed workspace")
		}
	}
	legacy := rulebookRequest(t, router, http.MethodPut, "/api/v1/policies/categories/reorder", "", map[string]any{"order": categoryIDs[1:3]})
	if legacy.Code != http.StatusOK {
		t.Fatalf("legacy partial category reorder no longer accepted: %d %s", legacy.Code, legacy.Body.String())
	}
	if rulebookVersion(t, rulebookWorkspace(t, router)) == version {
		t.Fatal("legacy category reorder did not invalidate old workspace token")
	}
}

func TestRulebookPlacementMovesAcrossTieWeightCategoriesAndPreservesOrder(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router := rulebookRouterWithActiveRevision(t, db)
	ctx := context.Background()
	revisionID := rulebookWorkspace(t, router)["revision_id"].(string)
	if _, err := db.ExecContext(ctx, `UPDATE rule_categories SET sort_order = 100`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE rule_categories SET sort_order = 10 WHERE id IN ('cat-01', 'cat-02')`); err != nil {
		t.Fatal(err)
	}
	fixtures := []struct {
		id, cat  string
		position int
	}{
		{"tie-a1", "cat-01", 0}, {"tie-b1", "cat-02", 0}, {"tie-a2", "cat-01", 1},
		{"tie-b2", "cat-02", 1}, {"tie-a3", "cat-01", 2}, {"tie-b3", "cat-02", 2},
		{"other-weight", "cat-03", 0},
	}
	for _, row := range fixtures {
		if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category_id, category, builtin_target, expression, position, enabled) VALUES (?, ?, ?, (SELECT name FROM rule_categories WHERE id = ?), 'DIRECT', 'DOMAIN-SUFFIX,tie-fixture.invalid', ?, 1)`, row.id, revisionID, row.cat, row.cat, row.position); err != nil {
			t.Fatalf("insert tied category rule: %v", err)
		}
	}
	version := rulebookVersion(t, rulebookWorkspace(t, router))
	move := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/tie-a2", version, map[string]any{
		"category_id": "cat-02", "placement": map[string]any{"kind": "before", "reference_id": "tie-b2"},
	})
	if move.Code != http.StatusOK {
		t.Fatalf("move rule across tied categories: %d %s", move.Code, move.Body.String())
	}
	workspace := rulebookWorkspace(t, router)
	var tieOrder []string
	for _, raw := range workspace["policy_rules"].([]any) {
		rule := raw.(map[string]any)
		if rule["id"] != "other-weight" {
			tieOrder = append(tieOrder, rule["id"].(string))
		}
	}
	if want := []string{"tie-a1", "tie-b1", "tie-a2", "tie-b2", "tie-a3", "tie-b3"}; !reflect.DeepEqual(tieOrder, want) {
		t.Fatalf("cross-category placement changed unrelated tied-weight relative order: got %v want %v", tieOrder, want)
	}
	version = rulebookVersion(t, workspace)
	afterMove := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/tie-a1", version, map[string]any{
		"category_id": "cat-02", "placement": map[string]any{"kind": "after", "reference_id": "tie-b1"},
	})
	if afterMove.Code != http.StatusOK {
		t.Fatalf("after placement across tied categories: %d %s", afterMove.Code, afterMove.Body.String())
	}
	workspace = rulebookWorkspace(t, router)
	tieOrder = tieRuleIDs(workspace)
	if want := []string{"tie-b1", "tie-a1", "tie-a2", "tie-b2", "tie-a3", "tie-b3"}; !reflect.DeepEqual(tieOrder, want) {
		t.Fatalf("after placement changed unrelated tied-weight relative order: got %v want %v", tieOrder, want)
	}
	version = rulebookVersion(t, workspace)
	endMove := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/tie-a3", version, map[string]any{
		"category_id": "cat-02", "placement": map[string]any{"kind": "end"},
	})
	if endMove.Code != http.StatusOK {
		t.Fatalf("end placement across tied categories: %d %s", endMove.Code, endMove.Body.String())
	}
	workspace = rulebookWorkspace(t, router)
	tieOrder = tieRuleIDs(workspace)
	if want := []string{"tie-b1", "tie-a1", "tie-a2", "tie-b2", "tie-b3", "tie-a3"}; !reflect.DeepEqual(tieOrder, want) {
		t.Fatalf("end placement changed unrelated tied-weight relative order: got %v want %v", tieOrder, want)
	}
	version = rulebookVersion(t, workspace)
	unknownCategory := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/tie-a2", version, map[string]any{
		"category_id": "missing-category", "placement": map[string]any{"kind": "end"},
	})
	if unknownCategory.Code < 400 || unknownCategory.Code >= 500 {
		t.Fatalf("unknown destination category accepted: %d %s", unknownCategory.Code, unknownCategory.Body.String())
	}
	unknownReference := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/tie-a3", version, map[string]any{
		"placement": map[string]any{"kind": "after", "reference_id": "other-weight"},
	})
	if unknownReference.Code < 400 || unknownReference.Code >= 500 {
		t.Fatalf("cross-weight reference accepted: %d %s", unknownReference.Code, unknownReference.Body.String())
	}
	if rulebookVersion(t, rulebookWorkspace(t, router)) != version {
		t.Fatal("rejected category/reference placement changed workspace")
	}
}

func tieRuleIDs(workspace map[string]any) []string {
	var ids []string
	for _, raw := range workspace["policy_rules"].([]any) {
		id := raw.(map[string]any)["id"].(string)
		if id != "other-weight" {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestRulebookWorkspaceVersionAndStaleWrites(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router := rulebookRouterWithActiveRevision(t, db)
	initial := rulebookWorkspace(t, router)
	if _, ok := initial["categories"].([]any); !ok {
		t.Fatalf("workspace categories missing or not an array: %#v", initial["categories"])
	}
	if rules, ok := initial["policy_rules"].([]any); !ok || len(rules) != 0 {
		t.Fatalf("empty workspace must remain empty (no implicit seed): %#v", initial["policy_rules"])
	}
	v0 := rulebookVersion(t, initial)
	if got := rulebookVersion(t, rulebookWorkspace(t, router)); got != v0 {
		t.Fatalf("unchanged workspace version changed: %q to %q", v0, got)
	}

	legacy := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", "", map[string]any{
		"kind": "policy", "expression": "DOMAIN-SUFFIX,legacy.invalid", "builtin_target": "DIRECT", "position": 1,
	})
	if legacy.Code != http.StatusCreated {
		t.Fatalf("legacy rule write: %d %s", legacy.Code, legacy.Body.String())
	}
	legacyVersion := rulebookVersion(t, rulebookWorkspace(t, router))
	if legacyVersion == v0 {
		t.Fatal("legacy writer failed to invalidate workspace token")
	}
	v0 = legacyVersion
	create := map[string]any{"kind": "policy", "expression": "DOMAIN-SUFFIX,fixture.invalid", "builtin_target": "DIRECT", "placement": map[string]any{"kind": "end"}}
	created := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", v0, create)
	if created.Code != http.StatusCreated {
		t.Fatalf("versioned create: %d %s", created.Code, created.Body.String())
	}
	v1 := rulebookVersion(t, rulebookWorkspace(t, router))
	if v1 == v0 {
		t.Fatal("rule write did not invalidate workspace version")
	}

	staleRule := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", v0, map[string]any{
		"kind": "policy", "expression": "DOMAIN,stale.invalid", "builtin_target": "DIRECT",
		"placement": map[string]any{"kind": "end"},
	})
	assertRulebookConflict(t, staleRule)
	staleCategory := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/categories", v0, map[string]any{"name": "stale-category"})
	assertRulebookConflict(t, staleCategory)
	activeSwitch := &domain.ConfigurationRevision{ID: "rulebook-second-active", ContentDigest: "switch-fixture", State: domain.RevisionStateActive, CreatedAt: domain.NowUTC()}
	if err := sqlite.NewRevisionRepository(db).CreateActive(context.Background(), activeSwitch); err != nil {
		t.Fatalf("switch active revision: %v", err)
	}
	postSwitch := rulebookWorkspace(t, router)
	v2 := rulebookVersion(t, postSwitch)
	if v2 == v1 {
		t.Fatal("active revision switch did not invalidate workspace version")
	}
	staleBackfill := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules/backfill?revision_id="+activeSwitch.ID, v1, map[string]any{})
	assertRulebookConflict(t, staleBackfill)
	staleAfterSwitch := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", v1, map[string]any{
		"kind": "policy", "expression": "DOMAIN,stale-after-switch.invalid", "builtin_target": "DIRECT", "placement": map[string]any{"kind": "end"},
	})
	assertRulebookConflict(t, staleAfterSwitch)
	unchanged := rulebookWorkspace(t, router)
	if got := rulebookVersion(t, unchanged); got != v2 {
		t.Fatalf("rejected stale writes mutated workspace version: %q to %q", v2, got)
	}
	for _, raw := range unchanged["policy_rules"].([]any) {
		m := raw.(map[string]any)
		if m["expression"] == "DOMAIN,stale.invalid" || m["expression"] == "DOMAIN,stale-after-switch.invalid" {
			t.Fatal("stale rule write persisted")
		}
	}
	cats := unchanged["categories"].([]any)
	for _, raw := range cats {
		if raw.(map[string]any)["name"] == "stale-category" {
			t.Fatal("stale category write persisted")
		}
	}
}

func assertRulebookConflict(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale write status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil || envelope.Code != "rulebook_version_conflict" {
		t.Fatalf("stale write error code = %q, decode error %v; body %s", envelope.Code, err, rec.Body.String())
	}
}

func TestRulebookPlacementRejectsCrossCategoryReference(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router := rulebookRouterWithActiveRevision(t, db)
	version := rulebookVersion(t, rulebookWorkspace(t, router))
	category := func(name string) string {
		t.Helper()
		rec := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/categories", version, map[string]any{"name": name, "sort_order": 50})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create category: %d %s", rec.Code, rec.Body.String())
		}
		id := rulebookData(t, rec)["id"].(string)
		version = rulebookVersion(t, rulebookWorkspace(t, router))
		return id
	}
	firstCategory := category("placement-first")
	secondCategory := category("placement-second")
	create := func(catID, expression string) string {
		t.Helper()
		rec := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", version, map[string]any{
			"kind": "policy", "category_id": catID, "expression": expression, "builtin_target": "DIRECT", "placement": map[string]any{"kind": "end"},
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create categorized rule: %d %s", rec.Code, rec.Body.String())
		}
		id := rulebookData(t, rec)["id"].(string)
		version = rulebookVersion(t, rulebookWorkspace(t, router))
		return id
	}
	create(firstCategory, "DOMAIN-SUFFIX,first-category.invalid")
	otherReference := create(secondCategory, "DOMAIN-SUFFIX,second-category.invalid")
	before := rulebookWorkspace(t, router)
	version = rulebookVersion(t, before)
	rec := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", version, map[string]any{
		"kind": "policy", "category_id": firstCategory, "expression": "DOMAIN-SUFFIX,cross-category.invalid", "builtin_target": "DIRECT",
		"placement": map[string]any{"kind": "before", "reference_id": otherReference},
	})
	if rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("cross-category placement accepted: %d %s", rec.Code, rec.Body.String())
	}
	after := rulebookWorkspace(t, router)
	if rulebookVersion(t, after) != version || len(after["policy_rules"].([]any)) != 2 {
		t.Fatalf("rejected cross-category placement mutated workspace: %#v", after)
	}
}

func TestRulebookCategoryRenameDeleteAndRecreatePreservesRules(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router := rulebookRouterWithActiveRevision(t, db)
	ctx := context.Background()
	firstRevision := rulebookWorkspace(t, router)["revision_id"].(string)
	second := &domain.ConfigurationRevision{ID: "rulebook-category-second", ContentDigest: "category-second", State: domain.RevisionStateActive, CreatedAt: domain.NowUTC()}
	if err := sqlite.NewRevisionRepository(db).CreateActive(ctx, second); err != nil {
		t.Fatalf("create second category fixture revision: %v", err)
	}
	beforeCreate := rulebookVersion(t, rulebookWorkspace(t, router))
	created := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/categories", beforeCreate, map[string]any{"name": "rulebook-legacy-name", "sort_order": 900})
	if created.Code != http.StatusCreated {
		t.Fatalf("create category: %d %s", created.Code, created.Body.String())
	}
	categoryID, _ := rulebookData(t, created)["id"].(string)
	if categoryID == "" {
		t.Fatal("category response missing ID")
	}
	for _, row := range []struct{ id, revision, categoryID, category string }{
		{"rulebook-id-old-revision", firstRevision, categoryID, "stale-display-text"},
		{"rulebook-legacy-old-revision", firstRevision, "", "rulebook-legacy-name"},
		{"rulebook-id-active-revision", second.ID, categoryID, "rulebook-legacy-name"},
		{"rulebook-legacy-active-revision", second.ID, "", "rulebook-legacy-name"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category_id, category, builtin_target, expression, position, enabled) VALUES (?, ?, NULLIF(?, ''), ?, 'DIRECT', 'DOMAIN-SUFFIX,category-fixture.invalid', 0, 1)`, row.id, row.revision, row.categoryID, row.category); err != nil {
			t.Fatalf("insert category-link fixture: %v", err)
		}
	}
	version := rulebookVersion(t, rulebookWorkspace(t, router))
	rename := rulebookRequest(t, router, http.MethodPut, "/api/v1/policies/categories/"+categoryID, version, map[string]any{"name": "rulebook-renamed", "sort_order": 900})
	if rename.Code != http.StatusOK {
		t.Fatalf("rename category: %d %s", rename.Code, rename.Body.String())
	}
	var idLinks, activeLinks, totalRules int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE category_id = ? AND category = 'rulebook-renamed'`, categoryID).Scan(&idLinks); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE revision_id = ? AND category_id = ? AND category = 'rulebook-renamed'`, second.ID, categoryID).Scan(&activeLinks); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules`).Scan(&totalRules); err != nil {
		t.Fatal(err)
	}
	if idLinks != 4 || activeLinks != 2 || totalRules != 4 {
		t.Fatalf("rename links: stable ID=%d active revision=%d total rows=%d; want 4, 2, 4", idLinks, activeLinks, totalRules)
	}
	version = rulebookVersion(t, rulebookWorkspace(t, router))
	deleted := rulebookRequest(t, router, http.MethodDelete, "/api/v1/policies/categories/"+categoryID, version, nil)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete category: %d %s", deleted.Code, deleted.Body.String())
	}
	var remaining, detached int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules`).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE category_id IS NULL AND category = ''`).Scan(&detached); err != nil {
		t.Fatal(err)
	}
	if remaining != 4 || detached != 4 {
		t.Fatalf("delete removed rules or retained associations: rows=%d detached=%d", remaining, detached)
	}
	version = rulebookVersion(t, rulebookWorkspace(t, router))
	recreated := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/categories", version, map[string]any{"name": "rulebook-renamed", "sort_order": 901})
	if recreated.Code != http.StatusCreated {
		t.Fatalf("recreate same-name category: %d %s", recreated.Code, recreated.Body.String())
	}
	newID := rulebookData(t, recreated)["id"].(string)
	if newID == categoryID {
		t.Fatal("recreated category reused deleted stable ID")
	}
	var reassociated int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE category_id = ? OR category = 'rulebook-renamed'`, newID).Scan(&reassociated); err != nil {
		t.Fatal(err)
	}
	if reassociated != 0 {
		t.Fatalf("same-name recreation reassociated %d detached rules", reassociated)
	}
}

func TestRulebookHistoricalInvalidExpressionMayOnlyBeDisabled(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router := rulebookRouterWithActiveRevision(t, db)
	ctx := context.Background()
	revisionID := rulebookWorkspace(t, router)["revision_id"].(string)
	for _, row := range []struct{ id, expression string }{
		{"rulebook-invalid-history", "DOMAIN,"},
		{"rulebook-valid-target", "DOMAIN-SUFFIX,target-fixture.invalid"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category, builtin_target, expression, position, enabled) VALUES (?, ?, '', 'DIRECT', ?, 0, 1)`, row.id, revisionID, row.expression); err != nil {
			t.Fatalf("insert expression fixture: %v", err)
		}
	}
	version := rulebookVersion(t, rulebookWorkspace(t, router))
	disabled := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/rulebook-invalid-history", version, map[string]any{"enabled": false})
	if disabled.Code != http.StatusOK {
		t.Fatalf("disable historical invalid expression: %d %s", disabled.Code, disabled.Body.String())
	}
	workspace := rulebookWorkspace(t, router)
	version = rulebookVersion(t, workspace)
	findRule := func(id string) map[string]any {
		t.Helper()
		for _, raw := range workspace["policy_rules"].([]any) {
			if rule := raw.(map[string]any); rule["id"] == id {
				return rule
			}
		}
		t.Fatalf("workspace missing fixture rule %q", id)
		return nil
	}
	if findRule("rulebook-invalid-history")["enabled"] != false {
		t.Fatal("disabled historical expression was not preserved as disabled")
	}
	reenabled := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/rulebook-invalid-history", version, map[string]any{"enabled": true})
	if reenabled.Code != http.StatusUnprocessableEntity {
		t.Fatalf("re-enable invalid historical expression status = %d, want 422: %s", reenabled.Code, reenabled.Body.String())
	}
	unknownTarget := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/rulebook-valid-target", version, map[string]any{"target_group_id": domain.MustNewUUIDv7()})
	if unknownTarget.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown stable target group status = %d, want 422: %s", unknownTarget.Code, unknownTarget.Body.String())
	}
	final := rulebookWorkspace(t, router)
	if rulebookVersion(t, final) != version || findRule("rulebook-invalid-history")["enabled"] != false {
		t.Fatalf("rejected edits changed workspace: %#v", final)
	}
	for _, raw := range final["policy_rules"].([]any) {
		if rule := raw.(map[string]any); rule["id"] == "rulebook-valid-target" && rule["builtin_target"] != "DIRECT" {
			t.Fatalf("invalid stable target mutated the rule: %#v", rule)
		}
	}
}

func TestRulebookConcurrentRoutersCompareSameSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rulebook.sqlite")
	cfg := sqlite.Config{Path: path, BusyTimeout: 5 * time.Second, ForeignKeys: true, WALMode: true, MaxOpenConns: 1, MaxIdleConns: 1}
	db1, err := sqlite.OpenAndMigrate(context.Background(), cfg)
	if err != nil {
		t.Fatalf("open isolated file SQLite: %v", err)
	}
	t.Cleanup(func() { _ = db1.Close() })
	db2, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatalf("open second isolated SQLite pool: %v", err)
	}
	t.Cleanup(func() { _ = db2.Close() })
	rev := &domain.ConfigurationRevision{ID: "rulebook-race-revision", ContentDigest: "race-fixture", State: domain.RevisionStateActive, CreatedAt: domain.NowUTC()}
	if err := sqlite.NewRevisionRepository(db1).CreateActive(context.Background(), rev); err != nil {
		t.Fatalf("create active revision: %v", err)
	}
	router1, _ := setupPolicyTestRouter(t, db1)
	router2, _ := setupPolicyTestRouter(t, db2)
	version := rulebookVersion(t, rulebookWorkspace(t, router1))
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for i, router := range []http.Handler{router1, router2} {
		go func(i int, router http.Handler) {
			ready.Done()
			<-start
			results <- rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", version, map[string]any{
				"kind": "policy", "expression": fmt.Sprintf("DOMAIN-SUFFIX,race-%d.invalid", i), "builtin_target": "DIRECT", "placement": map[string]any{"kind": "end"},
			})
		}(i, router)
	}
	ready.Wait()
	close(start)
	first, second := <-results, <-results
	statuses := []int{first.Code, second.Code}
	successes, conflicts := 0, 0
	for _, status := range statuses {
		if status == http.StatusCreated {
			successes++
		} else if status == http.StatusConflict {
			conflicts++
		} else {
			t.Fatalf("concurrent rule writes returned unexpected status %d", status)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("same-snapshot concurrent writes statuses = %v, want one 201 and one 409", statuses)
	}
}

func TestRulebookPlacementIsAtomicAndUsesStableReferences(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router := rulebookRouterWithActiveRevision(t, db)
	version := rulebookVersion(t, rulebookWorkspace(t, router))
	create := func(expr string, placement map[string]any) string {
		t.Helper()
		p := map[string]any{"kind": "policy", "expression": expr, "builtin_target": "DIRECT", "placement": placement}
		rec := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", version, p)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create placement %v: %d %s", placement, rec.Code, rec.Body.String())
		}
		data := rulebookData(t, rec)
		id, _ := data["id"].(string)
		if id == "" {
			t.Fatalf("created response lacks stable rule ID: %#v", data)
		}
		version = rulebookVersion(t, rulebookWorkspace(t, router))
		return id
	}
	first := create("DOMAIN-SUFFIX,first.invalid", map[string]any{"kind": "end"})
	last := create("DOMAIN-SUFFIX,last.invalid", map[string]any{"kind": "end"})
	middle := create("DOMAIN-SUFFIX,middle.invalid", map[string]any{"kind": "before", "reference_id": last})
	afterFirst := create("DOMAIN-SUFFIX,after-first.invalid", map[string]any{"kind": "after", "reference_id": first})
	data := rulebookWorkspace(t, router)
	var ids []string
	for _, raw := range data["policy_rules"].([]any) {
		ids = append(ids, raw.(map[string]any)["id"].(string))
	}
	if !reflect.DeepEqual(ids, []string{first, afterFirst, middle, last}) {
		t.Fatalf("placement order = %v, want [%s %s %s %s]", ids, first, afterFirst, middle, last)
	}

	before := rulebookVersion(t, data)
	revisionID := data["revision_id"].(string)
	for _, badOrder := range [][]string{{first, middle, last}, {first, middle, middle, last}} {
		rec := rulebookRequest(t, router, http.MethodPut, "/api/v1/policies/rules/reorder", before, map[string]any{
			"revision_id": revisionID, "order": badOrder,
		})
		if rec.Code < 400 || rec.Code >= 500 {
			t.Fatalf("incomplete/duplicate full reorder accepted: %d %s", rec.Code, rec.Body.String())
		}
	}
	if _, err := db.Exec(`CREATE TRIGGER rulebook_reorder_abort BEFORE UPDATE ON policy_rules BEGIN SELECT RAISE(ABORT, 'fixture reorder abort'); END`); err != nil {
		t.Fatalf("install isolated rollback trigger: %v", err)
	}
	failedCreate := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", before, map[string]any{
		"kind": "policy", "expression": "DOMAIN-SUFFIX,rollback-create.invalid", "builtin_target": "DIRECT",
		"placement": map[string]any{"kind": "after", "reference_id": first},
	})
	if failedCreate.Code != http.StatusInternalServerError {
		t.Fatalf("triggered placement create status = %d, want 500: %s", failedCreate.Code, failedCreate.Body.String())
	}
	if _, err := db.Exec(`DROP TRIGGER rulebook_reorder_abort`); err != nil {
		t.Fatalf("remove isolated rollback trigger: %v", err)
	}
	rollback := rulebookWorkspace(t, router)
	var rollbackIDs []string
	for _, raw := range rollback["policy_rules"].([]any) {
		rollbackIDs = append(rollbackIDs, raw.(map[string]any)["id"].(string))
	}
	if !reflect.DeepEqual(rollbackIDs, ids) || rulebookVersion(t, rollback) != before {
		t.Fatalf("failed create/placement left side effects: ids=%v version=%q", rollbackIDs, rulebookVersion(t, rollback))
	}
	invalid := []map[string]any{
		{"kind": "before"},
		{"kind": "unknown"},
		{"kind": "before", "reference_id": middle}, // self-reference is invalid on update
	}
	for i, placement := range invalid[:2] {
		rec := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", before, map[string]any{
			"kind": "policy", "expression": fmt.Sprintf("DOMAIN,bad-%d.invalid", i), "builtin_target": "DIRECT", "placement": placement,
		})
		if rec.Code < 400 || rec.Code >= 500 {
			t.Fatalf("invalid placement accepted: %d %s", rec.Code, rec.Body.String())
		}
	}
	unknownReference := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", before, map[string]any{
		"kind": "policy", "expression": "DOMAIN,unknown-reference.invalid", "builtin_target": "DIRECT", "placement": map[string]any{"kind": "after", "reference_id": "missing-rule-id"},
	})
	if unknownReference.Code < 400 || unknownReference.Code >= 500 {
		t.Fatalf("unknown placement reference accepted: %d %s", unknownReference.Code, unknownReference.Body.String())
	}
	positionAndPlacement := rulebookRequest(t, router, http.MethodPost, "/api/v1/policies/rules", before, map[string]any{
		"kind": "policy", "expression": "DOMAIN,conflicting-placement.invalid", "builtin_target": "DIRECT", "position": 0, "placement": map[string]any{"kind": "end"},
	})
	if positionAndPlacement.Code < 400 || positionAndPlacement.Code >= 500 {
		t.Fatalf("position and placement were both accepted: %d %s", positionAndPlacement.Code, positionAndPlacement.Body.String())
	}
	self := rulebookRequest(t, router, http.MethodPatch, "/api/v1/policies/rules/"+middle, before, map[string]any{
		"placement": invalid[2],
	})
	if self.Code < 400 || self.Code >= 500 {
		t.Fatalf("self placement accepted: %d %s", self.Code, self.Body.String())
	}
	after := rulebookWorkspace(t, router)
	if got := rulebookVersion(t, after); got != before {
		t.Fatalf("rejected placement changed workspace version: %q to %q", before, got)
	}
	var afterIDs []string
	for _, raw := range after["policy_rules"].([]any) {
		afterIDs = append(afterIDs, raw.(map[string]any)["id"].(string))
	}
	if !reflect.DeepEqual(afterIDs, ids) {
		t.Fatalf("rejected placements changed persisted order: %v", afterIDs)
	}
}
