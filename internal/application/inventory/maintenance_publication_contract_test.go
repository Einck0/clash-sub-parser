package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
)

type maintenanceDraftRepo struct {
	domain.PublicationRepository
	pub                domain.Publication
	reads, activations int
}

func (r *maintenanceDraftRepo) GetByID(_ context.Context, id string) (*domain.Publication, error) {
	r.reads++
	if id != r.pub.ID {
		return nil, domain.NewNotFoundError("publication_not_found", "not found")
	}
	copy := r.pub
	return &copy, nil
}
func (r *maintenanceDraftRepo) Activate(_ context.Context, id, token string) error {
	if r.pub.State != domain.PublicationStateDraft {
		return domain.NewConflictError("snapshot_not_draft", "not draft")
	}
	r.activations++
	r.pub.State, r.pub.TokenHash = domain.PublicationStateActive, token
	return nil
}

func TestStandaloneMaintenanceSelectsExplicitFrozenDraft(t *testing.T) {
	for _, scenario := range []struct {
		name, id  string
		flag, dry bool
		state     string
		calls     int
	}{
		{"selected", "snapshot-A", true, false, "active", 1},
		{"missing-id", "", true, false, "failed", 0},
		{"unauthorized", "snapshot-A", false, false, "skipped", 0},
		{"dry-run", "snapshot-A", true, true, "dry_run_inspected", 0},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			content := []byte("proxies: []\nproxy-groups: []\nrules: []\n")
			sum := sha256.Sum256(content)
			repo := &maintenanceDraftRepo{pub: domain.Publication{ID: "snapshot-A", Target: domain.TargetMihomo, Content: content, ContentDigest: hex.EncodeToString(sum[:]), State: domain.PublicationStateDraft}}
			orchestrator := &MaintenanceOrchestrator{pubService: publication.NewService(repo, nil)}
			report := &MaintenanceReport{RunID: "run", Operation: "publish", Status: "PASS"}
			err := orchestrator.executePublish(context.Background(), MaintenanceConfig{Operation: OperationPublish, SnapshotPublish: scenario.flag, SnapshotID: scenario.id, DryRun: scenario.dry}, report)
			if err != nil {
				t.Fatal(err)
			}
			if report.Publish == nil || report.Publish.State != scenario.state || repo.activations != scenario.calls {
				t.Fatalf("unexpected outcome: %+v, activations %d", report.Publish, repo.activations)
			}
			if scenario.calls == 0 && repo.reads != 0 {
				t.Fatal("invalid/unauthorized/dry-run publish read a draft")
			}
			if scenario.calls == 1 && string(repo.pub.Content) != string(content) {
				t.Fatal("publish changed frozen bytes")
			}
		})
	}
}

func validMaintenanceReport() *MaintenanceReport {
	return &MaintenanceReport{Status: "PASS", Operation: "validate", Refresh: &RefreshSummary{EnabledSources: 1, SuccessfulSources: 1, Sources: []SourceRefreshResult{{Status: "success"}}}, Probe: &ProbeSummary{TotalNodesTargeted: 1, TotalTasksScheduled: 1, CompletedTasks: 1, AvailableNodes: 1}, Preview: &PreviewSummary{Status: "success", Allowed: true, SnapshotID: "this-run", BytesSize: 10}}
}
func TestValidateActivationRequiresEverySuccessfulStage(t *testing.T) {
	if !validateReadyToActivate(validMaintenanceReport()) {
		t.Fatal("complete validation rejected")
	}
	partial := validMaintenanceReport()
	partial.Refresh.Sources[0].Status = string(domain.FetchOutcomePartial)
	if !validateReadyToActivate(partial) {
		t.Fatal("committed partial source adoption incorrectly blocked activation")
	}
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
		"missing-id":         func(r *MaintenanceReport) { r.Preview.SnapshotID = "" },
		"dry-run":            func(r *MaintenanceReport) { r.DryRun = true },
		"prior-failure":      func(r *MaintenanceReport) { r.Status = "PARTIAL" },
	} {
		t.Run(name, func(t *testing.T) {
			r := validMaintenanceReport()
			mutate(r)
			if validateReadyToActivate(r) {
				t.Fatal("incomplete run authorized activation")
			}
		})
	}
}
func TestValidateMissingStagesCannotReportPass(t *testing.T) {
	orchestrator := &MaintenanceOrchestrator{}
	for _, report := range []*MaintenanceReport{
		{Status: "PASS", Operation: "validate"},
		{Status: "PASS", Operation: "validate", Refresh: &RefreshSummary{}, Probe: &ProbeSummary{}, Preview: &PreviewSummary{Status: "failed"}},
	} {
		orchestrator.evaluateOverallStatus(report)
		if report.Status == "PASS" {
			t.Fatal("missing/failed required stages became PASS")
		}
	}
}
