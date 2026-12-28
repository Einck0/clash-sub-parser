package inventory

import (
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestEvaluateOverallStatusRequiresCurrentSuccessfulStagesAndContent(t *testing.T) {
	orchestrator := &MaintenanceOrchestrator{}
	complete := func() *MaintenanceReport {
		return &MaintenanceReport{
			Status: "RUNNING", Operation: string(OperationValidate),
			Refresh: &RefreshSummary{EnabledSources: 1, SuccessfulSources: 1, Sources: []SourceRefreshResult{{Status: string(domain.FetchOutcomeSuccess)}}},
			Probe:   &ProbeSummary{TotalNodesTargeted: 1, TotalTasksScheduled: 1, CompletedTasks: 1, AvailableNodes: 1},
			Preview: &PreviewSummary{Status: "success", Allowed: true, BytesSize: 10},
		}
	}

	t.Run("current nonempty preview passes", func(t *testing.T) {
		report := complete()
		orchestrator.evaluateOverallStatus(report)
		if report.Status != "PASS" {
			t.Fatalf("complete current run status=%s summary=%s", report.Status, report.Summary)
		}
	})
	t.Run("accepted partial adoption remains a valid current result", func(t *testing.T) {
		report := complete()
		report.Refresh.Sources[0].Status = string(domain.FetchOutcomePartial)
		orchestrator.evaluateOverallStatus(report)
		if report.Status != "PASS" {
			t.Fatalf("admitted partial source status=%s summary=%s", report.Status, report.Summary)
		}
	})

	for name, mutate := range map[string]func(*MaintenanceReport){
		"missing-refresh":    func(r *MaintenanceReport) { r.Refresh = nil },
		"failed-source":      func(r *MaintenanceReport) { r.Refresh.Sources[0].Status = "failed" },
		"refresh-failure":    func(r *MaintenanceReport) { r.Refresh.FailedSources = 1 },
		"missing-probe":      func(r *MaintenanceReport) { r.Probe = nil },
		"unknown-probe":      func(r *MaintenanceReport) { r.Probe.UnknownTasks = 1 },
		"timeout-probe":      func(r *MaintenanceReport) { r.Probe.CancelledTasks = 1 },
		"missing-completion": func(r *MaintenanceReport) { r.Probe.CompletedTasks = 0 },
		"missing-preview":    func(r *MaintenanceReport) { r.Preview = nil },
		"blocked-preview":    func(r *MaintenanceReport) { r.Preview.Allowed = false },
		"empty-content":      func(r *MaintenanceReport) { r.Preview.BytesSize = 0 },
		"prior-failure":      func(r *MaintenanceReport) { r.Status = "PARTIAL" },
	} {
		t.Run(name, func(t *testing.T) {
			report := complete()
			mutate(report)
			orchestrator.evaluateOverallStatus(report)
			if report.Status == "PASS" {
				t.Fatal("incomplete or failed current run was accepted")
			}
		})
	}
}

func TestEvaluateOverallStatusMissingAndFailedStagesCannotPass(t *testing.T) {
	orchestrator := &MaintenanceOrchestrator{}
	for _, report := range []*MaintenanceReport{
		{Status: "RUNNING", Operation: string(OperationValidate)},
		{Status: "RUNNING", Operation: string(OperationValidate), Refresh: &RefreshSummary{}, Probe: &ProbeSummary{}, Preview: &PreviewSummary{Status: "failed"}},
	} {
		orchestrator.evaluateOverallStatus(report)
		if report.Status == "PASS" {
			t.Fatal("missing/failed required stages became PASS")
		}
	}
}
