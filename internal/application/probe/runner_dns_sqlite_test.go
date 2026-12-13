package probe_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
)

// Exercise service admission -> planned SQLite run -> service re-read -> real
// runner admission failure. Direct runner fixtures do not expose lost precision.
func TestServiceSameSecondDNSRejectionSupersedesPriorSuccess(t *testing.T) {
	ctx := context.Background()
	db := setupPipelineSQLite(t)
	nodes := sqlite.NewNodeRepository(db)
	runs := sqlite.NewProbeRunRepository(db)
	observations := sqlite.NewProbeObservationRepository(db)
	dns := sqlite.NewDNSSettingsRepository(db)
	base := time.Now().UTC().Truncate(time.Second)
	acceptedAt := base.Add(900*time.Millisecond + time.Nanosecond)
	finishedAt := base.Add(950 * time.Millisecond)
	node := domain.Node{LogicalID: "service-same-second", Protocol: domain.ProtocolHTTP, Server: "proxy.fixture.invalid", Port: 8080, Active: true, CreatedAt: base, UpdatedAt: base}
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	current, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil {
		t.Fatal(err)
	}
	priorRun := &domain.ProbeRun{ID: "same-second-prior", ActorScope: "test", IdempotencyKey: "same-second-prior", State: domain.ProbeRunStateSucceeded, CreatedAt: base, DeadlineAt: base.Add(time.Minute)}
	if err := runs.Create(ctx, priorRun); err != nil {
		t.Fatal(err)
	}
	prior := &domain.ProbeObservation{ID: "same-second-success", ProbeRunID: priorRun.ID, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, LatencyMS: 42, ConnectionRevision: &current.ConnectionRevision, ObservedAt: base.Add(800 * time.Millisecond), Attempt: &domain.ProbeAttemptEvidence{Executed: true, Category: "success", StartedAt: base.Add(200 * time.Millisecond), FinishedAt: base.Add(800 * time.Millisecond)}}
	if err := observations.Create(ctx, prior); err != nil {
		t.Fatal(err)
	}
	if err := dns.Update(ctx, &domain.DNSSettings{Enabled: true, RawYAML: "nameserver: [1.1.1.1]\nrespect-rules: true\n"}, 0); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	manager := dnsruntime.NewManager(dnsruntime.LaunchOptions{})
	defer manager.Close(ctx)
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Drain(ctx)
	runner := probe.NewDefaultRunner(nodes, observations, scheduler, runs,
		probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithRunnerClock(func() time.Time { return finishedAt }),
		probe.WithDNSRuntime(manager, (dnsruntime.SnapshotConfig{ResolvPath: file, HostsPath: file}).Loader(dns)))
	service := probe.NewService(runs, probe.WithRunner(runner), probe.WithClock(func() time.Time { return acceptedAt }))
	// Accept an older request first but do not start its work until after the
	// newer DNS-rejected request. Task start must not change request ownership.
	olderAcceptedAt := base.Add(100*time.Millisecond + time.Nanosecond)
	olderRunner := probe.NewDefaultRunner(nodes, observations, scheduler, runs,
		probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithRunnerClock(func() time.Time { return finishedAt }),
		probe.WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
			return mockHTTPClient(http.StatusNoContent, "", nil), func() error { return nil }, nil
		}))
	olderService := probe.NewService(runs, probe.WithRunner(olderRunner), probe.WithClock(func() time.Time { return olderAcceptedAt }))
	older, err := olderService.Create(ctx, probe.CreateRunCommand{ActorScope: "test", IdempotencyKey: "same-second-delayed", NodeLogicalIDs: []string{node.LogicalID}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.Create(ctx, probe.CreateRunCommand{ActorScope: "test", IdempotencyKey: "same-second-rejected", NodeLogicalIDs: []string{node.LogicalID}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.TriggerRun(ctx, accepted.ID, nil, nil, nil); err == nil {
		t.Fatal("unsupported DNS unexpectedly executed")
	}
	stored, err := runs.GetByID(ctx, accepted.ID)
	if err != nil || !stored.CreatedAt.Equal(acceptedAt) {
		t.Fatalf("service admission timestamp did not survive SQLite: %+v, err=%v", stored, err)
	}
	latest, err := observations.ListLatestByNodes(ctx, []string{node.LogicalID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	baseline := latest[node.LogicalID][domain.ProbeKindBaseline]
	if baseline.ProbeRunID != accepted.ID || baseline.Attempt == nil || !baseline.Attempt.StartedAt.Equal(acceptedAt) {
		t.Fatalf("new non-executed request lost same-second order: %+v", baseline)
	}
	health, latency := domain.EvaluateBaselineHealth(&baseline, current.ConnectionRevision, base.Add(time.Hour), 0)
	if health != domain.BaselineUnknown || latency || baseline.LatencyMS != 0 {
		t.Fatalf("prior success leaked into rejected request: health=%s latency=%t obs=%+v", health, latency, baseline)
	}
	if err := olderService.TriggerRun(ctx, older.ID, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	olderRows, err := observations.ListByRun(ctx, older.ID)
	if err != nil || len(olderRows) != 1 || olderRows[0].Verdict != domain.VerdictAvailable || olderRows[0].Attempt == nil || !olderRows[0].Attempt.StartedAt.Equal(olderAcceptedAt) {
		t.Fatalf("delayed request did not retain accepted time through execution: %+v err=%v", olderRows, err)
	}
	latest, err = observations.ListLatestByNodes(ctx, []string{node.LogicalID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := latest[node.LogicalID][domain.ProbeKindBaseline]; got.ProbeRunID != accepted.ID {
		t.Fatalf("older accepted request starting later replaced the newer result: %+v", got)
	}
}

func TestDNSAdmissionFailureMakesCurrentBaselineUnknown(t *testing.T) {
	ctx := context.Background()
	db := setupPipelineSQLite(t)
	nodes := sqlite.NewNodeRepository(db)
	runs := sqlite.NewProbeRunRepository(db)
	obs := sqlite.NewProbeObservationRepository(db)
	dns := sqlite.NewDNSSettingsRepository(db)
	now := time.Now().UTC()
	node := domain.Node{LogicalID: "dns-ledger", Protocol: domain.ProtocolHTTP, Server: "proxy.fixture.invalid", Port: 8080, Active: true, CreatedAt: now, UpdatedAt: now}
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	current, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil {
		t.Fatal(err)
	}
	oldRun := &domain.ProbeRun{ID: "dns-prior", ActorScope: "dns-fixture", IdempotencyKey: "dns-prior", State: domain.ProbeRunStateQueued, CreatedAt: now, UpdatedAt: now, DeadlineAt: now.Add(time.Minute)}
	if err := runs.Create(ctx, oldRun); err != nil {
		t.Fatal(err)
	}
	prior := &domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: oldRun.ID, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ObservedAt: now, ConnectionRevision: &current.ConnectionRevision, Attempt: &domain.ProbeAttemptEvidence{Executed: true, Category: "available"}}
	if err := obs.Create(ctx, prior); err != nil {
		t.Fatal(err)
	}
	saved := &domain.DNSSettings{Enabled: true, RawYAML: "nameserver: ['https://fixture.invalid/dns-query']\nrespect-rules: true\n"}
	if err := dns.Update(ctx, saved, 0); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "empty")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	manager := dnsruntime.NewManager(dnsruntime.LaunchOptions{})
	defer manager.Close(ctx)
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Drain(ctx)
	runner := probe.NewDefaultRunner(nodes, obs, scheduler, runs, probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithDNSRuntime(manager, (dnsruntime.SnapshotConfig{ResolvPath: file, HostsPath: file}).Loader(dns)))
	run := &domain.ProbeRun{ID: "dns-rejected", ActorScope: "dns-fixture", IdempotencyKey: "dns-rejected", State: domain.ProbeRunStateQueued, CreatedAt: now, UpdatedAt: now, DeadlineAt: now.Add(time.Minute)}
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := runner.Run(ctx, run, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline}); err == nil {
		t.Fatal("unsupported plan executed")
	}
	items, count, err := runs.(domain.ProbeItemRepository).ListItems(ctx, run.ID, 1, 10)
	if err != nil || count != 1 || len(items) != 1 || items[0].State != "skipped" || items[0].Reason != "dns_configuration_unsupported" {
		t.Fatalf("configuration failure not in item ledger: %+v %v", items, err)
	}
	rows, err := obs.ListByRun(ctx, run.ID)
	if err != nil || len(rows) != 1 || rows[0].Attempt == nil || rows[0].Attempt.Executed || rows[0].Verdict != domain.VerdictSkipped {
		t.Fatalf("missing explicit non-executed baseline: %+v %v", rows, err)
	}
	latest, err := obs.ListLatestByNodes(ctx, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline})
	if err != nil {
		t.Fatal(err)
	}
	baseline := latest[node.LogicalID][domain.ProbeKindBaseline]
	health, _ := domain.EvaluateBaselineHealth(&baseline, current.ConnectionRevision, time.Now(), 0)
	if baseline.ID == prior.ID || health != domain.BaselineUnknown || baseline.LatencyMS != 0 {
		t.Fatal("old successful baseline remained current after an unexecuted detection")
	}
}
