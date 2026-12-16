package inventory

import "clash-sub-parser/internal/domain"

// validateReadyToActivate fails closed for absent or incomplete required stages.
// Publication selection belongs to this run's preview, not a caller supplied ID.
func validateReadyToActivate(report *MaintenanceReport) bool {
	if report == nil || report.DryRun || report.Status != "PASS" || report.Refresh == nil || report.Probe == nil || report.Preview == nil {
		return false
	}
	refresh, probe, preview := report.Refresh, report.Probe, report.Preview
	if refresh.FailedSources != 0 || refresh.SuccessfulSources != refresh.EnabledSources || len(refresh.Sources) != refresh.EnabledSources {
		return false
	}
	for _, source := range refresh.Sources {
		if source.Status != string(domain.FetchOutcomeSuccess) && source.Status != string(domain.FetchOutcomePartial) {
			return false
		}
	}
	if probe.TotalNodesTargeted <= 0 || probe.TotalTasksScheduled <= 0 || probe.CompletedTasks != probe.TotalTasksScheduled || probe.AvailableNodes <= 0 || probe.FailedTasks+probe.SkippedTasks+probe.RestrictedTasks+probe.UnknownTasks+probe.CancelledTasks+probe.BudgetNotExecutedTasks+probe.StaleTasks != 0 {
		return false
	}
	return preview.Status == "success" && preview.Allowed && preview.SnapshotID != "" && preview.BytesSize > 0
}
