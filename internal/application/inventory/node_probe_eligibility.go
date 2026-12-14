package inventory

import (
	"context"

	"clash-sub-parser/internal/domain"
)

// NodeProbeEligibility describes current inventory admission, not probe health.
// Submission remains authoritative if membership changes after this read.
type NodeProbeEligibility struct {
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
}

func (s *Service) enrichProbeEligibility(ctx context.Context, views []NodeView, nodeIDs []string, scope domain.NodeScope) error {
	// Enabled-scope selection already applies current membership and notice
	// exclusion. Only the active flag remains to be checked on these rows.
	if scope == domain.NodeScopeEnabledSubscriptions {
		for i := range views {
			if views[i].Active {
				views[i].ProbeEligibility = NodeProbeEligibility{Eligible: true, Reason: "eligible"}
			}
		}
		return nil
	}
	// Keep membership in the repository's canonical filter, matching ordinary
	// selected probe admission. Provenance alone does not prove current membership.
	nodes, err := s.nodes.ListAll(ctx, domain.NodeFilter{
		Scope:          domain.NodeScopeEnabledSubscriptions,
		ActiveOnly:     true,
		LogicalIDs:     nodeIDs,
		ExcludeNotices: true,
	})
	if err != nil {
		return err
	}
	eligibleIDs := make(map[string]bool, len(nodes))
	for _, node := range nodes {
		eligibleIDs[node.LogicalID] = true
	}
	for i := range views {
		eligibility := NodeProbeEligibility{Reason: "out_of_inventory"}
		if !views[i].Active {
			eligibility.Reason = "inactive"
		} else if eligibleIDs[views[i].LogicalID] {
			eligibility = NodeProbeEligibility{Eligible: true, Reason: "eligible"}
		}
		views[i].ProbeEligibility = eligibility
	}
	return nil
}
