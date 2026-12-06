package sqlite_test

import (
	"context"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func seedPolicyRule(t *testing.T, repo domain.PolicyRepository, ctx context.Context, rule *domain.PolicyRule) {
	t.Helper()
	version, err := repo.GetPolicyRuleSetVersion(ctx, rule.RevisionID)
	if err != nil {
		t.Fatalf("read policy rule version: %v", err)
	}
	if err := repo.CreatePolicyRuleCAS(ctx, rule, version); err != nil {
		t.Fatalf("seed policy rule: %v", err)
	}
}

func seedRuleCategory(t *testing.T, repo domain.PolicyRepository, ctx context.Context, category *domain.RuleCategory) {
	t.Helper()
	version, err := repo.GetRuleCategorySetVersion(ctx)
	if err != nil {
		t.Fatalf("read category version: %v", err)
	}
	if err := repo.CreateRuleCategoryCAS(ctx, category, version); err != nil {
		t.Fatalf("seed rule category: %v", err)
	}
}
func TestPolicyCASCategorySnapshotAndMutationRollback(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)

	categories, version, err := repo.ListRuleCategoriesWithVersion(ctx)
	if err != nil || len(categories) != 14 || version != 1 {
		t.Fatalf("category snapshot = (%d categories, version %d), err = %v", len(categories), version, err)
	}
	if err := repo.CreateRuleCategoryCAS(ctx, &domain.RuleCategory{ID: "cas-atomic", Name: "Atomic", SortOrder: 150}, version); err != nil {
		t.Fatal(err)
	}
	staleCategories, staleVersion, err := repo.ListRuleCategoriesWithVersion(ctx)
	if err != nil || staleVersion != 2 || len(staleCategories) != 15 {
		t.Fatalf("updated category snapshot = (%d categories, version %d), err = %v", len(staleCategories), staleVersion, err)
	}

	current, err := repo.GetRuleCategorySetVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rule_categories`).Scan(new(int)); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateRuleCategoryCAS(ctx, &domain.RuleCategory{ID: "unsafe", Name: "Unsafe"}, version); err == nil {
		t.Fatal("stale category mutation unexpectedly succeeded")
	}
	if got, err := repo.GetRuleCategorySetVersion(ctx); err != nil || got != current {
		t.Fatalf("legacy category mutation changed token: version=%d err=%v", got, err)
	}
}

func TestPolicyCASDeleteReorderAndBackfillRollback(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)
	revisionID := domain.MustNewUUIDv7()
	if _, err := db.ExecContext(ctx, `INSERT INTO configuration_revisions (id, state, content_digest, created_at) VALUES (?, 'active', 'cas-rollback', CURRENT_TIMESTAMP)`, revisionID); err != nil {
		t.Fatal(err)
	}
	rule := &domain.PolicyRule{ID: domain.MustNewUUIDv7(), RevisionID: revisionID, BuiltinTarget: "DIRECT", Expression: "MATCH", Enabled: true}
	if err := repo.CreatePolicyRuleCAS(ctx, rule, 1); err != nil {
		t.Fatal(err)
	}
	version, err := repo.GetPolicyRuleSetVersion(ctx, revisionID)
	if err != nil || version != 2 {
		t.Fatalf("rule version = %d, err = %v", version, err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_policy_delete BEFORE DELETE ON policy_rules BEGIN SELECT RAISE(ABORT, 'delete blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeletePolicyRuleCAS(ctx, rule.ID, version); err == nil {
		t.Fatal("delete trigger did not abort CAS mutation")
	}
	if got, err := repo.GetPolicyRuleSetVersion(ctx, revisionID); err != nil || got != version {
		t.Fatalf("delete failure advanced token: version=%d err=%v", got, err)
	}
	if _, err := repo.GetPolicyRule(ctx, rule.ID); err != nil {
		t.Fatalf("delete failure removed rule: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER reject_policy_delete`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_policy_position BEFORE UPDATE OF position ON policy_rules BEGIN SELECT RAISE(ABORT, 'reorder blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReorderPolicyRulesCAS(ctx, revisionID, "", []string{rule.ID}, version); err == nil {
		t.Fatal("reorder trigger did not abort CAS mutation")
	}
	if got, err := repo.GetPolicyRuleSetVersion(ctx, revisionID); err != nil || got != version {
		t.Fatalf("reorder failure advanced token: version=%d err=%v", got, err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER reject_policy_position`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_policy_insert BEFORE INSERT ON policy_rules BEGIN SELECT RAISE(ABORT, 'backfill blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.BackfillRulesCAS(ctx, revisionID, "/nonexistent/cas.db", version); err == nil {
		t.Fatal("backfill trigger did not abort CAS mutation")
	}
	if got, err := repo.GetPolicyRuleSetVersion(ctx, revisionID); err != nil || got != version {
		t.Fatalf("backfill failure advanced token: version=%d err=%v", got, err)
	}
	if _, err := repo.GetPolicyRule(ctx, rule.ID); err != nil {
		t.Fatalf("backfill failure changed existing rules: %v", err)
	}
}

func TestPolicyCASVersionsRejectStaleRuleAndCategoryWrites(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)

	revisionID := domain.MustNewUUIDv7()
	if _, err := db.ExecContext(ctx, `INSERT INTO configuration_revisions (id, state, content_digest, created_at) VALUES (?, 'active', 'cas-test', CURRENT_TIMESTAMP)`, revisionID); err != nil {
		t.Fatal(err)
	}

	version, err := repo.GetPolicyRuleSetVersion(ctx, revisionID)
	if err != nil || version != 1 {
		t.Fatalf("initial rule version = %d, err = %v", version, err)
	}
	rule := &domain.PolicyRule{
		ID:            domain.MustNewUUIDv7(),
		RevisionID:    revisionID,
		BuiltinTarget: "DIRECT",
		Expression:    "DOMAIN,cas.example",
		Enabled:       true,
	}
	if err := repo.CreatePolicyRuleCAS(ctx, rule, version); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	current, err := repo.GetPolicyRuleSetVersion(ctx, revisionID)
	if err != nil || current != 2 {
		t.Fatalf("rule version after create = %d, err = %v", current, err)
	}

	rule.Name = "stale overwrite"
	if err := repo.UpdatePolicyRuleCAS(ctx, rule, version); err == nil {
		t.Fatal("stale rule update unexpectedly succeeded")
	} else {
		de, ok := domain.AsDomainError(err)
		if !ok || de.Code != "policy_cas_conflict" || de.CurrentVersion == nil || *de.CurrentVersion != 2 {
			t.Fatalf("unexpected rule conflict: %v", err)
		}
	}
	stored, err := repo.GetPolicyRule(ctx, rule.ID)
	if err != nil || stored.Name != "" {
		t.Fatalf("stale rule update changed stored data: %+v, %v", stored, err)
	}

	rule.Name = "missing token overwrite"
	if err := repo.UpdatePolicyRuleCAS(ctx, rule, 0); err == nil {
		t.Fatal("rule update without a token unexpectedly succeeded")
	} else {
		de, ok := domain.AsDomainError(err)
		if !ok || de.Category != domain.CategoryConflict || de.CurrentVersion == nil || *de.CurrentVersion != 2 || de.ExpectedVersion == nil || *de.ExpectedVersion != 0 {
			t.Fatalf("unexpected missing-token conflict: %v", err)
		}
	}
	stored, err := repo.GetPolicyRule(ctx, rule.ID)
	if err != nil || stored.Name != "" {
		t.Fatalf("missing-token rule update changed stored data: %+v, %v", stored, err)
	}

	categoryVersion, err := repo.GetRuleCategorySetVersion(ctx)
	if err != nil || categoryVersion != 1 {
		t.Fatalf("initial category version = %d, err = %v", categoryVersion, err)
	}
	category := &domain.RuleCategory{ID: "cas-category", Name: "CAS", SortOrder: 1}
	if err := repo.CreateRuleCategoryCAS(ctx, category, categoryVersion); err != nil {
		t.Fatalf("create category: %v", err)
	}
	category.Name = "stale category overwrite"
	if err := repo.UpdateRuleCategoryCAS(ctx, category, categoryVersion); err == nil {
		t.Fatal("stale category update unexpectedly succeeded")
	} else {
		de, ok := domain.AsDomainError(err)
		if !ok || de.Code != "policy_cas_conflict" || de.CurrentVersion == nil || *de.CurrentVersion != 2 {
			t.Fatalf("unexpected category conflict: %v", err)
		}
	}
}
