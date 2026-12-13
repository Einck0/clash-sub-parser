package probe_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/profiles"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
)

type riskSettingsFixture struct {
	domain.IPRiskProviderSettingsRepository
	settings *domain.IPRiskProviderSettings
	err      error
}

func (f riskSettingsFixture) Get(context.Context, string, string) (*domain.IPRiskProviderSettings, error) {
	return f.settings, f.err
}

// Valid-shaped settings are only a persistence fixture, not an executable
// provider or proof that its secret reference resolves.
func enabledRiskSettingsFixture() riskSettingsFixture {
	return riskSettingsFixture{settings: &domain.IPRiskProviderSettings{
		Provider: "scamalytics", SchemaVersion: "v1", Enabled: true,
		SecretReference: "secret://fixtures/iprisk", MaxConcurrency: 1,
		RequestsPerMinute: 60, DailyRequestBudget: 100, PerRequestTimeout: time.Second, MaxResponseBytes: 65536,
	}}
}

func TestRiskPrerequisiteDialsOnlyBaselineAndDoesNotInventProviderEvidence(t *testing.T) {
	readErr := errors.New("synthetic provider settings read failure")
	for _, scenario := range []string{"missing_repository", "fresh_database", "disabled", "enabled_without_adapter", "other_provider_only", "invalid_configuration", "settings_read_failure"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSubmissionFixture(t)
			const nodeID = "node_aaaaaaaaaaaaaaaa"
			f.seed(t, submissionNode(nodeID))
			settings := sqlite.NewIPRiskProviderSettingsRepository(f.db)
			var settingsRepo domain.IPRiskProviderSettingsRepository = settings
			wantReason, wantProviderRows := "risk_provider_not_configured", 0
			wantState := domain.ProbeRunStateSucceeded
			if scenario == "missing_repository" {
				settingsRepo = nil
			}
			if scenario == "disabled" || scenario == "enabled_without_adapter" || scenario == "other_provider_only" {
				value := *enabledRiskSettingsFixture().settings
				value.Enabled = scenario != "disabled"
				if scenario == "other_provider_only" {
					value.Provider = "other-provider"
				} else if scenario == "disabled" {
					wantReason = "risk_provider_disabled"
				} else {
					wantReason = "risk_provider_adapter_unavailable"
				}
				if err := settings.Upsert(f.ctx, &value); err != nil {
					t.Fatal(err)
				}
				wantProviderRows = 1
			}
			if scenario == "invalid_configuration" {
				value := *enabledRiskSettingsFixture().settings
				value.SecretReference = ""
				settingsRepo = riskSettingsFixture{settings: &value}
				wantReason = "risk_provider_configuration_invalid"
			}
			if scenario == "settings_read_failure" {
				settingsRepo = riskSettingsFixture{err: readErr}
				wantReason, wantState = "risk_provider_settings_read_failed", domain.ProbeRunStateFailed
			}
			scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer scheduler.Close()
			var dials, baselineRequests atomic.Int32
			runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs,
				probe.WithNodeScope(domain.NodeScopeAllAssets),
				probe.WithIPRiskProviderSettingsRepository(settingsRepo),
				probe.WithIPRiskObservationRepository(sqlite.NewIPRiskObservationRepository(f.db)),
				probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
					dials.Add(1)
					return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						if req.URL.Path != "/generate_204" {
							t.Errorf("unconfigured risk provider made an HTTP request: %s", req.URL.Path)
							return nil, errors.New("unexpected risk request")
						}
						baselineRequests.Add(1)
						return mockHTTPClient(http.StatusNoContent, "", nil).Transport.RoundTrip(req)
					})}, nil, nil
				}))
			service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
			run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "risk-prerequisite", NodeLogicalIDs: []string{nodeID}, Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk}})
			if err != nil {
				t.Fatal(err)
			}
			runErr := service.TriggerRun(f.ctx, run.ID, nil, nil, nil)
			if scenario == "settings_read_failure" {
				if !errors.Is(runErr, readErr) {
					t.Fatalf("settings failure hidden: %v", runErr)
				}
			} else if runErr != nil {
				t.Fatal(runErr)
			}
			got, err := service.Get(f.ctx, run.ID)
			if err != nil || got.State != wantState || dials.Load() != 1 || baselineRequests.Load() != 1 {
				t.Fatalf("outcome=%+v dials=%d baseline=%d err=%v", got, dials.Load(), baselineRequests.Load(), err)
			}
			if wantState == domain.ProbeRunStateFailed && got.FailureReason != wantReason {
				t.Fatalf("lost scoped configuration failure: %+v", got)
			}
			items, total, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
			wantItemState := "skipped"
			if wantState == domain.ProbeRunStateFailed {
				wantItemState = "failed"
			}
			if err != nil || total != 2 || len(items) != 2 {
				t.Fatalf("baseline and risk items missing: items=%+v total=%d error=%v", items, total, err)
			}
			byKind := make(map[domain.ProbeKind]domain.ProbeItem, len(items))
			for _, item := range items {
				byKind[item.Kind] = item
			}
			baseline := byKind[domain.ProbeKindBaseline]
			if baseline.State != "completed" || baseline.ObservationID == nil || baseline.Verdict == nil || *baseline.Verdict != domain.VerdictAvailable {
				t.Fatalf("fresh baseline evidence missing: %+v", baseline)
			}
			risk, ok := byKind[domain.ProbeKindIPRisk]
			if !ok || risk.State != wantItemState || risk.Reason != wantReason || risk.ObservationID != nil || risk.Verdict != nil || risk.ResultError != "" {
				t.Fatalf("prerequisite confused with queried risk: %+v", risk)
			}
			rows, err := f.observations.ListByRun(f.ctx, run.ID)
			if err != nil || len(rows) != 1 || rows[0].Kind != domain.ProbeKindBaseline || rows[0].Verdict != domain.VerdictAvailable || rows[0].Attempt == nil || !rows[0].Attempt.Executed {
				t.Fatalf("missing baseline or invented risk query evidence: %+v %v", rows, err)
			}
			for table, want := range map[string]int{"ip_risk_observations": 0, "ip_risk_provider_settings": wantProviderRows} {
				var got int
				if err := f.db.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM "+table).Scan(&got); err != nil || got != want {
					t.Fatalf("unexpected %s side effect: %d want %d error=%v", table, got, want, err)
				}
			}
			if scenario == "disabled" {
				value, err := settings.Get(f.ctx, "scamalytics", "v1")
				if err != nil || value.Enabled || value.SecretReference != enabledRiskSettingsFixture().settings.SecretReference {
					t.Fatalf("disabled deployment settings changed: %v", err)
				}
			}
		})
	}
}

func TestUnexecutedRiskItemWriteFailureStillFailsRun(t *testing.T) {
	f := newSubmissionFixture(t)
	const nodeID = "node_aaaaaaaaaaaaaaaa"
	f.seed(t, submissionNode(nodeID))
	if _, err := f.db.ExecContext(f.ctx, `CREATE TRIGGER reject_risk_skip BEFORE UPDATE OF state ON probe_run_items
		WHEN NEW.kind='ip_risk' AND NEW.state='skipped'
		BEGIN SELECT RAISE(ABORT, 'synthetic risk prerequisite write failure'); END;`); err != nil {
		t.Fatal(err)
	}
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	var dials, baselineRequests atomic.Int32
	runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets),
		probe.WithIPRiskProviderSettingsRepository(sqlite.NewIPRiskProviderSettingsRepository(f.db)),
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			dials.Add(1)
			return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/generate_204" {
					t.Errorf("unconfigured risk provider made an HTTP request: %s", req.URL.Path)
					return nil, errors.New("unexpected risk request")
				}
				baselineRequests.Add(1)
				return mockHTTPClient(http.StatusNoContent, "", nil).Transport.RoundTrip(req)
			})}, nil, nil
		}))
	service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "risk-item-write-failure", NodeLogicalIDs: []string{nodeID}, Kinds: []domain.ProbeKind{domain.ProbeKindIPRisk}})
	if err != nil {
		t.Fatal(err)
	}
	err = service.TriggerRun(f.ctx, run.ID, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "synthetic risk prerequisite write failure") {
		t.Fatalf("unexecuted-item storage failure hidden: %v", err)
	}
	got, err := service.Get(f.ctx, run.ID)
	if err != nil || got.State != domain.ProbeRunStateFailed || dials.Load() != 1 || baselineRequests.Load() != 1 {
		t.Fatalf("unconfirmed skip reported as completed: %+v dials=%d baseline=%d err=%v", got, dials.Load(), baselineRequests.Load(), err)
	}
	rows, err := f.observations.ListByRun(f.ctx, run.ID)
	if err != nil || len(rows) != 1 || rows[0].Kind != domain.ProbeKindBaseline || rows[0].Verdict != domain.VerdictAvailable || rows[0].Attempt == nil || !rows[0].Attempt.Executed {
		t.Fatalf("failed risk-item write erased baseline or invented risk evidence: %+v err=%v", rows, err)
	}
}

func TestMissingRiskProviderForeignKeyStillRejectsNormalizedEvidence(t *testing.T) {
	f := newSubmissionFixture(t)
	const nodeID = "node_aaaaaaaaaaaaaaaa"
	f.seed(t, submissionNode(nodeID))
	now := time.Now().UTC()
	digest := "sha256:" + strings.Repeat("a", 64)
	err := sqlite.NewIPRiskObservationRepository(f.db).Create(f.ctx, &domain.IPRiskObservation{
		ID: domain.MustNewUUIDv7(), NodeLogicalID: nodeID, ExitIdentityDigest: digest,
		Provider: "scamalytics", ProviderSchemaVersion: "v1", ObservedAt: now, ExpiresAt: now.Add(time.Hour),
		Status: domain.IPRiskStatusError, NetworkClass: domain.NetworkClassUnknown, EvidenceDigest: digest,
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "foreign key") {
		t.Fatalf("missing-provider constraint did not reject a valid-shaped result: %v", err)
	}
	var rows int
	if err := f.db.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM ip_risk_observations").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("unregistered provider result survived: count=%d err=%v", rows, err)
	}
}

func TestRiskPrerequisiteLegacyRepositoryRecordsOnlyUnexecutedEvidence(t *testing.T) {
	ctx := context.Background()
	runs, observations, nodes := newMemoryRuns(), newMemoryObservations(), newMemoryNodes()
	nodes.items["node"] = domain.Node{LogicalID: "node", Protocol: domain.ProtocolSS, Active: true, ConnectionRevision: 7}
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	var dials, baselineRequests atomic.Int32
	runner := probe.NewDefaultRunner(nodes, observations, scheduler, runs,
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			dials.Add(1)
			return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/generate_204" {
					t.Errorf("unconfigured risk provider made an HTTP request: %s", req.URL.Path)
					return nil, errors.New("unexpected risk request")
				}
				baselineRequests.Add(1)
				return mockHTTPClient(http.StatusNoContent, "", nil).Transport.RoundTrip(req)
			})}, nil, nil
		}))
	run := stageRun("legacy-unconfigured-risk")
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := runner.Run(ctx, run, []string{"node"}, []domain.ProbeKind{domain.ProbeKindIPRisk}); err != nil {
		t.Fatal(err)
	}
	rows, err := observations.ListByRun(ctx, run.ID)
	if err != nil || len(rows) != 2 {
		t.Fatalf("baseline or unexecuted risk evidence missing: %+v %v", rows, err)
	}
	byKind := make(map[domain.ProbeKind]domain.ProbeObservation, len(rows))
	for _, row := range rows {
		byKind[row.Kind] = row
	}
	baseline := byKind[domain.ProbeKindBaseline]
	if baseline.Verdict != domain.VerdictAvailable || baseline.Attempt == nil || !baseline.Attempt.Executed || baseline.ConnectionRevision == nil || *baseline.ConnectionRevision != 7 {
		t.Fatalf("fresh baseline missing same-revision evidence: %+v", baseline)
	}
	got, ok := byKind[domain.ProbeKindIPRisk]
	if !ok || got.Verdict != domain.VerdictSkipped || got.Attempt == nil || got.Attempt.Executed || got.Attempt.Reason != "risk_provider_not_configured" || got.RiskScore != "" || got.ConnectionRevision == nil || *got.ConnectionRevision != 7 || dials.Load() != 1 || baselineRequests.Load() != 1 {
		t.Fatalf("invented risk attempt/result: %+v dials=%d baseline=%d", got, dials.Load(), baselineRequests.Load())
	}
	if got.Attempt.Profile != profiles.IPRiskVersion || got.Attempt.Source != "csp-runner" || got.Attempt.ContractSource != "" {
		t.Fatalf("unexecuted risk evidence misstates its semantics or source: %+v", got.Attempt)
	}
	if strings.Contains(got.EvidenceData, `"contract":`) || strings.Contains(got.EvidenceData, `"legacy_contract":`) {
		t.Fatalf("unexecuted risk claims duplicate or legacy contracts: %s", got.EvidenceData)
	}
}
