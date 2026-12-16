package publication

import (
	"context"
	"fmt"

	"clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
)

func validateFactsChains(facts *domain.ConsistentFacts, target domain.CompilerTarget) error {
	if facts == nil || facts.Revision == nil {
		return domain.NewConflictError("no_active_revision", "cannot resolve policy without an active configuration revision")
	}
	for _, binding := range facts.ProxyChainBindings {
		if !binding.Enabled {
			continue
		}
		if binding.TargetType == domain.ProxyChainTargetSubscription && !facts.EnabledSubscriptionIDs[binding.TargetID] {
			return domain.NewValidationError("chain_reference_missing", fmt.Sprintf("target subscription %q not found or disabled", binding.TargetID))
		}
		if target != domain.TargetMihomo {
			return domain.NewValidationError("unsupported_target_capability", fmt.Sprintf("proxy chains are only supported for target %s, but target is %s", domain.TargetMihomo, target))
		}
	}
	return nil
}

// resolveInputFromFacts is shared by preview providers and artifact compilation.
// It never supplements a transaction's facts with repository reads.
func (s *Service) resolveInputFromFacts(ctx context.Context, facts *domain.ConsistentFacts, target domain.CompilerTarget) (*resolver.ResolveInput, error) {
	if facts == nil || facts.Revision == nil {
		return nil, domain.NewConflictError("no_active_revision", "cannot resolve policy without an active configuration revision")
	}
	input := &resolver.ResolveInput{
		GlobalEmptyFallbackPass: facts.GlobalEmptyFallbackPass,
		RevisionID:              facts.Revision.ID, NodePayloadEvidence: facts.NodePayloadEvidence,
		Nodes: facts.Nodes, AdmissionRules: facts.AdmissionRules, GlobalFilter: facts.GlobalFilter,
		NodeSources: facts.NodeSources, LatestObservations: facts.LatestObservations, AsOf: facts.AsOf,
		EnabledSubscriptionIDs: facts.EnabledSubscriptionIDs,
	}
	dnsCfg, err := dnsConfigFromSettings(facts.DNSSettings)
	if err != nil {
		return nil, domain.NewInternalError("invalid_dns_settings", fmt.Sprintf("failed to parse dns settings: %v", err))
	}
	if target == domain.TargetMihomo {
		input.Groups = facts.Groups
		input.GroupSources = facts.GroupSources
		input.Edges = facts.GroupEdges
		input.PolicyRules = facts.PolicyRules
		input.GroupFilters = facts.GroupFilters
		input.DNS = dnsCfg
		input.ChainBindings = facts.ProxyChainBindings
	}
	if facts.ActiveRiskPolicy != nil && facts.ActiveRiskPolicy.Active && len(facts.Nodes) > 0 && s.ipriskSvc != nil {
		ids := make([]string, len(facts.Nodes))
		for i, n := range facts.Nodes {
			ids[i] = n.LogicalID
		}
		observations := facts.RiskObservations
		if observations == nil {
			observations = []domain.IPRiskObservation{}
		}
		result, err := s.ipriskSvc.EvaluateBatch(ctx, iprisk.EvaluateBatchInput{
			NodeLogicalIDs: ids, Policy: &facts.ActiveRiskPolicy.RiskPolicy,
			PolicyRevisionID: facts.ActiveRiskPolicy.RevisionID, EvaluatedAt: facts.AsOf,
			Observations: observations, DisableObservationLookup: true,
		})
		if err != nil {
			return nil, domain.NewInternalError("risk_evaluation_unavailable", "failed to evaluate active risk policy")
		}
		if result != nil {
			input.RiskPolicyRevision = facts.ActiveRiskPolicy.RevisionID
			input.RiskDecisionDigest = result.DecisionDigest
			input.RiskEvaluatedAt = &result.EvaluatedAt
			input.RiskReviewAction = facts.ActiveRiskPolicy.EffectiveReviewAction()
			input.RiskDecisions = result.Decisions
		}
	}
	return input, nil
}
