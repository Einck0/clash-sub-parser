package probe

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

// Exercise the actual default pruning boundary and a process-style
// reopen with real persisted plans, ledger and inventory. The sweep clock,
// candidate snapshot and execution boundary are controlled; no network runs.
func TestPeriodicSkippedActivitySurvivesPruneAndReopen(t *testing.T) {
	for _, mode := range []string{"seven-day expiry", "connection changed"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "periodic-retention.db"))
			db, err := sqlite.Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if db != nil {
					_ = db.Close()
				}
			})
			migration := sqlite.NewMigrationRunner(db, migrations.FS)
			if err := migration.RunUpTo(ctx, 38); err != nil {
				t.Fatal(err)
			}
			nodes := sqlite.NewNodeRepository(db)
			node := domain.Node{LogicalID: "periodic-retention", DisplayName: "Synthetic", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
			if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
				t.Fatal(err)
			}
			stored, err := nodes.GetByLogicalID(ctx, node.LogicalID)
			if err != nil {
				t.Fatal(err)
			}
			node = *stored
			now := domain.NowUTC().Truncate(time.Second)
			finished := now.Add(-48 * time.Hour)
			// Seed genuine schema-38 history with its historical columns, not
			// today's adapter which requires the receipts migration.
			stamp := finished.Format(time.RFC3339Nano)
			if _, err := db.ExecContext(ctx, `INSERT INTO probe_runs(id,idempotency_key,actor_scope,state,created_at,updated_at,deadline_at)
 VALUES('real-skipped','real-skipped','system:periodic-probe','succeeded',?,?,?)`, stamp, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO probe_run_plans(run_id,source,kinds,target_node_count) VALUES('real-skipped','periodic','["baseline"]',1);
 INSERT INTO probe_run_items(id,run_id,node_logical_id,kind,connection_revision,state,created_at,updated_at,finished_at)
 VALUES(?,'real-skipped',?,'baseline',?,'skipped',?,?,?)`, domain.ProbeItemID("real-skipped", node.LogicalID, domain.ProbeKindBaseline), node.LogicalID, node.ConnectionRevision, stamp, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			runs := sqlite.NewProbeRunRepository(db)
			for i := 0; i < 100; i++ {
				id := fmt.Sprintf("newer-display-%03d", i)
				stamp := now.Add(-26*time.Hour + time.Duration(i)*time.Second)
				if _, err := db.ExecContext(ctx, `INSERT INTO probe_runs(id,idempotency_key,actor_scope,state,created_at,updated_at,deadline_at)
 VALUES(?,?,'fixture:display','succeeded',?,?,?)`, id, id, stamp.Format(time.RFC3339Nano), stamp.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
					t.Fatal(err)
				}
			}
			// Existing schema-38 history must survive the new migration before
			// the first pruning call, without reconstructing missing evidence.
			if err := migration.Run(ctx); err != nil {
				t.Fatal(err)
			}
			if err := runs.PruneHistory(ctx, domain.DefaultProbeHistoryLimit); err != nil {
				t.Fatal(err)
			}
			for table, want := range map[string]int{"probe_runs": 10, "probe_run_plans": 0, "probe_run_items": 0, "probe_observations": 0, "probe_periodic_activity": 1} {
				var count int
				if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != want {
					t.Fatalf("after real prune %s count=%d want=%d error=%v", table, count, want, err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = sqlite.OpenAndMigrate(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			runs = sqlite.NewProbeRunRepository(db)
			activity, err := runs.(domain.ProbePeriodicItemRepository).ListLatestPeriodicItems(ctx, []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline}, now)
			item := activity[node.LogicalID][domain.ProbeKindBaseline]
			if err != nil || item.RunID != "real-skipped" || item.ID != domain.ProbeItemID("real-skipped", node.LogicalID, domain.ProbeKindBaseline) || item.State != "skipped" || item.FinishedAt == nil || !item.FinishedAt.Equal(finished) || item.ObservationID != nil || item.Verdict != nil {
				t.Fatalf("reopen lost or fabricated authentic activity: %+v error=%v", item, err)
			}
			inventory := &memoryNodeRepo{nodes: []domain.Node{node}}
			schedules := newMemoryScheduleRepo(domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(604800), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, NextDueAt: &now, Generation: 1})
			runner := &mockRunner{}
			coordinator := NewPeriodicCoordinator(schedules, inventory, runs, runner, WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorObservations(sqlite.NewProbeObservationRepository(db)))
			assertNotDue := func() {
				t.Helper()
				if err := coordinator.TriggerWindow(); err != nil {
					t.Fatal(err)
				}
				if len(runner.executedRuns) != 0 {
					t.Fatalf("pruned skipped attempt redispatched before effective interval: now=%v runs=%v", now, runner.executedRuns)
				}
			}
			assertNotDue()
			now = now.Add(time.Minute)
			assertNotDue()
			if mode == "connection changed" {
				node.Server = "192.0.2.2"
				nodes = sqlite.NewNodeRepository(db)
				if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
					t.Fatal(err)
				}
				changed, err := nodes.GetByLogicalID(ctx, node.LogicalID)
				if err != nil || changed.ConnectionRevision <= node.ConnectionRevision {
					t.Fatalf("fixture did not advance actual revision: %+v error=%v", changed, err)
				}
				inventory.nodes[0] = *changed
				now = now.Add(time.Minute)
			} else {
				now = finished.Add(7*24*time.Hour - time.Minute)
				assertNotDue()
				now = finished.Add(7 * 24 * time.Hour)
			}
			if err := coordinator.TriggerWindow(); err != nil {
				t.Fatal(err)
			}
			if len(runner.executedRuns) != 1 {
				t.Fatalf("%s did not admit the genuinely due revision: %v", mode, runner.executedRuns)
			}
			var observations int
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_observations`).Scan(&observations); err != nil || observations != 0 {
				t.Fatalf("retention invented observations: count=%d error=%v", observations, err)
			}
		})
	}
}
