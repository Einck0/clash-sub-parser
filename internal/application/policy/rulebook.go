package policy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

type rulebookVersionKey struct{}

type rulebookAuditKey struct{}
type rulebookAudits struct {
	failures []*domain.AuditEvent
	err      error
}

// WithRulebookVersion distinguishes an absent (legacy) precondition from a
// supplied but empty one. Only the storage snapshot can satisfy this check.
func WithRulebookVersion(ctx context.Context, expected string) context.Context {
	return context.WithValue(ctx, rulebookVersionKey{}, expected)
}

func guardedRulebook(ctx context.Context) bool {
	_, ok := ctx.Value(rulebookVersionKey{}).(string)
	return ok
}

type rulebookSnapshot struct {
	Active     *domain.ConfigurationRevision
	Rules      []domain.PolicyRule
	Categories []domain.RuleCategory
}

func (s *Service) readRulebook(ctx context.Context) (*rulebookSnapshot, error) {
	active, err := s.revisionRepo.GetActive(ctx)
	if err != nil {
		if de, ok := domain.AsDomainError(err); !ok || de.Category != domain.CategoryNotFound {
			return nil, err
		}
		active = nil
	}
	snapshot := &rulebookSnapshot{Active: active}
	if active != nil {
		snapshot.Rules, err = s.policyRepo.ListPolicyRules(ctx, active.ID)
		if err != nil {
			return nil, err
		}
	}
	snapshot.Categories, err = s.policyRepo.ListRuleCategories(ctx)
	if err != nil {
		return nil, err
	}
	return snapshot, nil
}

func (snapshot *rulebookSnapshot) version() (string, error) {
	// Hash the ordered records themselves, not counts or second-resolution timestamps.
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(encoded)), nil
}

func (s *Service) rulebookWorkspace(ctx context.Context, q ListRulesQuery) (*ListRulesResult, error) {
	if q.Kind != "policy" || q.RevisionID != "" || q.CategoryID != "" {
		return nil, domain.NewValidationError("invalid_rulebook_scope", "workspace requires kind=policy and the complete active revision")
	}
	store, ok := s.policyRepo.(domain.RulebookRepository)
	if !ok {
		return nil, domain.NewInternalError("rulebook_unavailable", "consistent rulebook reads unavailable")
	}
	var snapshot *rulebookSnapshot
	if err := store.WithRulebookSnapshot(ctx, false, func(ctx context.Context) error {
		var err error
		snapshot, err = s.readRulebook(ctx)
		return err
	}); err != nil {
		return nil, err
	}
	version, err := snapshot.version()
	if err != nil {
		return nil, err
	}
	categories := categoryViews(snapshot.Categories, snapshot.Rules)
	result := &ListRulesResult{WorkspaceVersion: version, Categories: &categories, PolicyRules: make([]PolicyRuleView, len(snapshot.Rules)), AdmissionRules: []AdmissionRuleView{}, Total: len(snapshot.Rules), Page: q.Page, PageSize: q.PageSize}
	if snapshot.Active != nil {
		result.RevisionID = snapshot.Active.ID
	}
	for i, r := range snapshot.Rules {
		result.PolicyRules[i] = PolicyRuleView(r)
	}
	return result, nil
}

func categoryNames(categories []domain.RuleCategory) map[string]string {
	ids := make(map[string]string, len(categories))
	for _, c := range categories {
		ids[c.Name] = c.ID
	}
	return ids
}

func effectiveCategory(rule domain.PolicyRule, ids map[string]string) string {
	if rule.CategoryID != "" {
		return rule.CategoryID
	}
	return ids[rule.Category]
}

func categoryViews(categories []domain.RuleCategory, rules []domain.PolicyRule) []RuleCategoryView {
	ids := categoryNames(categories)
	counts := make(map[string]int, len(categories))
	for _, r := range rules {
		counts[effectiveCategory(r, ids)]++
	}
	views := make([]RuleCategoryView, len(categories))
	for i, c := range categories {
		views[i] = RuleCategoryView{ID: c.ID, Name: c.Name, SortOrder: c.SortOrder, RuleCount: counts[c.ID], CreatedAt: c.CreatedAt.Format(time.RFC3339), UpdatedAt: c.UpdatedAt.Format(time.RFC3339)}
	}
	return views
}

// Every rulebook mutation, including old clients without a precondition, enters
// the same writer scope before looking up targets, active state or positions.
func (s *Service) writeRulebook(ctx context.Context, revisionID, ruleID string, requireAtomic bool, apply func(context.Context) error) error {
	audits := &rulebookAudits{}
	scoped := context.WithValue(ctx, rulebookAuditKey{}, audits)
	err := s.writeRulebookTransaction(scoped, revisionID, ruleID, requireAtomic, func(ctx context.Context) error {
		err := apply(ctx)
		if audits.err != nil {
			return errors.Join(err, audits.err)
		}
		return err
	})
	// The storage transaction and service mutex are both released here. Failure
	// events describe rejected attempts, not business state to roll back. Use the
	// original context, never the completed transaction or a second held writer.
	for _, event := range audits.failures {
		if auditErr := s.auditRepo.Record(ctx, event); auditErr != nil {
			err = errors.Join(err, fmt.Errorf("persist rulebook failure audit: %w", auditErr))
		}
	}
	return err
}

func (s *Service) writeRulebookTransaction(ctx context.Context, revisionID, ruleID string, requireAtomic bool, apply func(context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	expected, guarded := ctx.Value(rulebookVersionKey{}).(string)
	store, ok := s.policyRepo.(domain.RulebookRepository)
	if !ok {
		if guarded || requireAtomic {
			return domain.NewInternalError("rulebook_unavailable", "atomic rulebook writes unavailable")
		}
		return apply(ctx)
	}
	return store.WithRulebookSnapshot(ctx, true, func(ctx context.Context) error {
		if guarded {
			snapshot, err := s.readRulebook(ctx)
			if err != nil {
				return err
			}
			actual, err := snapshot.version()
			if err != nil {
				return err
			}
			if expected != actual {
				return domain.NewConflictError("rulebook_version_conflict", "the rulebook has changed; reload and review before saving")
			}
			if id := strings.TrimSpace(revisionID); id != "" && (snapshot.Active == nil || id != snapshot.Active.ID) {
				return domain.NewConflictError("rulebook_version_conflict", "the requested revision is not active")
			}
			if ruleID != "" {
				found := false
				for _, r := range snapshot.Rules {
					if r.ID == ruleID {
						found = true
						break
					}
				}
				if !found {
					return domain.NewNotFoundError("rule_not_found", "rule is not in the active revision")
				}
			}
		}
		return apply(ctx)
	})
}

func (s *Service) CreatePolicyRule(ctx context.Context, cmd CreatePolicyRuleCommand) (*PolicyRuleView, error) {
	var result *PolicyRuleView
	err := s.writeRulebook(ctx, cmd.RevisionID, "", cmd.Placement != nil, func(ctx context.Context) error {
		var err error
		result, err = s.createPolicyRule(ctx, cmd)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Service) UpdatePolicyRule(ctx context.Context, cmd UpdatePolicyRuleCommand) (*PolicyRuleView, error) {
	var result *PolicyRuleView
	err := s.writeRulebook(ctx, "", cmd.ID, cmd.Placement != nil, func(ctx context.Context) error {
		var err error
		result, err = s.updatePolicyRule(ctx, cmd)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Service) DeleteRule(ctx context.Context, cmd DeleteRuleCommand) error {
	return s.writeRulebook(ctx, "", strings.TrimSpace(cmd.ID), false, func(ctx context.Context) error { return s.deleteRule(ctx, cmd) })
}
func (s *Service) ReorderPolicyRules(ctx context.Context, cmd ReorderPolicyRulesCommand) error {
	return s.writeRulebook(ctx, cmd.RevisionID, "", false, func(ctx context.Context) error { return s.reorderPolicyRules(ctx, cmd) })
}
func (s *Service) BackfillRules(ctx context.Context, revisionID string) (int, error) {
	var n int
	err := s.writeRulebook(ctx, revisionID, "", false, func(ctx context.Context) error {
		var err error
		n, err = s.backfillRules(ctx, revisionID)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
func (s *Service) CreateCategory(ctx context.Context, cmd CreateCategoryCommand) (*RuleCategoryView, error) {
	var result *RuleCategoryView
	err := s.writeRulebook(ctx, "", "", false, func(ctx context.Context) error {
		var err error
		result, err = s.createCategory(ctx, cmd)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Service) UpdateCategory(ctx context.Context, cmd UpdateCategoryCommand) (*RuleCategoryView, error) {
	var result *RuleCategoryView
	err := s.writeRulebook(ctx, "", "", false, func(ctx context.Context) error {
		var err error
		result, err = s.updateCategory(ctx, cmd)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Service) DeleteCategory(ctx context.Context, cmd DeleteCategoryCommand) error {
	return s.writeRulebook(ctx, "", "", false, func(ctx context.Context) error { return s.deleteCategory(ctx, cmd) })
}
func (s *Service) ReorderCategories(ctx context.Context, ids []string) error {
	return s.writeRulebook(ctx, "", "", false, func(ctx context.Context) error { return s.reorderCategories(ctx, ids) })
}
