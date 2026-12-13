package inventory_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestInventoryPreservesSavedSpeedAndExplainsCurrentnessWithoutAgeTTL(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	node := domain.Node{LogicalID: "saved-speed", DisplayName: "Saved speed", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	saved, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil {
		t.Fatal(err)
	}
	observations := sqlite.NewProbeObservationRepository(db)
	throughput := 2048.0
	at := time.Now().UTC().AddDate(-1, 0, 0)
	if err := observations.Create(ctx, &domain.ProbeObservation{ID: "saved-speed-result", ProbeRunID: "old-speed-run", NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindSpeed, Verdict: domain.VerdictAvailable, ObservedAt: at, ConnectionRevision: &saved.ConnectionRevision, Throughput: &throughput}); err != nil {
		t.Fatal(err)
	}
	svc := inventory.NewService(db, subs, fetches, nodes, sources, nil, inventory.WithProbeObservationRepository(observations))
	read := func() inventory.NodeCapabilityView {
		t.Helper()
		detail, err := svc.GetNodeDetailWithRisk(ctx, node.LogicalID, "")
		if err != nil {
			t.Fatal(err)
		}
		views, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Scope: domain.NodeScopeAllAssets, Pagination: domain.Pagination{Page: 1, PageSize: 10}})
		if err != nil || total != 1 || len(views) != 1 {
			t.Fatalf("list total=%d len=%d err=%v", total, len(views), err)
		}
		cap := detail.ToNodeView().Capabilities["speed"]
		listCap := views[0].Capabilities["speed"]
		if listCap.StaleReason != cap.StaleReason || listCap.Verdict != cap.Verdict {
			t.Fatalf("list/detail differ: %+v / %+v", listCap, cap)
		}
		return cap
	}
	cap := read()
	if cap.Stale || cap.StaleReason != "" || cap.Throughput == nil || *cap.Throughput != throughput {
		t.Fatalf("age alone invalidated sample: %+v", cap)
	}
	saved.Server = "192.0.2.2"
	if err := nodes.UpsertBatch(ctx, []domain.Node{*saved}); err != nil {
		t.Fatal(err)
	}
	cap = read()
	if !cap.Stale || cap.StaleReason != "connection_revision_mismatch" || cap.Throughput == nil || *cap.Throughput != throughput {
		t.Fatalf("changed connection lost value/reason: %+v", cap)
	}
	current, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil {
		t.Fatal(err)
	}
	if err := observations.Create(ctx, &domain.ProbeObservation{ID: "failed-speed-result", ProbeRunID: "new-speed-run", NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindSpeed, Verdict: domain.VerdictError, ObservedAt: at.Add(time.Hour), ConnectionRevision: &current.ConnectionRevision}); err != nil {
		t.Fatal(err)
	}
	cap = read()
	if cap.Verdict != domain.VerdictError || cap.Throughput != nil || cap.PreviousSpeed == nil || cap.PreviousSpeed.Throughput != throughput || !cap.PreviousSpeed.ObservedAt.Equal(at.Truncate(time.Second)) || cap.PreviousSpeed.StaleReason != "connection_revision_mismatch" {
		t.Fatalf("failed attempt conflated with previous sample: %+v previous=%+v", cap, cap.PreviousSpeed)
	}
	minimum := 1000.0
	filtered, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Scope: domain.NodeScopeAllAssets, Pagination: domain.Pagination{Page: 1, PageSize: 10}, SpeedMinKiBS: &minimum})
	if err != nil || total != 0 || len(filtered) != 0 {
		t.Fatalf("historical sample incorrectly qualified current speed filter: total=%d views=%d err=%v", total, len(filtered), err)
	}

	staleThroughput := 3072.0
	if err := observations.Create(ctx, &domain.ProbeObservation{ID: "explicit-stale-speed-result", ProbeRunID: "stale-speed-run", NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindSpeed, Verdict: domain.VerdictStale, ObservedAt: at.Add(2 * time.Hour), ConnectionRevision: &current.ConnectionRevision, Throughput: &staleThroughput}); err != nil {
		t.Fatal(err)
	}
	if err := observations.Create(ctx, &domain.ProbeObservation{ID: "failed-after-stale-speed-result", ProbeRunID: "failed-after-stale-speed-run", NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindSpeed, Verdict: domain.VerdictError, ObservedAt: at.Add(3 * time.Hour), ConnectionRevision: &current.ConnectionRevision}); err != nil {
		t.Fatal(err)
	}
	cap = read()
	if cap.Verdict != domain.VerdictError || cap.PreviousSpeed == nil || cap.PreviousSpeed.Throughput != staleThroughput || cap.PreviousSpeed.StaleReason != "probe_marked_stale" {
		t.Fatalf("explicitly stale positive sample was not retained as historical evidence: %+v previous=%+v", cap, cap.PreviousSpeed)
	}
}
