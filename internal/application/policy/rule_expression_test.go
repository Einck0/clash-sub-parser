package policy_test

import (
	"context"
	"reflect"
	"testing"

	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestPolicyService_RuleValueAdmissionDoesNotMutateRejectedWrites(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)
	svc := policy.NewService(repo, sqlite.NewRevisionRepository(db), sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db))
	active, err := svc.EnsureActiveRevision(ctx)
	if err != nil || active == nil {
		t.Fatalf("active revision setup: %v", err)
	}
	valid, err := createPolicyRule(t, svc, ctx, policy.CreatePolicyRuleCommand{
		RevisionID: active.ID, Expression: "DOMAIN-SUFFIX,例子.测试", BuiltinTarget: "DIRECT",
	})
	if err != nil {
		t.Fatalf("valid Unicode create: %v", err)
	}
	before, err := repo.GetPolicyRule(ctx, valid.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, expr := range []string{"", "   ", "DOMAIN,", "DOMAIN-SUFFIX,", "DOMAIN,   ", "DOMAIN-SUFFIX,\t\u3000", "DOMAIN,exam ple.org", "DOMAIN-SUFFIX,例子.\u3000测试"} {
		t.Run(expr, func(t *testing.T) {
			disabled := false
			_, err := createPolicyRule(t, svc, ctx, policy.CreatePolicyRuleCommand{
				RevisionID: active.ID, Expression: expr, BuiltinTarget: "DIRECT", Enabled: &disabled,
			})
			if diagnostic, ok := domain.AsDomainError(err); !ok || diagnostic.Code != "invalid_expression" {
				t.Fatalf("invalid disabled create was not rejected: %v", err)
			}
			name := "must not persist"
			_, err = updatePolicyRule(t, svc, ctx, policy.UpdatePolicyRuleCommand{ID: valid.ID, Expression: &expr, Name: &name, Enabled: &disabled})
			if diagnostic, ok := domain.AsDomainError(err); !ok || diagnostic.Code != "invalid_expression" {
				t.Fatalf("invalid disabled update was not rejected: %v", err)
			}
			list, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: active.ID})
			if err != nil || len(list.PolicyRules) != 1 {
				t.Fatalf("rejected create changed rule collection: %+v, %v", list, err)
			}
			after, err := repo.GetPolicyRule(ctx, valid.ID)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("rejected update changed saved rule: before=%+v after=%+v err=%v", before, after, err)
			}
		})
	}
	corrected := "DOMAIN,bücher.example,extended-matching"
	if _, err := updatePolicyRule(t, svc, ctx, policy.UpdatePolicyRuleCommand{ID: valid.ID, Expression: &corrected}); err != nil {
		t.Fatalf("valid correction rejected: %v", err)
	}
	stored, err := repo.GetPolicyRule(ctx, valid.ID)
	if err != nil || stored.Expression != corrected {
		t.Fatalf("valid correction not preserved: %+v, %v", stored, err)
	}
}

func TestPolicyService_HistoricalEmptyRuleCanOnlyBeQuarantinedOrCorrected(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	repo := sqlite.NewPolicyRepository(db)
	svc := policy.NewService(repo, sqlite.NewRevisionRepository(db), sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db))
	active, err := svc.EnsureActiveRevision(ctx)
	if err != nil || active == nil {
		t.Fatalf("active revision setup: %v", err)
	}
	legacy := &domain.PolicyRule{ID: domain.MustNewUUIDv7(), RevisionID: active.ID, Expression: "DOMAIN-SUFFIX,", BuiltinTarget: "DIRECT", Enabled: true}
	version, err := repo.GetPolicyRuleSetVersion(ctx, active.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreatePolicyRuleCAS(ctx, legacy, version); err != nil {
		t.Fatal(err)
	}
	disabled, enabled := false, true
	if _, err := updatePolicyRule(t, svc, ctx, policy.UpdatePolicyRuleCommand{ID: legacy.ID, Enabled: &disabled}); err != nil {
		t.Fatalf("safe disable rejected: %v", err)
	}
	if _, err := updatePolicyRule(t, svc, ctx, policy.UpdatePolicyRuleCommand{ID: legacy.ID, Enabled: &enabled}); err == nil {
		t.Fatal("enabled an invalid historical expression")
	}
	if _, err := updatePolicyRule(t, svc, ctx, policy.UpdatePolicyRuleCommand{ID: legacy.ID, Expression: &legacy.Expression, Enabled: &disabled}); err == nil {
		t.Fatal("accepted a submitted invalid expression while disabled")
	}
	stored, err := repo.GetPolicyRule(ctx, legacy.ID)
	if err != nil || stored.Enabled || stored.Expression != legacy.Expression {
		t.Fatalf("quarantine changed after rejected writes: %+v, %v", stored, err)
	}
	corrected := "DOMAIN-SUFFIX,例子.测试"
	if _, err := updatePolicyRule(t, svc, ctx, policy.UpdatePolicyRuleCommand{ID: legacy.ID, Expression: &corrected, Enabled: &enabled}); err != nil {
		t.Fatalf("correction with enable rejected: %v", err)
	}
	stored, err = repo.GetPolicyRule(ctx, legacy.ID)
	if err != nil || !stored.Enabled || stored.Expression != corrected {
		t.Fatalf("corrected rule not saved: %+v, %v", stored, err)
	}
}
