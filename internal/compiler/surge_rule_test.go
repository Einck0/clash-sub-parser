package compiler

import (
	"testing"

	"clash-sub-parser/internal/resolver"
)

func TestRenderSurgeRuleLineAllowsEarlyMatch(t *testing.T) {
	line, err := renderSurgeRuleLine(0, resolver.ResolvedRule{
		Expression:      "MATCH",
		TargetGroupName: "Proxy",
	})
	if err != nil {
		t.Fatalf("early MATCH must be renderable without a position restriction: %v", err)
	}
	if line != "FINAL, Proxy" {
		t.Fatalf("rendered early MATCH as %q, want %q", line, "FINAL, Proxy")
	}
}
