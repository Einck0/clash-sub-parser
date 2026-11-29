package sqlite_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestProbeItemsMigrationHistoryAndRetention(t *testing.T) {
	ctx := context.Background()
	db, _ := setupEmptyTestDB(t)
	migration := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := migration.RunUpTo(ctx, 33); err != nil {
		t.Fatal(err)
	}
	nodes := sqlite.NewNodeRepository(db)
	node := domain.Node{LogicalID: "item-node", DisplayName: "Item", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	runs := sqlite.NewProbeRunRepository(db)
	obsRepo := sqlite.NewProbeObservationRepository(db)
	now := domain.NowUTC()
	old := &domain.ProbeRun{ID: "legacy-item-run", IdempotencyKey: "legacy-item-run", ActorScope: "test", State: domain.ProbeRunStateSucceeded, CreatedAt: now.Add(-time.Hour), DeadlineAt: now}
	if err := runs.Create(ctx, old); err != nil {
		t.Fatal(err)
	}
	obs := &domain.ProbeObservation{ID: "legacy-item-obs", ProbeRunID: old.ID, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ObservedAt: now, ConnectionRevision: func() *int64 { v := int64(1); return &v }(), EvidenceData: `{"reason":"synthetic"}`}
	if err := obsRepo.Create(ctx, obs); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO ip_risk_provider_settings(provider,schema_version,secret_reference,max_concurrency,requests_per_minute,daily_request_budget,per_request_timeout_ms,max_response_bytes,created_at,updated_at) VALUES('synthetic','v1','secret://synthetic',1,1,1,100,100,?,?);`, now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO ip_risk_observations(id,node_logical_id,exit_identity_digest,provider,provider_schema_version,observed_at,expires_at,status,network_class,evidence_digest,probe_observation_id) VALUES('risk-linked',?,'synthetic','synthetic','v1',?,?,'unknown','unknown','synthetic',?)`, node.LogicalID, now.Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339), obs.ID); err != nil {
		t.Fatal(err)
	}
	if err := migration.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var fkViolations int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fkViolations); err != nil || fkViolations != 0 {
		t.Fatalf("nonempty upgrade foreign keys violations=%d err=%v", fkViolations, err)
	}
	var riskLink string
	if err := db.QueryRowContext(ctx, `SELECT probe_observation_id FROM ip_risk_observations WHERE id='risk-linked'`).Scan(&riskLink); err != nil || riskLink != obs.ID {
		t.Fatalf("migration lost secondary evidence link %q %v", riskLink, err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM ip_risk_observations WHERE id='risk-linked'`); err != nil {
		t.Fatal(err)
	}
	legacy, err := runs.GetByID(ctx, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.ProgressAvailable || legacy.Progress != nil {
		t.Fatalf("invented legacy plan: %+v", legacy)
	}
	saved, err := obsRepo.GetByID(ctx, obs.ID)
	if err != nil || saved.EvidenceData != obs.EvidenceData {
		t.Fatalf("migration lost evidence: %+v %v", saved, err)
	}
	ledger := runs.(domain.ProbeItemRepository)
	fresh := &domain.ProbeRun{ID: "fresh-item-run", IdempotencyKey: "fresh-item-run", ActorScope: "test", State: domain.ProbeRunStateRunning, CreatedAt: now, DeadlineAt: now.Add(time.Hour)}
	if err := runs.Create(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	node.ConnectionRevision = 1
	if err := ledger.PlanItems(ctx, fresh.ID, "manual", []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.PlanItems(ctx, fresh.ID, "manual", []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline}); err == nil {
		t.Fatal("duplicate producer obtained same plan")
	}
	id := domain.ProbeItemID(fresh.ID, node.LogicalID, domain.ProbeKindBaseline)
	if err := ledger.TransitionItem(ctx, id, "running", ""); err == nil {
		t.Fatal("pending skipped queue admission")
	}
	if err := ledger.TransitionItem(ctx, id, "queued", ""); err != nil {
		t.Fatal(err)
	}
	if err := ledger.TransitionItem(ctx, id, "running", ""); err != nil {
		t.Fatal(err)
	}
	if err := ledger.TransitionItem(ctx, id, "running", ""); err == nil {
		t.Fatal("duplicate item execution admission")
	}
	currentObs := *obs
	currentObs.ID = "fresh-item-obs"
	currentObs.ProbeRunID = fresh.ID
	currentObs.Kind = domain.ProbeKindBaseline
	currentObs.ObservedAt = now.Add(-time.Minute)
	if err := obsRepo.Create(ctx, &currentObs); err != nil {
		t.Fatal(err)
	}
	if err := runs.UpdateState(ctx, fresh.ID, domain.ProbeRunStateCancelled); err != nil {
		t.Fatal(err)
	}
	if err := ledger.TransitionItem(ctx, id, "running", ""); err == nil {
		t.Fatal("reopened completed item")
	}
	got, err := runs.GetByID(ctx, fresh.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Progress.Completed != 1 || got.Progress.Cancelled != 1 || got.Progress.Total != 2 {
		t.Fatalf("cancellation erased completion %+v", got.Progress)
	}
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := obsRepo.GetByID(ctx, obs.ID); err != nil {
		t.Fatalf("retention deleted latest evidence with old run: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM nodes WHERE logical_id=?`, node.LogicalID); err != nil {
		t.Fatal(err)
	}
	items, _, err := ledger.ListItems(ctx, fresh.ID, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].NodeLogicalID != node.LogicalID || items[0].ObservationID != nil || items[0].State != "completed" {
		t.Fatalf("node deletion destroyed history or retained dangling observation: %+v", items)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM probe_runs WHERE id=?`, fresh.ID); err != nil {
		t.Fatal(err)
	}
	var orphan int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_run_items`).Scan(&orphan); err != nil || orphan != 0 {
		t.Fatalf("item retention orphan=%d err=%v", orphan, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fkViolations); err != nil || fkViolations != 0 {
		t.Fatalf("delete/retention foreign keys violations=%d err=%v", fkViolations, err)
	}
}

func TestProbeRecoveryHonorsLiveBatchOwner(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	runs := sqlite.NewProbeRunRepository(db)
	ledger := runs.(domain.ProbeItemRepository)
	recovery := runs.(domain.ProbeRunRecovery)
	now := domain.NowUTC().Truncate(time.Second)
	old := now.Add(-time.Hour)
	for _, id := range []string{"orphan", "owned"} {
		run := &domain.ProbeRun{ID: id, IdempotencyKey: id, ActorScope: "test", State: domain.ProbeRunStateRunning, CreatedAt: old, DeadlineAt: old}
		if err := runs.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
		if err := ledger.PlanItems(ctx, id, "manual", []domain.Node{{LogicalID: "deleted-node", ConnectionRevision: 2}}, []domain.ProbeKind{domain.ProbeKindBaseline}); err != nil {
			t.Fatal(err)
		}
	}
	lease := now.Add(time.Minute)
	if err := sqlite.NewProbeScheduleRepository(db).CreateBatch(ctx, &domain.ProbeBatch{ID: "owned-batch", State: domain.ProbeBatchStateRunning, Owner: "other-owner", LeaseUntil: &lease, Generation: 1, WindowAt: now, CreatedAt: now, UpdatedAt: now, RunIDs: []string{"owned"}}); err != nil {
		t.Fatal(err)
	}
	count, err := recovery.RecoverExpiredRuns(ctx, now)
	if err != nil || count != 1 {
		t.Fatalf("recovery count=%d err=%v", count, err)
	}
	for _, id := range []string{"orphan", "owned"} {
		run, err := runs.GetByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if id == "orphan" {
			if run.State != domain.ProbeRunStateExpired || run.Progress.Expired != 1 {
				t.Fatalf("orphan unfinished %+v", run)
			}
		} else if run.State != domain.ProbeRunStateRunning || run.Progress.Pending != 1 {
			t.Fatalf("stole live owner %+v", run)
		}
	}
	batchRecovery := runs.(domain.ProbeBatchRecovery)
	if claimed, err := batchRecovery.RecoverExpiredBatch(ctx, "owned-batch", now); err != nil || claimed {
		t.Fatalf("startup stole heartbeat lease claimed=%v err=%v", claimed, err)
	}
	if claimed, err := batchRecovery.RecoverExpiredBatch(ctx, "owned-batch", lease.Add(time.Second)); err != nil || !claimed {
		t.Fatalf("startup failed expired lease claimed=%v err=%v", claimed, err)
	}
	owned, err := runs.GetByID(ctx, "owned")
	if err != nil || owned.State != domain.ProbeRunStateExpired || owned.Progress.Expired != 1 {
		t.Fatalf("batch item recovery %+v %v", owned, err)
	}
	count, err = recovery.RecoverExpiredRuns(ctx, lease.Add(time.Second))
	if err != nil || count != 0 {
		t.Fatalf("expired lease recovery count=%d err=%v", count, err)
	}
}
