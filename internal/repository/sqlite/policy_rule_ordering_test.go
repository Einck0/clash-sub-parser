package sqlite_test

import (
	"context"
	"reflect"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/resolver"
)

func TestPolicyRuleBackfillPreservesConfiguredCategoryOrder(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)
	const revisionID = "custom-seed-order"
	if _, err := db.ExecContext(ctx, `INSERT INTO configuration_revisions (id, state, content_digest, created_at) VALUES (?, 'draft', 'seed-order', CURRENT_TIMESTAMP)`, revisionID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE rule_categories SET sort_order = -1 WHERE id = 'cat-14'`); err != nil {
		t.Fatal(err)
	}
	count, err := sqlite.BackfillPolicyRules(ctx, db, revisionID, "/nonexistent/rule-order-fixture.db")
	if err != nil || count != 470 {
		t.Fatalf("configured category order blocked restoration: %d, %v", count, err)
	}
	rules, err := repo.ListPolicyRules(ctx, revisionID)
	if err != nil || len(rules) != 470 || !domain.IsMatchRule(rules[0].Expression) {
		t.Fatalf("restoration overrode category order: %+v, %v", rules, err)
	}
}

func TestPolicyRuleReadPathsShareConfiguredCategoryOrder(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)
	const revisionID = "rule-order-readback"
	if _, err := db.ExecContext(ctx, `INSERT INTO configuration_revisions (id, state, content_digest, created_at) VALUES (?, 'active', 'readback', CURRENT_TIMESTAMP)`, revisionID); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateRuleCategory(ctx, &domain.RuleCategory{ID: "default-category", Name: "default", SortOrder: 100}); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []domain.PolicyRule{
		{ID: "terminal", Category: "default", Expression: "MATCH", Position: 10},
		{ID: "uncategorized", Expression: "DOMAIN,fixture.test", Position: 0},
	} {
		rule.RevisionID, rule.BuiltinTarget, rule.Enabled = revisionID, "DIRECT", true
		if err := repo.CreatePolicyRule(ctx, &rule); err != nil {
			t.Fatal(err)
		}
	}
	rules, err := repo.ListPolicyRules(ctx, revisionID)
	if err != nil || len(rules) != 2 || rules[0].ID != "terminal" || rules[1].ID != "uncategorized" {
		t.Fatalf("repository changed configured order: %+v, %v", rules, err)
	}
	categorized, err := repo.ListPolicyRulesByCategory(ctx, revisionID, "default")
	if err != nil || len(categorized) != 1 || !reflect.DeepEqual(categorized[0], rules[0]) {
		t.Fatalf("name-only category lookup disagrees: %+v, %v", categorized, err)
	}
	facts, err := sqlite.NewConsistentFactsLoader(db).LoadConsistentFacts(ctx, revisionID, domain.TargetMihomo, domain.NowUTC())
	if err != nil || !reflect.DeepEqual(rules, facts.PolicyRules) {
		t.Fatalf("publication facts order differs from repository: %+v, %v", facts, err)
	}
	snapshot, err := resolver.New().Resolve(ctx, resolver.ResolveInput{PolicyRules: facts.PolicyRules})
	if err != nil || len(snapshot.Rules) != 2 || snapshot.Rules[0].ID != "terminal" || snapshot.Rules[1].ID != "uncategorized" {
		t.Fatalf("publication consumer changed configured MATCH order: %+v, %v", snapshot, err)
	}
}
