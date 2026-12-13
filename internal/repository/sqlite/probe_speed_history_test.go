package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestProbeRetentionPreservesLatestUsableSpeedWhenLatestAttemptFails(t *testing.T) {
	ctx := context.Background()
	db, _ := retentionDB(t)
	node := retentionNode(t, db, "retained-speed")
	runs := NewProbeRunRepository(db)
	observations := NewProbeObservationRepository(db)
	now := time.Now().UTC()

	attempts := []struct {
		verdict    domain.ProbeVerdict
		throughput float64
	}{
		{verdict: domain.VerdictAvailable, throughput: 2048},
		{verdict: domain.VerdictStale, throughput: 4096},
		{verdict: domain.VerdictError},
	}
	for i, attempt := range attempts {
		id := fmt.Sprintf("speed-history-%d", i)
		at := now.Add(time.Duration(i-2) * time.Hour)
		if err := runs.Create(ctx, &domain.ProbeRun{ID: id, IdempotencyKey: id, ActorScope: "test", State: domain.ProbeRunStateSucceeded, CreatedAt: at, UpdatedAt: at, DeadlineAt: at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		obs := &domain.ProbeObservation{ID: id + "-observation", ProbeRunID: id, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindSpeed, Verdict: attempt.verdict, ObservedAt: at, ConnectionRevision: &node.ConnectionRevision}
		if attempt.throughput > 0 {
			obs.Throughput = &attempt.throughput
		}
		if err := observations.Create(ctx, obs); err != nil {
			t.Fatal(err)
		}
	}

	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	latest, err := observations.ListLatestByNodes(ctx, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindSpeed})
	if err != nil {
		t.Fatal(err)
	}
	if got := latest[node.LogicalID][domain.ProbeKindSpeed].Verdict; got != domain.VerdictError {
		t.Fatalf("latest attempt verdict=%s want error", got)
	}
	samples, err := observations.ListLatestUsableSpeedSamplesByNodes(ctx, []string{node.LogicalID})
	if err != nil {
		t.Fatal(err)
	}
	sample := samples[node.LogicalID]
	if sample.ID != "speed-history-1-observation" || sample.Verdict != domain.VerdictStale || sample.Throughput == nil || *sample.Throughput != 4096 {
		t.Fatalf("saved sample=%+v; want retained 4096 KiB/s explicitly stale observation", sample)
	}
	var observationCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM probe_observations WHERE node_logical_id=? AND kind='speed'`, node.LogicalID).Scan(&observationCount); err != nil {
		t.Fatal(err)
	}
	if observationCount != 2 {
		t.Fatalf("speed observation count=%d; want latest attempt and latest usable sample", observationCount)
	}
}

var _ domain.ProbeObservationRepository = (*probeObservationRepository)(nil)
