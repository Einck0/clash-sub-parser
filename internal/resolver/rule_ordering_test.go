package resolver_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
)

func TestResolver_PreservesEffectiveRuleOrderInOutputAndDigests(t *testing.T) {
	input := resolver.ResolveInput{
		AsOf: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC),
		PolicyRules: []domain.PolicyRule{
			{ID: "first", Category: "default", Expression: "DOMAIN,first.test", BuiltinTarget: "DIRECT", Position: 10, Enabled: true},
			{ID: "second", Expression: "DOMAIN,second.test", BuiltinTarget: "REJECT", Position: 0, Enabled: true},
		},
	}
	first, err := resolver.New().Resolve(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Rules) != 2 || first.Rules[0].ID != "first" || first.Rules[1].ID != "second" {
		t.Fatalf("resolver reinterpreted row labels/positions: %+v", first.Rules)
	}
	input.PolicyRules[0], input.PolicyRules[1] = input.PolicyRules[1], input.PolicyRules[0]
	second, err := resolver.New().Resolve(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if second.Rules[0].ID != "second" || first.InputDigest == second.InputDigest || first.SnapshotDigest == second.SnapshotDigest {
		t.Fatal("effective rule reorder did not change output and both digests")
	}
}
