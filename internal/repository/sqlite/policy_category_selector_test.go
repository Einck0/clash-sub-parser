package sqlite_test

import (
	"context"
	"reflect"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestPolicyRuleCategorySelectorUsesStableIDThenLegacyNameScope(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)
	if _, err := db.ExecContext(ctx, `INSERT INTO configuration_revisions (id, state, content_digest, created_at) VALUES ('selector-revision', 'active', 'selector-fixture', CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	for _, category := range []struct {
		id, name  string
		sortOrder int
	}{
		{"selector-a", "selector-name", 10},
		{"selector-name", "collision-other", 20},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO rule_categories (id, name, sort_order) VALUES (?, ?, ?)`, category.id, category.name, category.sortOrder); err != nil {
			t.Fatalf("insert selector category %s: %v", category.id, err)
		}
	}
	fixtures := []struct {
		id, categoryID, category string
		position                 int
	}{
		{"explicit-a-stale-text", "selector-a", "collision-other", 0},
		{"legacy-a-name", "", "selector-name", 1},
		{"explicit-b-stale-text", "selector-name", "selector-name", 0},
		{"legacy-b-name", "", "collision-other", 1},
		{"explicit-a-orphan-text", "selector-a", "orphan-name", 2},
		{"legacy-orphan-name", "", "orphan-name", 3},
	}
	for _, rule := range fixtures {
		if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category_id, category, builtin_target, expression, position, enabled) VALUES (?, 'selector-revision', NULLIF(?, ''), ?, 'DIRECT', 'DOMAIN-SUFFIX,selector-fixture.invalid', ?, 1)`, rule.id, rule.categoryID, rule.category, rule.position); err != nil {
			t.Fatalf("insert selector rule %s: %v", rule.id, err)
		}
	}
	// An empty category_id is a historical representation that bypasses today's
	// FK constraint. Disable it only while constructing this isolated fixture.
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category_id, category, builtin_target, expression, position, enabled) VALUES ('legacy-a-empty-id', 'selector-revision', '', 'selector-name', 'DIRECT', 'DOMAIN-SUFFIX,selector-fixture.invalid', 3, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}

	ids := func(rules []domain.PolicyRule) []string {
		result := make([]string, len(rules))
		for i, rule := range rules {
			result[i] = rule.ID
		}
		return result
	}
	selectorA, err := repo.ListPolicyRulesByCategory(ctx, "selector-revision", "selector-a")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ids(selectorA), []string{"explicit-a-stale-text", "legacy-a-name", "explicit-a-orphan-text", "legacy-a-empty-id"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("selector-a IDs = %v, want %v", got, want)
	}
	selectorB, err := repo.ListPolicyRulesByCategory(ctx, "selector-revision", "selector-name")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ids(selectorB), []string{"explicit-b-stale-text", "legacy-b-name"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("selector-name IDs = %v, want %v", got, want)
	}
	orphan, err := repo.ListPolicyRulesByCategory(ctx, "selector-revision", "orphan-name")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ids(orphan), []string{"legacy-orphan-name"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("orphan-name IDs = %v, want %v; explicit IDs must not fall back by text", got, want)
	}
}

func TestPolicyRuleCategorySelectorAndReorderShareExactScope(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)
	if _, err := db.ExecContext(ctx, `INSERT INTO configuration_revisions (id, state, content_digest, created_at) VALUES ('selector-reorder-revision', 'active', 'selector-reorder-fixture', CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	for _, category := range []struct{ id, name string }{
		{"selector-a", "selector-name"},
		{"selector-name", "collision-other"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO rule_categories (id, name, sort_order) VALUES (?, ?, 10)`, category.id, category.name); err != nil {
			t.Fatalf("insert reorder category %s: %v", category.id, err)
		}
	}
	for _, rule := range []struct {
		id, categoryID, category string
		position                 int
	}{
		{"reorder-a-explicit", "selector-a", "collision-other", 0},
		{"reorder-a-legacy", "", "selector-name", 1},
		{"reorder-b-explicit", "selector-name", "selector-name", 0},
		{"reorder-b-legacy", "", "collision-other", 1},
		{"reorder-outside", "selector-a", "unrelated", 2},
		{"reorder-orphan", "", "orphan-name", 4},
		{"reorder-orphan-second", "", "orphan-name", 5},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category_id, category, builtin_target, expression, position, enabled) VALUES (?, 'selector-reorder-revision', NULLIF(?, ''), ?, 'DIRECT', 'DOMAIN-SUFFIX,reorder-fixture.invalid', ?, 1)`, rule.id, rule.categoryID, rule.category, rule.position); err != nil {
			t.Fatalf("insert reorder rule %s: %v", rule.id, err)
		}
	}
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category_id, category, builtin_target, expression, position, enabled) VALUES ('reorder-a-empty-id', 'selector-reorder-revision', '', 'selector-name', 'DIRECT', 'DOMAIN-SUFFIX,reorder-fixture.invalid', 3, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReorderPolicyRules(ctx, "selector-reorder-revision", "selector-a", []string{"reorder-a-legacy", "reorder-a-explicit", "reorder-outside", "reorder-a-empty-id"}); err != nil {
		t.Fatalf("reorder selector-a scope: %v", err)
	}
	if err := repo.ReorderPolicyRules(ctx, "selector-reorder-revision", "selector-name", []string{"reorder-b-legacy", "reorder-b-explicit"}); err != nil {
		t.Fatalf("reorder selector-name scope: %v", err)
	}
	if err := repo.ReorderPolicyRules(ctx, "selector-reorder-revision", "orphan-name", []string{"reorder-orphan-second", "reorder-orphan"}); err != nil {
		t.Fatalf("reorder orphan-name scope: %v", err)
	}
	read := func(selector string) []domain.PolicyRule {
		t.Helper()
		rules, err := repo.ListPolicyRulesByCategory(ctx, "selector-reorder-revision", selector)
		if err != nil {
			t.Fatal(err)
		}
		return rules
	}
	if got := read("selector-a"); len(got) != 4 || got[0].ID != "reorder-a-legacy" || got[0].Position != 0 || got[1].ID != "reorder-a-explicit" || got[1].Position != 1 || got[2].ID != "reorder-outside" || got[2].Position != 2 || got[3].ID != "reorder-a-empty-id" || got[3].Position != 3 {
		t.Fatalf("selector-a reordered readback = %+v", got)
	}
	if got := read("selector-name"); len(got) != 2 || got[0].ID != "reorder-b-legacy" || got[0].Position != 0 || got[1].ID != "reorder-b-explicit" || got[1].Position != 1 {
		t.Fatalf("selector-name reordered readback = %+v", got)
	}
	if got := read("orphan-name"); len(got) != 2 || got[0].ID != "reorder-orphan-second" || got[0].Position != 0 || got[1].ID != "reorder-orphan" || got[1].Position != 1 {
		t.Fatalf("orphan-name reordered readback = %+v", got)
	}
	all, err := repo.ListPolicyRules(ctx, "selector-reorder-revision")
	if err != nil {
		t.Fatal(err)
	}
	var orderedIDs []string
	for _, rule := range all {
		orderedIDs = append(orderedIDs, rule.ID)
		if rule.ID == "reorder-outside" && rule.Position != 2 {
			t.Fatalf("reorder changed an unsubmitted rule: %+v", rule)
		}
	}
	wantOrder := []string{"reorder-a-legacy", "reorder-b-legacy", "reorder-a-explicit", "reorder-b-explicit", "reorder-outside", "reorder-a-empty-id", "reorder-orphan-second", "reorder-orphan"}
	if !reflect.DeepEqual(orderedIDs, wantOrder) {
		t.Fatalf("full ordered readback = %v, want %v", orderedIDs, wantOrder)
	}
}

func TestPolicyRuleCategoryRenameDeleteAndRecreatePreserveSelectorIdentity(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)
	if _, err := db.ExecContext(ctx, `INSERT INTO configuration_revisions (id, state, content_digest, created_at) VALUES ('selector-lifecycle-revision', 'active', 'selector-lifecycle-fixture', CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	for _, category := range []struct{ id, name string }{
		{"selector-a", "selector-name"},
		{"selector-name", "collision-other"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO rule_categories (id, name, sort_order) VALUES (?, ?, 10)`, category.id, category.name); err != nil {
			t.Fatalf("insert lifecycle category %s: %v", category.id, err)
		}
	}
	for _, rule := range []struct{ id, categoryID, category string }{
		{"lifecycle-explicit-a", "selector-a", "collision-other"},
		{"lifecycle-legacy-a", "", "selector-name"},
		{"lifecycle-explicit-b", "selector-name", "selector-name"},
		{"lifecycle-legacy-b", "", "collision-other"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO policy_rules (id, revision_id, category_id, category, builtin_target, expression, position, enabled) VALUES (?, 'selector-lifecycle-revision', NULLIF(?, ''), ?, 'DIRECT', 'DOMAIN-SUFFIX,lifecycle-fixture.invalid', 0, 1)`, rule.id, rule.categoryID, rule.category); err != nil {
			t.Fatalf("insert lifecycle rule %s: %v", rule.id, err)
		}
	}
	category, err := repo.GetRuleCategory(ctx, "selector-a")
	if err != nil {
		t.Fatal(err)
	}
	category.Name = "selector-renamed"
	if err := repo.UpdateRuleCategory(ctx, category); err != nil {
		t.Fatalf("rename selector category: %v", err)
	}
	var promoted int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE category_id = 'selector-a' AND category = 'selector-renamed'`).Scan(&promoted); err != nil || promoted != 2 {
		t.Fatalf("renamed stable category links=%d err=%v, want 2", promoted, err)
	}
	if err := repo.DeleteRuleCategory(ctx, "selector-a"); err != nil {
		t.Fatalf("delete selector category: %v", err)
	}
	var detached, retainedB int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE id IN ('lifecycle-explicit-a', 'lifecycle-legacy-a') AND category_id IS NULL AND category = ''`).Scan(&detached); err != nil || detached != 2 {
		t.Fatalf("deleted category links=%d err=%v, want two detached rows", detached, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE category_id = 'selector-name' OR (category_id IS NULL AND category = 'collision-other')`).Scan(&retainedB); err != nil || retainedB != 2 {
		t.Fatalf("unrelated category links=%d err=%v, want 2 retained rows", retainedB, err)
	}
	if err := repo.CreateRuleCategory(ctx, &domain.RuleCategory{ID: "selector-recreated", Name: "selector-renamed", SortOrder: 10}); err != nil {
		t.Fatalf("recreate selector category: %v", err)
	}
	recreated, err := repo.ListPolicyRulesByCategory(ctx, "selector-lifecycle-revision", "selector-recreated")
	if err != nil {
		t.Fatal(err)
	}
	if len(recreated) != 0 {
		t.Fatalf("same-name category recreation reassociated detached rules: %+v", recreated)
	}
}
