package policy

import (
	"fmt"
	"strings"

	"clash-sub-parser/internal/domain"
)

// IsMatchRule checks if a routing rule expression represents a MATCH/FINAL termination catch-all rule.
func IsMatchRule(expr string) bool {
	return domain.IsMatchRule(expr)
}

// SourceEdges projects the same ordered sources used by the resolver and revision digest.
func SourceEdges(groups []domain.NodeGroup) map[string][]domain.GroupEdge {
	edges := make(map[string][]domain.GroupEdge, len(groups))
	for _, group := range groups {
		edges[group.ID] = domain.ProjectSourceEdges(group.Sources)
	}
	return edges
}

// RequiresEvidence reports whether evaluating a filter needs source or probe facts.
func RequiresEvidence(spec *domain.NodeFilterSpec) bool {
	if spec == nil {
		return false
	}
	for _, condition := range spec.Conditions {
		switch condition.Field {
		case domain.FilterFieldSourceSubscriptions,
			domain.FilterFieldProbeVerdict,
			domain.FilterFieldProbeLatencyMS,
			domain.FilterFieldHealthStatus,
			domain.FilterFieldExitRegion,
			domain.FilterFieldPlatformVerdict,
			domain.FilterFieldIPRiskScore,
			domain.FilterFieldIPRiskBand:
			return true
		}
	}
	return false
}

// ValidatePolicyGraph checks topology, references and syntax without restricting rule order.
func ValidatePolicyGraph(
	groups []domain.NodeGroup,
	edges map[string][]domain.GroupEdge,
	policyRules []domain.PolicyRule,
	admissionRules []domain.AdmissionRule,
) error {
	if err := domain.ValidatePolicyTopology(groups, edges, domain.EnabledPolicyRules(policyRules)); err != nil {
		return err
	}
	return ValidateAdmissionRules(admissionRules)
}

// ValidatePolicyRules verifies effective rule syntax and target references.
// Single-record editing constraints are validated before this aggregate check.
func ValidatePolicyRules(rules []domain.PolicyRule, groupSet map[string]bool) error {
	return domain.ValidatePolicyRules(domain.EnabledPolicyRules(rules), groupSet)
}

// policyRuleOrderWarnings explains risks without changing or rejecting the effective order.
func policyRuleOrderWarnings(rules []domain.PolicyRule) []ValidationIssue {
	var issues []ValidationIssue
	first, count := -1, 0
	for i, rule := range rules {
		if domain.IsMatchRule(rule.Expression) {
			if first < 0 {
				first = i
			}
			count++
		}
	}
	if count == 0 && len(rules) > 0 {
		issues = append(issues, ValidationIssue{Code: "missing_match_rule", Severity: "warning", Message: "未配置 MATCH/FINAL 兜底规则；未匹配流量将遵循客户端默认行为。"})
	}
	if first >= 0 && first < len(rules)-1 {
		issues = append(issues, ValidationIssue{Code: "match_not_last", Severity: "warning", RuleID: rules[first].ID, Position: rules[first].Position, Message: "MATCH/FINAL 后仍有规则，这些规则可能无法生效；保存和导出仍保留当前顺序。"})
	}
	if count > 1 {
		issues = append(issues, ValidationIssue{Code: "multiple_match_rules", Severity: "warning", RuleID: rules[first].ID, Position: rules[first].Position, Message: "配置了多条 MATCH/FINAL，较早的兜底可能覆盖后续规则；保存和导出仍保留当前顺序。"})
	}
	return issues
}

// ValidateAdmissionRules checks field constraints on admission rules.
func ValidateAdmissionRules(rules []domain.AdmissionRule) error {
	for _, rule := range rules {
		if strings.TrimSpace(rule.Name) == "" {
			return domain.NewValidationError("invalid_admission_rule_name", "admission rule name cannot be empty")
		}
		if strings.TrimSpace(rule.Expression) == "" {
			return domain.NewValidationError("invalid_expression", "admission rule expression cannot be empty")
		}
		if !rule.Action.IsValid() {
			return domain.NewValidationError("invalid_rule_action", fmt.Sprintf("unsupported rule action: %s", rule.Action))
		}
		if rule.Position < 0 {
			return domain.NewValidationError("invalid_position", "admission rule position must be non-negative")
		}
	}
	return nil
}
