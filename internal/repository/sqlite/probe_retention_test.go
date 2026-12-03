package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/migrations"
)

func retentionDB(t *testing.T) (*sql.DB, Config) {
	t.Helper()
	cfg := DefaultConfig(filepath.Join(t.TempDir(), "retention.db"))
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewMigrationRunner(db, migrations.FS).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, cfg
}

func retentionNode(t *testing.T, db *sql.DB, id string) domain.Node {
	t.Helper()
	nodes := NewNodeRepository(db)
	node := domain.Node{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
	if err := nodes.UpsertBatch(context.Background(), []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	got, err := nodes.GetByLogicalID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return *got
}

func seedRetentionProvider(t *testing.T, db *sql.DB, stamp time.Time) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO ip_risk_provider_settings(provider,schema_version,enabled,secret_reference,max_concurrency,
 requests_per_minute,daily_request_budget,per_request_timeout_ms,max_response_bytes,created_at,updated_at)
 VALUES('scamalytics','public-v1',1,'',2,60,1000,1000,4096,?,?)`, stamp.Format(probeTimeLayout), stamp.Format(probeTimeLayout))
	if err != nil {
		t.Fatal(err)
	}
}

func seedRetentionRisk(t *testing.T, db *sql.DB, id, node string, probeID any, stamp time.Time) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO ip_risk_observations(id,node_logical_id,exit_identity_digest,provider,provider_schema_version,
 observed_at,expires_at,status,score,network_class,evidence_digest,probe_observation_id)
 VALUES(?,?,'synthetic','scamalytics','public-v1',?,?,'available',20,'residential','synthetic',?)`, id, node, stamp.Format(probeTimeLayout), stamp.Add(time.Hour).Format(probeTimeLayout), probeID)
	if err != nil {
		t.Fatal(err)
	}
}

func assertRetentionCounts(t *testing.T, db *sql.DB, wants map[string]int) {
	t.Helper()
	for table, want := range wants {
		var got int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&got); err != nil || got != want {
			t.Fatalf("%s count=%d want=%d err=%v", table, got, want, err)
		}
	}
	var violations int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&violations); err != nil || violations != 0 {
		t.Fatalf("FK violations=%d err=%v", violations, err)
	}
}

// Same-day churn, mixed sources and concurrent terminal writers must converge
// on one global cap, without losing a failed current result to a late revision.
func TestProbeHistoryHardLimitConcurrentSameDayAndReopen(t *testing.T) {
	ctx := context.Background()
	db, cfg := retentionDB(t)
	node := retentionNode(t, db, "current")
	node.Server = "192.0.2.2"
	if err := NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	current, err := NewNodeRepository(db).GetByLogicalID(ctx, node.LogicalID)
	if err != nil || current.ConnectionRevision != 2 {
		t.Fatalf("fixture head=%+v err=%v", current, err)
	}
	node = *current
	churn := retentionNode(t, db, "churn")
	now := time.Now().UTC()
	base := now.Add(-2 * time.Hour)
	seedRetentionProvider(t, db, base)
	runs := NewProbeRunRepository(db)
	ledger := runs.(domain.ProbeItemRepository)
	obs := NewProbeObservationRepository(db)
	batches := NewProbeScheduleRepository(db)
	kinds := []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindIPRisk}
	batchList := make([]*domain.ProbeBatch, 0, 24)
	for i := 0; i < 24; i++ {
		id := fmt.Sprintf("run-%02d", i)
		stamp := base.Add(time.Duration(i) * time.Second)
		captured := churn
		if i < 4 {
			captured = node
		}
		if i == 2 || i == 3 {
			captured.ConnectionRevision = 1
		}
		actor := "manual"
		if i%2 == 1 {
			actor = "system:periodic-probe"
		}
		run := &domain.ProbeRun{ID: id, IdempotencyKey: id, ActorScope: actor, RequestFingerprint: "same-request", State: domain.ProbeRunStateQueued, CreatedAt: stamp, UpdatedAt: stamp, DeadlineAt: now.Add(time.Hour)}
		if err := runs.(domain.ProbePlannedRunRepository).CreatePlanned(ctx, run, []domain.Node{captured}, kinds); err != nil {
			t.Fatal(err)
		}
		for _, kind := range kinds {
			itemID := domain.ProbeItemID(id, captured.LogicalID, kind)
			for _, state := range []string{"queued", "running"} {
				if err := ledger.TransitionItem(ctx, itemID, state, ""); err != nil {
					t.Fatal(err)
				}
			}
			verdict := domain.VerdictAvailable
			if (kind == domain.ProbeKindBaseline && i == 1) || (kind == domain.ProbeKindIPRisk && i == 3) {
				verdict = domain.VerdictError
			}
			finished := now.Add(-time.Hour + time.Duration(i)*time.Second)
			observation := &domain.ProbeObservation{ID: id + "/" + string(kind), ProbeRunID: id, NodeLogicalID: captured.LogicalID, Kind: kind, Verdict: verdict, ConnectionRevision: &captured.ConnectionRevision, ObservedAt: finished,
				Attempt: &domain.ProbeAttemptEvidence{Executed: true, StartedAt: stamp, FinishedAt: finished}}
			if kind == domain.ProbeKindIPRisk && verdict == domain.VerdictAvailable {
				observation.RiskScore = "20"
			}
			if kind == domain.ProbeKindBaseline {
				observation.LatencyMS = 111
			}
			if err := obs.Create(ctx, observation); err != nil {
				t.Fatal(err)
			}
			if kind == domain.ProbeKindIPRisk && verdict == domain.VerdictAvailable {
				seedRetentionRisk(t, db, "risk-"+id, captured.LogicalID, observation.ID, finished)
			}
		}
		batch := &domain.ProbeBatch{ID: "batch-" + id, WindowAt: stamp, Generation: 1, State: domain.ProbeBatchStateRunning, CreatedAt: stamp, UpdatedAt: stamp, RunIDs: []string{id}}
		if err := batches.CreateBatch(ctx, batch); err != nil {
			t.Fatal(err)
		}
		batchList = append(batchList, batch)
	}
	active := &domain.ProbeRun{ID: "active", IdempotencyKey: "active", ActorScope: "manual", State: domain.ProbeRunStateQueued, CreatedAt: base.Add(-time.Hour), DeadlineAt: now.Add(time.Hour)}
	if err := runs.(domain.ProbePlannedRunRepository).CreatePlanned(ctx, active, []domain.Node{node}, kinds); err != nil {
		t.Fatal(err)
	}
	// Standalone legacy facts have no run. Their bounded current projection
	// must not create another unbounded history, nor qualify a failed probe.
	for i := 0; i < 3; i++ {
		seedRetentionRisk(t, db, fmt.Sprintf("standalone-%d", i), node.LogicalID, nil, base.Add(time.Duration(i)*time.Second))
	}
	// Confirm the older successful canonical score really qualified before
	// the failure; a missing score fixture cannot prove invalidation.
	var priorDecision int
	if err := db.QueryRow(`WITH `+currentRiskObservationsCTE+` SELECT COUNT(*) FROM current_risk_observations WHERE node_logical_id=?`, now.Add(-time.Hour).Format(probeTimeLayout), node.LogicalID).Scan(&priorDecision); err != nil || priorDecision != 1 {
		t.Fatalf("prior risk score did not qualify: %d %v", priorDecision, err)
	}
	start := make(chan struct{})
	results := make(chan error, 24)
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results <- runs.UpdateState(ctx, fmt.Sprintf("run-%02d", i), domain.ProbeRunStateSucceeded)
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, batch := range batchList {
		batch.State = domain.ProbeBatchStateSucceeded
		if err := batches.UpdateBatch(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	verify := func(db *sql.DB) {
		t.Helper()
		assertRetentionCounts(t, db, map[string]int{"probe_runs": 11, "probe_run_plans": 11, "probe_run_items": 22, "probe_batches": 10, "probe_batch_runs": 10, "probe_observations": 22, "ip_risk_observations": 11, "probe_run_receipts": 14})
		latest, err := NewProbeObservationRepository(db).ListLatestByNodes(ctx, []string{node.LogicalID}, nil)
		if err != nil {
			t.Fatal(err)
		}
		baseline, risk := latest[node.LogicalID][domain.ProbeKindBaseline], latest[node.LogicalID][domain.ProbeKindIPRisk]
		if baseline.ID != "run-01/baseline" || baseline.Verdict != domain.VerdictError || *baseline.ConnectionRevision != 2 || risk.ID != "run-03/ip_risk" || risk.Verdict != domain.VerdictError || risk.RiskSource != nil {
			t.Fatalf("lost failed current result: baseline=%+v risk=%+v", baseline, risk)
		}
		health, measured := domain.EvaluateBaselineHealth(&baseline, 2, now, 0)
		if health != domain.BaselineUnhealthy || measured {
			t.Fatalf("failed current attempt restored old health/latency: %s %t", health, measured)
		}
		if _, count, err := NewNodeRepository(db).List(ctx, domain.NodeFilter{LogicalIDs: []string{node.LogicalID}, HealthStatuses: []string{"unhealthy"}, Pagination: domain.Pagination{Page: 1, PageSize: 10}}); err != nil || count != 1 {
			t.Fatalf("filter diverged from retained current result: %d %v", count, err)
		}
		if _, err := NewProbeRunRepository(db).GetByID(ctx, "run-01"); err == nil {
			t.Fatal("pruned final result still depends on full run")
		}
		periodic, err := NewProbeRunRepository(db).(domain.ProbePeriodicItemRepository).ListLatestPeriodicItems(ctx, []domain.Node{node}, kinds, now.Add(time.Minute))
		if err != nil || periodic[node.LogicalID][domain.ProbeKindBaseline].RunID != "run-01" {
			t.Fatalf("checkpoint lost or old revision replaced it: %+v %v", periodic, err)
		}
		var riskDecisions int
		if err := db.QueryRow(`WITH `+currentRiskObservationsCTE+` SELECT COUNT(*) FROM current_risk_observations WHERE node_logical_id=?`, now.Format(probeTimeLayout), node.LogicalID).Scan(&riskDecisions); err != nil || riskDecisions != 0 {
			t.Fatalf("old risk resurrected after failure: %d %v", riskDecisions, err)
		}
	}
	verify(db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenAndMigrate(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	verify(reopened)
}

func TestProbeRetentionRiskCleanupRollsBackAndRestoresGuards(t *testing.T) {
	ctx := context.Background()
	db, _ := retentionDB(t)
	node := retentionNode(t, db, "risk-retention")
	now := time.Now().UTC()
	seedRetentionProvider(t, db, now)
	runs := NewProbeRunRepository(db)
	for i, id := range []string{"old", "keep"} {
		stamp := now.Add(time.Duration(i-2) * time.Hour)
		if err := runs.Create(ctx, &domain.ProbeRun{ID: id, IdempotencyKey: id, ActorScope: "test", State: domain.ProbeRunStateSucceeded, CreatedAt: stamp, UpdatedAt: stamp, DeadlineAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := NewProbeObservationRepository(db).Create(ctx, &domain.ProbeObservation{ID: id, ProbeRunID: id, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ObservedAt: stamp, ConnectionRevision: &node.ConnectionRevision}); err != nil {
			t.Fatal(err)
		}
		seedRetentionRisk(t, db, id, node.LogicalID, id, stamp)
	}
	if _, err := db.Exec(`CREATE TRIGGER fixture_retention_failure BEFORE DELETE ON probe_observations
 WHEN OLD.id='old' BEGIN SELECT RAISE(ABORT,'fixture retention failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := runs.PruneHistory(ctx, 1); err == nil || !strings.Contains(err.Error(), "fixture retention failure") {
		t.Fatalf("lost real prune failure: %v", err)
	}
	assertRetentionCounts(t, db, map[string]int{"probe_runs": 2, "probe_run_receipts": 0, "probe_observations": 2, "ip_risk_observations": 2})
	assertGuards := func() {
		t.Helper()
		for _, query := range []string{`UPDATE ip_risk_observations SET score=21 WHERE id='keep'`, `UPDATE ip_risk_observations SET probe_observation_id=NULL WHERE id='keep'`, `DELETE FROM ip_risk_observations WHERE id='keep'`} {
			if _, err := db.Exec(query); err == nil || !strings.Contains(err.Error(), "append-only") {
				t.Fatalf("ordinary mutation escaped guard: %s err=%v", query, err)
			}
		}
	}
	assertGuards()
	if _, err := db.Exec(`DROP TRIGGER fixture_retention_failure`); err != nil {
		t.Fatal(err)
	}
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	assertRetentionCounts(t, db, map[string]int{"probe_runs": 1, "probe_run_receipts": 1, "probe_observations": 1, "ip_risk_observations": 1})
	latest, err := NewProbeObservationRepository(db).GetByID(ctx, "keep")
	if err != nil || latest.RiskSource == nil || latest.RiskSource.Provider != "scamalytics" {
		t.Fatalf("current risk source lost: %+v %v", latest, err)
	}

	assertGuards()
}

func TestProbeReceiptUpgradeStartupPruneAndExpiry(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig(filepath.Join(t.TempDir(), "schema41.db"))
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 41); err != nil {
		t.Fatal(err)
	}
	// A real pre-42 database cannot use the current receipt-aware adapter.
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("legacy-%02d", i)
		stamp := now.Add(-time.Hour + time.Duration(i)*time.Second).Format(probeTimeLayout)
		if _, err := db.Exec(`INSERT INTO probe_runs(id,idempotency_key,actor_scope,config_revision,state,deadline_at,created_at,updated_at,request_fingerprint,failure_reason)
 VALUES(?,?,'actor','config','failed',?,?,?,'payload','worker_failed')`, id, id, stamp, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"upgrade", "reopen"} {
		db, err = OpenAndMigrate(ctx, cfg)
		if err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		if version, err := NewMigrationRunner(db, migrations.FS).LatestVersion(ctx); err != nil || version != 42 {
			t.Fatalf("%s version=%d err=%v", stage, version, err)
		}
		assertRetentionCounts(t, db, map[string]int{"probe_runs": 10, "probe_run_receipts": 2})
		repo := NewProbeRunRepository(db)
		receipt, err := repo.GetByIdempotencyKey(ctx, "actor", "legacy-00")
		if err != nil || receipt.ID != "legacy-00" || receipt.State != domain.ProbeRunStateFailed || receipt.RequestFingerprint != "payload" || receipt.ConfigRevision != "config" || receipt.FailureReason != "worker_failed" || receipt.ProgressAvailable || receipt.Progress != nil {
			t.Fatalf("%s receipt changed identity/outcome or invented details: %+v %v", stage, receipt, err)
		}
		if _, err := repo.GetByID(ctx, receipt.ID); err == nil {
			t.Fatal("receipt appeared as complete run history")
		}
		ledger := repo.(domain.ProbeItemRepository)
		for _, state := range []string{"queued", "running", "cancelled"} {
			err := ledger.TransitionItem(ctx, domain.ProbeItemID(receipt.ID, "target", domain.ProbeKindBaseline), state, "cancelled")
			if de, ok := domain.AsDomainError(err); !ok || de.Code != "item_terminal_or_out_of_order" {
				t.Fatalf("retired ledger was reopened or not recognized: state=%s err=%v", state, err)
			}
		}
		if err := ledger.TransitionItem(ctx, domain.ProbeItemID("not-accepted", "target", domain.ProbeKindBaseline), "cancelled", "cancelled"); err == nil {
			t.Fatal("missing receipt silently swallowed a missing item")
		}
		if err := repo.UpdateState(ctx, receipt.ID, domain.ProbeRunStateFailed); err != nil {
			t.Fatalf("late owner could not confirm original terminal outcome: %v", err)
		}
		if err := repo.UpdateState(ctx, receipt.ID, domain.ProbeRunStateSucceeded); err == nil {
			t.Fatal("late owner changed a retired terminal outcome")
		}
		if stage == "reopen" {
			if err := repo.(*probeRunRepository).pruneHistory(ctx, 10, now.Add(25*time.Hour)); err != nil {
				t.Fatal(err)
			}
			assertRetentionCounts(t, db, map[string]int{"probe_runs": 10, "probe_run_receipts": 0})
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProbeMaintenanceDeletesRiskLinksBeforeProbeEvidence(t *testing.T) {
	for _, operation := range []string{"orphan", "reset"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			db, _ := retentionDB(t)
			node := retentionNode(t, db, "maintenance-risk")
			now := time.Now().UTC()
			seedRetentionProvider(t, db, now)
			if err := NewProbeObservationRepository(db).Create(ctx, &domain.ProbeObservation{ID: "linked", ProbeRunID: "retired", NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ObservedAt: now}); err != nil {
				t.Fatal(err)
			}
			seedRetentionRisk(t, db, "linked", node.LogicalID, "linked", now)
			if operation == "orphan" {
				if count, err := PurgeOrphanNodesDB(ctx, db); err != nil || count != 1 {
					t.Fatalf("orphan purge count=%d err=%v", count, err)
				}
			} else {
				if _, err := db.Exec(`INSERT INTO probe_run_receipts(id,actor_scope,idempotency_key,request_fingerprint,config_revision,state,deadline_at,created_at,updated_at,failure_reason)
 VALUES('reset-receipt','test','reset-receipt','payload','','cancelled',?,?,?,'')`, now.Format(probeTimeLayout), now.Format(probeTimeLayout), now.Format(probeTimeLayout)); err != nil {
					t.Fatal(err)
				}
				if _, err := NewNodeResetRepository(db).ExecuteReset(ctx, false); err != nil {
					t.Fatal(err)
				}
			}
			assertRetentionCounts(t, db, map[string]int{"nodes": 0, "probe_observations": 0, "ip_risk_observations": 0, "probe_run_receipts": 0})
			var guards int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_schema WHERE type='trigger' AND name IN ('ip_risk_observations_no_delete','ip_risk_observations_no_update')`).Scan(&guards); err != nil || guards != 2 {
				t.Fatalf("maintenance lost append-only guards: %d %v", guards, err)
			}
		})
	}
}
