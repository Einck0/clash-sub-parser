package inventory

import (
	"fmt"

	"clash-sub-parser/internal/domain"
)

// A report requires exact accepted task coverage. Missing history or a subset
// of observations must not be rendered as a completed execution report.
func validateMaintenanceCompletion(completion *domain.ProbeCompletion, runID string, nodeIDs []string) error {
	unavailable := func() error {
		return fmt.Errorf("probe completion_unavailable for run %s: incomplete accepted execution facts", runID)
	}
	run := completion.Run
	if run.ID != runID || !run.IsTerminal() || !run.ProgressAvailable || len(run.Kinds) == 0 || len(nodeIDs) != run.TargetNodeCount || run.TargetNodeCount > domain.MaxProbePlanItems/len(run.Kinds) || len(completion.Items) != run.TargetNodeCount*len(run.Kinds) {
		return unavailable()
	}
	expected := make(map[string]bool, len(completion.Items))
	for _, nodeID := range nodeIDs {
		for _, kind := range run.Kinds {
			id := domain.ProbeItemID(runID, nodeID, kind)
			if _, duplicate := expected[id]; duplicate {
				return unavailable()
			}
			expected[id] = true
		}
	}
	items := make(map[string]domain.ProbeItem, len(completion.Items))
	for _, item := range completion.Items {
		if !expected[item.ID] || item.ID != domain.ProbeItemID(runID, item.NodeLogicalID, item.Kind) || item.RunID != runID {
			return unavailable()
		}
		if _, duplicate := items[item.ID]; duplicate {
			return unavailable()
		}
		switch item.State {
		case "completed", "skipped", "failed", "cancelled", "expired":
		default:
			return unavailable()
		}
		items[item.ID] = item
	}
	observations := make(map[string]domain.ProbeObservation, len(completion.Observations))
	for _, obs := range completion.Observations {
		id := domain.ProbeItemID(runID, obs.NodeLogicalID, obs.Kind)
		item, ok := items[id]
		if !ok || obs.ProbeRunID != runID {
			return unavailable()
		}
		if _, duplicate := observations[id]; duplicate {
			return unavailable()
		}
		if (obs.ConnectionRevision == nil) != (item.ConnectionRevision == nil) || obs.ConnectionRevision != nil && *obs.ConnectionRevision != *item.ConnectionRevision {
			return unavailable()
		}
		if item.State == "completed" {
			if item.ObservationID == nil || *item.ObservationID != obs.ID || item.Verdict == nil || *item.Verdict != obs.Verdict {
				return unavailable()
			}
		} else if obs.Kind != domain.ProbeKindBaseline || obs.Attempt == nil || obs.Attempt.Executed || obs.Verdict != domain.VerdictSkipped {
			return unavailable()
		}
		observations[id] = obs
	}
	for id, item := range items {
		if item.State == "completed" {
			if _, ok := observations[id]; !ok {
				return unavailable()
			}
		}
	}
	return nil
}
