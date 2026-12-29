package policy

import (
	"context"
	"slices"
	"strings"

	"clash-sub-parser/internal/domain"
)

func (s *Service) normalizeRuleCategory(ctx context.Context, rule *domain.PolicyRule) error {
	if rule.CategoryID == "" {
		return nil
	}
	category, err := s.policyRepo.GetRuleCategory(ctx, rule.CategoryID)
	if err != nil {
		return err
	}
	rule.Category = category.Name
	return nil
}

func (s *Service) validateStoredRuleTarget(ctx context.Context, rule *domain.PolicyRule) error {
	if rule.BuiltinTarget != "" {
		if rule.TargetGroupID != "" {
			return domain.NewValidationError("ambiguous_rule_target", "specify exactly one target")
		}
		switch rule.BuiltinTarget {
		case "DIRECT", "REJECT", "REJECT-DROP", "PASS":
			return nil
		default:
			return domain.NewValidationError("invalid_builtin_target", "invalid built-in target")
		}
	}
	if rule.TargetGroupID == "" {
		return domain.NewValidationError("missing_rule_target", "a target is required")
	}
	if _, err := s.policyRepo.GetGroupByID(ctx, rule.TargetGroupID); err != nil {
		if de, ok := domain.AsDomainError(err); ok && de.Category == domain.CategoryNotFound {
			return domain.NewValidationError("target_group_not_found", "target group does not exist")
		}
		return err
	}
	return nil
}

func validatePlacement(p *RulePlacement) error {
	if p == nil {
		return nil
	}
	switch p.Kind {
	case "end":
		if p.ReferenceID == "" {
			return nil
		}
	case "before", "after":
		if strings.TrimSpace(p.ReferenceID) != "" {
			return nil
		}
	}
	return domain.NewValidationError("invalid_rule_placement", "specify end or before/after a reference rule")
}

// placeRule runs after insertion/update but before the writer transaction commits.
// Read the same complete order as publication. Different categories can share a
// weight, so reindex that weight together to preserve every other relative pair.
func (s *Service) placeRule(ctx context.Context, rule *domain.PolicyRule, p *RulePlacement) error {
	categories, err := s.policyRepo.ListRuleCategories(ctx)
	if err != nil {
		return err
	}
	rules, err := s.policyRepo.ListPolicyRules(ctx, rule.RevisionID)
	if err != nil {
		return err
	}
	ids := categoryNames(categories)
	weights := make(map[string]int, len(categories))
	for _, c := range categories {
		weights[c.ID] = c.SortOrder
	}
	weight := func(id string) int {
		if w, ok := weights[id]; ok {
			return w
		}
		return 999999 // readPolicyRules: SQL fallback for an uncategorized rule
	}
	destination := effectiveCategory(*rule, ids)
	if p.ReferenceID == rule.ID {
		return domain.NewValidationError("invalid_rule_placement", "a rule cannot reference itself")
	}
	order := make([]string, 0, len(rules))
	pos := -1
	for _, other := range rules {
		category := effectiveCategory(other, ids)
		if other.ID == rule.ID || weight(category) != weight(destination) {
			continue
		}
		if category == destination {
			if p.Kind == "end" {
				pos = len(order) + 1
			}
			if other.ID == p.ReferenceID {
				pos = len(order)
				if p.Kind == "after" {
					pos++
				}
			}
		}
		order = append(order, other.ID)
	}
	if pos < 0 {
		if p.Kind != "end" {
			return domain.NewValidationError("invalid_rule_placement", "reference must be an existing rule in the destination category")
		}
		pos = len(order)
	}
	order = slices.Insert(order, pos, rule.ID)
	if err := s.policyRepo.ReorderPolicyRules(ctx, rule.RevisionID, "", order); err != nil {
		return err
	}
	rule.Position = pos
	return nil
}
