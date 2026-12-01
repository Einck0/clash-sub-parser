package probe_test

import (
	"context"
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

func TestDNSAdmissionFailureSkipsSQLiteItemsWithoutReplacingNodeHealth(t *testing.T) {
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
	saved := &domain.DNSSettings{Enabled: true, RawYAML: "nameserver: ['https://fixture.invalid/dns-query']\nprefer-h3: true\n"}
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
	if err != nil || len(rows) != 0 {
		t.Fatalf("fabricated transport observation on configuration failure: %+v %v", rows, err)
	}
	latest, err := obs.ListLatestByNodes(ctx, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline})
	if err != nil {
		t.Fatal(err)
	}
	baseline := latest[node.LogicalID][domain.ProbeKindBaseline]
	health, _ := domain.EvaluateBaselineHealth(&baseline, current.ConnectionRevision, time.Now(), 0)
	if baseline.ID != prior.ID || health != domain.BaselineHealthy {
		t.Fatal("unexecuted run replaced genuine node health evidence")
	}
}
