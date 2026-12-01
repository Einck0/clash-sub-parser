package sqlite_test

import (
	"context"
	"database/sql"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestProbeItemsMigrationHistoryAndRetention(t *testing.T) {
	ctx := context.Background()
	db, node, old, obs := seedProbeItemsLegacyEvidence(t)
	migration := sqlite.NewMigrationRunner(db, migrations.FS)
	runs := sqlite.NewProbeRunRepository(db)
	obsRepo := sqlite.NewProbeObservationRepository(db)
	now := obs.ObservedAt
	if err := migration.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var fkViolations int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fkViolations); err != nil || fkViolations != 0 {
		t.Fatalf("nonempty upgrade foreign keys violations=%d err=%v", fkViolations, err)
	}
	assertProbeMigrationRiskEvidence(t, db)
	legacy, err := runs.GetByID(ctx, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.ProgressAvailable || legacy.Progress != nil || legacy.RequestFingerprint != "" {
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
	if _, err := runs.GetByID(ctx, old.ID); err == nil {
		t.Fatal("retention did not actually delete the legacy run header")
	} else if de, ok := domain.AsDomainError(err); !ok || de.Code != "probe_run_not_found" {
		t.Fatalf("read pruned legacy header: %v", err)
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
	assertProbeMigrationRiskEvidence(t, db)
}

// The IP-risk witness has its own node: its append-only row and RESTRICT node
// foreign key must survive while the item test independently deletes item-node.
func seedProbeItemsLegacyEvidence(t *testing.T) (*sql.DB, domain.Node, *domain.ProbeRun, *domain.ProbeObservation) {
	t.Helper()
	ctx := context.Background()
	db, _ := setupEmptyTestDB(t)
	if err := sqlite.NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 33); err != nil {
		t.Fatal(err)
	}
	node := domain.Node{LogicalID: "item-node", DisplayName: "Item", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
	riskNode := node
	riskNode.LogicalID = "risk-item-node"
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{node, riskNode}); err != nil {
		t.Fatal(err)
	}
	now := domain.NowUTC()
	old := &domain.ProbeRun{ID: "legacy-item-run", IdempotencyKey: "legacy-item-run", ActorScope: "test", State: domain.ProbeRunStateSucceeded, CreatedAt: now.Add(-48 * time.Hour), DeadlineAt: now}
	// This witness intentionally predates schema 34/35. Seed its original
	// columns, rather than asking today's write contract to support old schema.
	if _, err := db.ExecContext(ctx, `INSERT INTO probe_runs(id,idempotency_key,actor_scope,config_revision,state,deadline_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`, old.ID, old.IdempotencyKey, old.ActorScope, old.ConfigRevision, old.State, old.DeadlineAt.Format(time.RFC3339), old.CreatedAt.Format(time.RFC3339), old.CreatedAt.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	rev := int64(1)
	obs := &domain.ProbeObservation{ID: "legacy-item-obs", ProbeRunID: old.ID, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ObservedAt: now, ConnectionRevision: &rev, EvidenceData: `{"reason":"synthetic"}`}
	riskObs := *obs
	riskObs.ID, riskObs.NodeLogicalID, riskObs.Kind = "risk-linked-probe-obs", riskNode.LogicalID, domain.ProbeKindIPRisk
	// Seed the pre-36 schema through its historical columns, not the current
	// repository (which now requires attempted_at). Keep exact evidence bytes.
	for _, legacy := range []*domain.ProbeObservation{obs, &riskObs} {
		if _, err := db.ExecContext(ctx, `INSERT INTO probe_observations(id,probe_run_id,node_logical_id,kind,verdict,observed_at,connection_revision,evidence_data) VALUES(?,?,?,?,?,?,?,?)`, legacy.ID, legacy.ProbeRunID, legacy.NodeLogicalID, legacy.Kind, legacy.Verdict, legacy.ObservedAt.Format(time.RFC3339), legacy.ConnectionRevision, legacy.EvidenceData); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO ip_risk_provider_settings(provider,schema_version,secret_reference,max_concurrency,requests_per_minute,daily_request_budget,per_request_timeout_ms,max_response_bytes,created_at,updated_at) VALUES('synthetic','v1','secret://synthetic',1,1,1,100,100,?,?);`, now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO ip_risk_observations(id,node_logical_id,exit_identity_digest,provider,provider_schema_version,observed_at,expires_at,status,network_class,evidence_digest,probe_observation_id) VALUES('risk-linked',?,'synthetic','synthetic','v1',?,?,'unknown','unknown','synthetic',?)`, riskNode.LogicalID, now.Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339), riskObs.ID); err != nil {
		t.Fatal(err)
	}
	return db, node, old, obs
}

func assertProbeMigrationRiskEvidence(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	var intact int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ip_risk_observations r JOIN probe_observations p ON p.id=r.probe_observation_id WHERE r.id='risk-linked' AND r.node_logical_id='risk-item-node' AND r.exit_identity_digest='synthetic' AND r.provider='synthetic' AND r.provider_schema_version='v1' AND r.status='unknown' AND r.network_class='unknown' AND r.evidence_digest='synthetic' AND p.id='risk-linked-probe-obs' AND p.node_logical_id=r.node_logical_id AND p.probe_run_id='legacy-item-run' AND p.connection_revision=1 AND p.evidence_data='{"reason":"synthetic"}'`).Scan(&intact); err != nil || intact != 1 {
		t.Fatalf("migration/retention lost immutable risk evidence or exact link: count=%d err=%v", intact, err)
	}
	for _, query := range []string{
		`UPDATE ip_risk_observations SET status='error' WHERE id='risk-linked'`,
		`UPDATE ip_risk_observations SET probe_observation_id=NULL WHERE id='risk-linked'`,
		`DELETE FROM ip_risk_observations WHERE id='risk-linked'`,
	} {
		if _, err := db.ExecContext(ctx, query); err == nil || !strings.Contains(err.Error(), "ip risk observations are append-only") {
			t.Fatalf("append-only guard missing: query=%s err=%v", query, err)
		}
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM nodes WHERE logical_id='risk-item-node'`); err == nil {
		t.Fatal("risk witness must continue protecting its node from deletion")
	}
	var violations int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&violations); err != nil || violations != 0 {
		t.Fatalf("risk evidence FK violations=%d err=%v", violations, err)
	}
}

func TestProbeItemsMigrationRollbackRestoresEvidenceGuards(t *testing.T) {
	ctx := context.Background()
	db, _, _, _ := seedProbeItemsLegacyEvidence(t)
	const name = "000034_probe_run_items.sql"
	original, err := fs.ReadFile(migrations.FS, name)
	if err != nil {
		t.Fatal(err)
	}
	// Abort after DROP TABLE has implicitly nulled evidence links and while
	// the UPDATE guard is absent. Exercise the real runner's DDL transaction.
	const marker = "ALTER TABLE probe_observations_v34 RENAME TO probe_observations;"
	if strings.Count(string(original), marker) != 1 {
		t.Fatal("migration interruption point missing or ambiguous")
	}
	interrupted := strings.Replace(string(original), marker, "SELECT * FROM synthetic_migration_interruption;\n"+marker, 1)
	faultFS := fstest.MapFS{name: &fstest.MapFile{Data: []byte(interrupted)}}
	if err := sqlite.NewMigrationRunner(db, faultFS).Run(ctx); err == nil || !strings.Contains(err.Error(), "synthetic_migration_interruption") {
		t.Fatalf("expected injected mid-migration failure, got %v", err)
	}
	migration := sqlite.NewMigrationRunner(db, migrations.FS)
	if version, err := migration.LatestVersion(ctx); err != nil || version != 33 {
		t.Fatalf("failed migration advanced version=%d err=%v", version, err)
	}
	var leftover int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE name IN ('probe_observations_v34','probe_run_plans','probe_run_items')) + (SELECT COUNT(*) FROM sqlite_temp_master WHERE name='probe_risk_links_v34') + (SELECT COUNT(*) FROM pragma_table_info('subscription_fetches') WHERE name IN ('nodes_rejected','source_revision'))`).Scan(&leftover); err != nil || leftover != 0 {
		t.Fatalf("partial migration survived rollback: count=%d err=%v", leftover, err)
	}
	assertProbeMigrationRiskEvidence(t, db)
	if err := migration.Run(ctx); err != nil {
		t.Fatalf("retry after rolled-back migration: %v", err)
	}
	assertProbeMigrationRiskEvidence(t, db)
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
