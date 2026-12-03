package sqlite_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestProbeRetentionKeepsOnlyAuthoritativeCurrentRevision(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	nodes := sqlite.NewNodeRepository(db)
	runs := sqlite.NewProbeRunRepository(db)
	observations := sqlite.NewProbeObservationRepository(db)
	node := domain.Node{LogicalID: "retained-evidence", DisplayName: "Synthetic", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	node.Server = "192.0.2.2"
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	captured, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil || captured.ConnectionRevision != 2 {
		t.Fatalf("current head %+v %v", captured, err)
	}
	now := domain.NowUTC().Truncate(time.Second)
	for i, id := range []string{"current", "stale", "keeper"} {
		stamp := now.Add(time.Duration(i-30) * time.Hour)
		run := &domain.ProbeRun{ID: id, IdempotencyKey: id, ActorScope: "synthetic", State: domain.ProbeRunStateSucceeded, CreatedAt: stamp, UpdatedAt: stamp, DeadlineAt: now}
		if err := runs.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	currentRevision, staleRevision := int64(2), int64(1)
	for _, obs := range []domain.ProbeObservation{
		{ID: "current-evidence", ProbeRunID: "current", NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ObservedAt: now.Add(-time.Minute), ConnectionRevision: &currentRevision},
		{ID: "newer-stale-evidence", ProbeRunID: "stale", NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictError, ObservedAt: now, ConnectionRevision: &staleRevision},
	} {
		if err := observations.Create(ctx, &obs); err != nil {
			t.Fatal(err)
		}
	}
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"current", "stale"} {
		if _, err := runs.GetByID(ctx, id); err == nil {
			t.Fatalf("old run %s not pruned", id)
		}
	}
	if _, err := observations.GetByID(ctx, "current-evidence"); err != nil {
		t.Fatalf("lost authoritative current result: %v", err)
	}
	if _, err := observations.GetByID(ctx, "newer-stale-evidence"); err == nil {
		t.Fatal("retained an obsolete late old-revision observation")
	}
	var violations int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&violations); err != nil || violations != 0 {
		t.Fatalf("retention FK violations=%d err=%v", violations, err)
	}
}
