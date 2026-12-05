package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/migrations"
)

// Persist through the real plan/transition adapters. Timestamp overrides model
// historical precision, missing finished_at and a controlled scheduling clock.
func seedPeriodicTerminal(t *testing.T, db *sql.DB, id string, node domain.Node, kind domain.ProbeKind, source, state string, finished any, updated time.Time) {
	t.Helper()
	ctx := context.Background()
	runs := NewProbeRunRepository(db)
	// Explicit historical columns also support this helper's nonempty schema
	// 36 upgrade fixture, without making current adapters schema-aware.
	stamp := updated.UTC().Format(probeTimeLayout)
	if _, err := db.ExecContext(ctx, `INSERT INTO probe_runs(id,idempotency_key,actor_scope,state,created_at,updated_at,deadline_at)
 VALUES(?,?,'system:periodic-probe','queued',?,?,?)`, id, id, stamp, stamp, updated.Add(time.Hour).Format(probeTimeLayout)); err != nil {
		t.Fatal(err)
	}
	ledger := runs.(domain.ProbeItemRepository)
	// All fixtures share the same actor. Origin filtering must use the
	// persisted plan source, not infer it again from the actor string.
	if err := ledger.PlanItems(ctx, id, source, []domain.Node{node}, []domain.ProbeKind{kind}); err != nil {
		t.Fatal(err)
	}
	itemID := domain.ProbeItemID(id, node.LogicalID, kind)
	if state == "completed" {
		stored := node
		stored.DisplayName, stored.Protocol, stored.Server, stored.Port = "Fixture", domain.ProtocolSS, "192.0.2.1", 8388
		if err := NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{stored}); err != nil {
			t.Fatal(err)
		}
		for _, next := range []string{"queued", "running"} {
			if err := ledger.TransitionItem(ctx, itemID, next, ""); err != nil {
				t.Fatal(err)
			}
		}
		var revision *int64
		if node.ConnectionRevision > 0 {
			revision = &node.ConnectionRevision
		}
		observation := &domain.ProbeObservation{ID: "obs/" + id, ProbeRunID: id, NodeLogicalID: node.LogicalID, Kind: kind, Verdict: domain.VerdictAvailable, ObservedAt: updated, ConnectionRevision: revision}
		if err := NewProbeObservationRepository(db).Create(ctx, observation); err != nil {
			t.Fatal(err)
		}
	} else if state != "pending" {
		if state == "running" {
			if err := ledger.TransitionItem(ctx, itemID, "queued", ""); err != nil {
				t.Fatal(err)
			}
		}
		if err := ledger.TransitionItem(ctx, itemID, state, "fixture"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `UPDATE probe_run_items SET finished_at=?,updated_at=? WHERE id=?`, finished, updated.Format(time.RFC3339Nano), itemID); err != nil {
		t.Fatal(err)
	}
}

func TestLatestPeriodicItemsUsesPlanSourceRevisionAndExactTerminalTime(t *testing.T) {
	db := setupNodeProjectionDB(t)
	ctx := context.Background()
	runs := NewProbeRunRepository(db)
	reader := runs.(domain.ProbePeriodicItemRepository)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	node := domain.Node{LogicalID: "target", ConnectionRevision: 1}
	kind := domain.ProbeKindBaseline
	readWant := func(want string) {
		t.Helper()
		got, err := reader.ListLatestPeriodicItems(ctx, []domain.Node{node}, []domain.ProbeKind{kind}, base.Add(time.Minute))
		if err != nil || got[node.LogicalID][kind].RunID != want || len(got) != 1 || len(got[node.LogicalID]) != 1 {
			t.Fatalf("latest=%+v err=%v want run=%s", got, err, want)
		}
	}
	seedPeriodicTerminal(t, db, "whole-second", node, kind, "periodic", "skipped", base.Format(time.RFC3339Nano), base)
	seedPeriodicTerminal(t, db, "fractional", node, kind, "periodic", "failed", base.Add(time.Nanosecond).Format(time.RFC3339Nano), base)
	readWant("fractional")
	seedPeriodicTerminal(t, db, "offset", node, kind, "periodic", "cancelled", "2026-11-01T13:00:00.000000002+01:00", base)
	readWant("offset")
	seedPeriodicTerminal(t, db, "fallback-null", node, kind, "periodic", "expired", nil, base.Add(3*time.Nanosecond))
	readWant("fallback-null")
	seedPeriodicTerminal(t, db, "fallback-empty", node, kind, "periodic", "skipped", "", base.Add(4*time.Nanosecond))
	readWant("fallback-empty")
	for _, id := range []string{"tie-a", "tie-z"} {
		seedPeriodicTerminal(t, db, id, node, kind, "periodic", "skipped", base.Add(5*time.Nanosecond).Format(time.RFC3339Nano), base)
	}
	readWant("tie-z")
	for _, source := range []string{"manual", "maintenance", "unknown"} {
		seedPeriodicTerminal(t, db, source, node, kind, source, "skipped", base.Add(time.Second).Format(time.RFC3339Nano), base)
	}
	old := node
	old.ConnectionRevision = 2
	seedPeriodicTerminal(t, db, "other-revision", old, kind, "periodic", "skipped", base.Add(time.Second).Format(time.RFC3339Nano), base)
	old.ConnectionRevision = 0
	seedPeriodicTerminal(t, db, "unknown-revision", old, kind, "periodic", "skipped", base.Add(time.Second).Format(time.RFC3339Nano), base)
	other := domain.Node{LogicalID: "unrequested-node", ConnectionRevision: 1}
	seedPeriodicTerminal(t, db, "other-node", other, kind, "periodic", "skipped", base.Add(time.Second).Format(time.RFC3339Nano), base)
	seedPeriodicTerminal(t, db, "other-kind", node, domain.ProbeKindStreaming, "periodic", "skipped", base.Add(time.Second).Format(time.RFC3339Nano), base)
	for _, state := range []string{"pending", "queued", "running"} {
		seedPeriodicTerminal(t, db, state, node, kind, "periodic", state, base.Add(time.Second).Format(time.RFC3339Nano), base)
	}
	seedPeriodicTerminal(t, db, "future", node, kind, "periodic", "skipped", base.Add(time.Minute+time.Nanosecond).Format(time.RFC3339Nano), base)
	// finished_at is authoritative even if updated_at is much later.
	seedPeriodicTerminal(t, db, "old-finish-new-update", node, kind, "periodic", "skipped", base.Format(time.RFC3339Nano), base.Add(time.Hour))
	readWant("tie-z")
	unknown, err := reader.ListLatestPeriodicItems(ctx, []domain.Node{old}, []domain.ProbeKind{kind}, base.Add(time.Minute))
	if err != nil || unknown[node.LogicalID][kind].RunID != "unknown-revision" {
		t.Fatalf("unknown revision must match only NULL: %+v err=%v", unknown, err)
	}
	// Inclusive clock bound: a terminal stamp becomes eligible exactly at asOf.
	got, err := reader.ListLatestPeriodicItems(ctx, []domain.Node{node}, []domain.ProbeKind{kind}, base.Add(time.Minute+time.Nanosecond))
	if err != nil || got[node.LogicalID][kind].RunID != "future" {
		t.Fatalf("asOf equality lost: %+v err=%v", got, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_observations`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("execution history became observation evidence: count=%d err=%v", count, err)
	}
}

func TestLatestPeriodicItemsIncludesEveryTerminalState(t *testing.T) {
	db := setupNodeProjectionDB(t)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	var nodes []domain.Node
	states := []string{"completed", "skipped", "failed", "cancelled", "expired"}
	for _, state := range states {
		node := domain.Node{LogicalID: state, ConnectionRevision: 1}
		nodes = append(nodes, node)
		seedPeriodicTerminal(t, db, state, node, domain.ProbeKindBaseline, "periodic", state, base.Format(time.RFC3339Nano), base)
	}
	got, err := NewProbeRunRepository(db).(domain.ProbePeriodicItemRepository).ListLatestPeriodicItems(context.Background(), nodes, []domain.ProbeKind{domain.ProbeKindBaseline}, base)
	if err != nil || len(got) != len(states) {
		t.Fatalf("terminals=%+v err=%v", got, err)
	}
	for _, state := range states {
		if item := got[state][domain.ProbeKindBaseline]; item.State != state {
			t.Fatalf("terminal %s not retained: %+v", state, item)
		}
	}
}

func TestLatestPeriodicItemsBatchesBeyondSQLiteParameterLimit(t *testing.T) {
	db := setupNodeProjectionDB(t)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	nodes := make([]domain.Node, 1100)
	for i := range nodes {
		nodes[i] = domain.Node{LogicalID: fmt.Sprintf("node-%04d", i), ConnectionRevision: 1}
	}
	// A single real plan is enough to exercise all query batches.
	runs := NewProbeRunRepository(db)
	run := &domain.ProbeRun{ID: "batched", IdempotencyKey: "batched", ActorScope: "system:periodic-probe", State: domain.ProbeRunStateQueued, CreatedAt: base, DeadlineAt: base.Add(time.Hour)}
	if err := runs.(domain.ProbePlannedRunRepository).CreatePlanned(context.Background(), run, nodes, []domain.ProbeKind{domain.ProbeKindBaseline}); err != nil {
		t.Fatal(err)
	}
	if err := runs.UpdateState(context.Background(), run.ID, domain.ProbeRunStateSucceeded); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE probe_run_items SET finished_at=?,updated_at=? WHERE run_id='batched'`, base.Format(time.RFC3339Nano), base.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	reader := runs.(domain.ProbePeriodicItemRepository)
	got, err := reader.ListLatestPeriodicItems(context.Background(), nodes, []domain.ProbeKind{domain.ProbeKindBaseline}, base)
	if err != nil || len(got) != len(nodes) {
		t.Fatalf("batched targets=%d want=%d err=%v", len(got), len(nodes), err)
	}
	for _, node := range nodes {
		if got[node.LogicalID][domain.ProbeKindBaseline].RunID != run.ID {
			t.Fatalf("missing batched node %s", node.LogicalID)
		}
	}
	for _, empty := range []struct {
		nodes []domain.Node
		kinds []domain.ProbeKind
	}{{nil, []domain.ProbeKind{domain.ProbeKindBaseline}}, {nodes, nil}} {
		got, err := reader.ListLatestPeriodicItems(context.Background(), empty.nodes, empty.kinds, base)
		if err != nil || len(got) != 0 {
			t.Fatalf("empty request=%+v err=%v", got, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := reader.ListLatestPeriodicItems(ctx, nodes, []domain.ProbeKind{domain.ProbeKindBaseline}, base); err == nil {
		t.Fatal("cancelled read must not succeed")
	}
}

func TestPeriodicActivityCheckpointKeepsLatestAndRollsBackWithPrune(t *testing.T) {
	db := setupNodeProjectionDB(t)
	ctx := context.Background()
	runs := NewProbeRunRepository(db)
	reader := runs.(domain.ProbePeriodicItemRepository)
	nodes := NewNodeRepository(db)
	node := domain.Node{LogicalID: "checkpoint", DisplayName: "Synthetic", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	current, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil {
		t.Fatal(err)
	}
	node = *current
	kind := domain.ProbeKindBaseline
	now := domain.NowUTC()
	base := now.Add(-48 * time.Hour)
	seed := func(id, source string, revision int64, updated time.Time, finished any) {
		t.Helper()
		captured := node
		captured.ConnectionRevision = revision
		seedPeriodicTerminal(t, db, id, captured, kind, source, "skipped", finished, updated)
		if err := runs.UpdateState(ctx, id, domain.ProbeRunStateSucceeded); err != nil {
			t.Fatal(err)
		}
	}
	seed("older", "periodic", node.ConnectionRevision, base, nil)
	seed("latest-by-finish", "periodic", node.ConnectionRevision, base.Add(-time.Hour), base.Add(time.Nanosecond).Format(time.RFC3339Nano))
	seed("manual", "manual", node.ConnectionRevision, base.Add(time.Minute), nil)
	seed("unknown-revision", "periodic", 0, base.Add(2*time.Minute), nil)
	seed("future", "periodic", node.ConnectionRevision, base.Add(3*time.Minute), now.Add(time.Hour).Format(time.RFC3339Nano))
	seed("live-newer", "periodic", node.ConnectionRevision, base.Add(4*time.Minute), nil)
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint := func(want string) {
		t.Helper()
		var count int
		var id string
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(run_id),'') FROM probe_periodic_activity`).Scan(&count, &id); err != nil || count != 1 || id != want {
			t.Fatalf("checkpoint count=%d latest=%q want=%q error=%v", count, id, want, err)
		}
	}
	assertLatest := func(asOf time.Time, want string) {
		t.Helper()
		got, err := reader.ListLatestPeriodicItems(ctx, []domain.Node{node}, []domain.ProbeKind{kind}, asOf)
		if err != nil || got[node.LogicalID][kind].RunID != want {
			t.Fatalf("latest activity as of %v: %+v want=%q error=%v", asOf, got, want, err)
		}
	}
	assertCheckpoint("latest-by-finish")
	assertLatest(base.Add(time.Nanosecond), "latest-by-finish")
	assertLatest(now, "live-newer")
	seed("keep-manual", "manual", node.ConnectionRevision, base.Add(5*time.Minute), nil)
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fixture_fail_prune BEFORE DELETE ON probe_runs
		WHEN OLD.id='live-newer' BEGIN SELECT RAISE(ABORT,'fixture prune failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := runs.PruneHistory(ctx, 1); err == nil || !strings.Contains(err.Error(), "fixture prune failure") {
		t.Fatalf("expected actual delete failure, got %v", err)
	}
	assertCheckpoint("latest-by-finish")
	if _, err := runs.GetByID(ctx, "live-newer"); err != nil {
		t.Fatalf("failed prune removed the real run: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER fixture_fail_prune`); err != nil {
		t.Fatal(err)
	}
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint("live-newer")
	assertLatest(now, "live-newer")
	oldRevision := node.ConnectionRevision
	node.Server = "192.0.2.2"
	if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	current, err = nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil || current.ConnectionRevision <= oldRevision {
		t.Fatalf("fixture did not advance the revision: %+v error=%v", current, err)
	}
	node = *current
	// A current-revision attempt replaces an old-revision checkpoint even if
	// its finish is earlier; a later-arriving stale revision cannot replace it.
	seed("new-revision", "periodic", node.ConnectionRevision, base.Add(-2*time.Hour), nil)
	seed("late-old-revision", "periodic", oldRevision, base.Add(-time.Hour), base.Add(3*time.Minute).Format(time.RFC3339Nano))
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint("new-revision")
	assertLatest(now, "new-revision")
	seed("older-current-revision", "periodic", node.ConnectionRevision, base.Add(-3*time.Hour), nil)
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint("new-revision")
	assertLatest(now, "new-revision")
	// Even after multiple prunes the node/kind has just one checkpoint; a
	// physical inventory delete must remove it rather than outlive the node.
	if err := WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM node_connection_heads WHERE logical_id=?`, node.LogicalID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE logical_id=?`, node.LogicalID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_periodic_activity`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("node deletion left %d checkpoints: %v", remaining, err)
	}
}

func TestPeriodicTerminalIndexUpgradePreservesNonempty36AndUsesTargetSeek(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig(filepath.Join(t.TempDir(), "periodic-upgrade.db"))
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	runner := NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 36); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	node := domain.Node{LogicalID: "retained", ConnectionRevision: 1}
	seedPeriodicTerminal(t, db, "retained", node, domain.ProbeKindBaseline, "periodic", "skipped", base.Format(time.RFC3339Nano), base)
	seedPeriodicTerminal(t, db, "retained-observation", domain.Node{LogicalID: "observed", ConnectionRevision: 1}, domain.ProbeKindBaseline, "periodic", "completed", base.Format(time.RFC3339Nano), base)
	const filename = "000038_probe_periodic_terminal_lookup.sql"
	migrationSQL, err := migrations.FS.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	// A failure after creating the index must roll DDL and the version marker
	// back together; the unchanged real migration can then be retried.
	fault := fstest.MapFS{filename: &fstest.MapFile{Data: []byte(string(migrationSQL) + "\nSELECT * FROM missing_periodic_migration_fixture;\n")}}
	if err := NewMigrationRunner(db, fault).Run(ctx); err == nil {
		t.Fatal("injected migration failure was not reported")
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_schema WHERE name='idx_probe_items_periodic_terminal'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed migration committed index: count=%d err=%v", count, err)
	}
	if version, err := runner.LatestVersion(ctx); err != nil || version != 36 {
		t.Fatalf("failed migration advanced schema: version=%d err=%v", version, err)
	}
	for _, stage := range []string{"upgrade", "idempotent rerun"} {
		if err := runner.Run(ctx); err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		version, err := runner.LatestVersion(ctx)
		if err != nil || version != 43 {
			t.Fatalf("%s version=%d err=%v", stage, version, err)
		}
		got, err := NewProbeRunRepository(db).(domain.ProbePeriodicItemRepository).ListLatestPeriodicItems(ctx, []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline}, base)
		if err != nil || got[node.LogicalID][domain.ProbeKindBaseline].RunID != "retained" {
			t.Fatalf("%s changed retained history: %+v err=%v", stage, got, err)
		}
	}
	if err := CheckSubscriptionStorageReady(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenAndMigrate(ctx, cfg)
	if err != nil {
		t.Fatalf("reopen schema 43: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_observations WHERE id='obs/retained-observation' AND verdict='available' AND observed_at=?`, base.Format(probeTimeLayout)).Scan(&count); err != nil || count != 1 {
		t.Fatalf("migration/reopen changed saved evidence: count=%d err=%v", count, err)
	}
	got, err := NewProbeRunRepository(db).(domain.ProbePeriodicItemRepository).ListLatestPeriodicItems(ctx, []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline}, base)
	if err != nil || got[node.LogicalID][domain.ProbeKindBaseline].RunID != "retained" {
		t.Fatalf("reopen lost terminal history: %+v err=%v", got, err)
	}
	var partial int
	if err := db.QueryRowContext(ctx, `SELECT partial FROM pragma_index_list('probe_run_items') WHERE name='idx_probe_items_periodic_terminal'`).Scan(&partial); err != nil || partial != 1 {
		t.Fatalf("terminal partial index missing: partial=%d err=%v", partial, err)
	}
	query := "EXPLAIN QUERY PLAN " + fmt.Sprintf(latestPeriodicItemsSQL, "(?,?)", "?")
	rows, err := db.QueryContext(ctx, query, node.LogicalID, node.ConnectionRevision,
		string(domain.ProbeKindBaseline), base.Format(probeTimeLayout),
		string(domain.ProbeKindBaseline), base.Format(probeTimeLayout))
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan, "\n")
	checkpointSeek, fleetScan := false, false
	for _, step := range plan {
		fields := strings.Fields(step)
		if len(fields) >= 2 && fields[0] == "SCAN" && (fields[1] == "i" || fields[1] == "a") {
			fleetScan = true
		}
		if strings.HasPrefix(step, "SEARCH a USING ") && strings.Contains(step, "(node_logical_id=? AND kind=?)") {
			checkpointSeek = true
		}
	}
	if !strings.Contains(joined, "SEARCH i USING INDEX idx_probe_items_periodic_terminal (node_logical_id=? AND kind=? AND connection_revision=?)") || !checkpointSeek || fleetScan {
		t.Fatalf("periodic reader must seek target histories and checkpoints, not scan fleet items:\n%s", joined)
	}
	var violations int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&violations); err != nil || violations != 0 {
		t.Fatalf("migration foreign keys=%d err=%v", violations, err)
	}
}
