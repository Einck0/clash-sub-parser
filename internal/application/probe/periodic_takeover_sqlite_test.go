package probe

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	"clash-sub-parser/migrations"
)

func TestPeriodicCoordinatorPlannedTakeoverPreservesAcceptedSnapshot(t *testing.T) {
	for _, mode := range []string{"startup recovery", "window takeover"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			db, err := sqlite.Open(sqlite.DefaultConfig(filepath.Join(t.TempDir(), "takeover.db")))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			if err := sqlite.NewMigrationRunner(db, migrations.FS).Run(ctx); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Truncate(time.Second)
			nodesRepo := sqlite.NewNodeRepository(db)
			nodes := []domain.Node{
				{LogicalID: "node-1", DisplayName: "Node 1", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "synthetic"}},
				{LogicalID: "node-2", DisplayName: "Node 2", Protocol: domain.ProtocolSS, Server: "192.0.2.2", Port: 8388, Active: true, Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "synthetic"}},
			}
			if err := nodesRepo.UpsertBatch(ctx, nodes); err != nil {
				t.Fatal(err)
			}
			stamp := now.Format(time.RFC3339Nano)
			if _, err := db.ExecContext(ctx, `INSERT INTO subscriptions (id,name,source_url_secret_ref,enabled,revision,created_at,updated_at) VALUES ('takeover-sub','Takeover fixture','secret://fixture',1,'1',?,?)`, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO subscription_fetches (id,subscription_id,started_at,finished_at,outcome) VALUES ('takeover-fetch','takeover-sub',?,?,'success')`, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			for i := range nodes {
				accepted, err := nodesRepo.GetByLogicalID(ctx, nodes[i].LogicalID)
				if err != nil {
					t.Fatal(err)
				}
				nodes[i] = *accepted
				if err := sqlite.NewNodeSourceRepository(db).Upsert(ctx, &domain.NodeSource{NodeLogicalID: accepted.LogicalID, SubscriptionID: "takeover-sub", LastSeenFetchID: "takeover-fetch"}); err != nil {
					t.Fatal(err)
				}
			}
			sqlitetest.AdoptSourceFixture(t, db, "takeover-sub", "takeover-fetch")
			schedules, runs := sqlite.NewProbeScheduleRepository(db), sqlite.NewProbeRunRepository(db)
			schedule := domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(300), Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, NextDueAt: &now, Generation: 1, UpdatedAt: now}
			if err := schedules.Update(ctx, &schedule); err != nil {
				t.Fatal(err)
			}
			acceptedRuns := make([]*domain.ProbeRun, 2)
			for i, node := range nodes {
				_, fingerprint, err := normalizeSubmission(CreateRunCommand{Target: "selected", NodeLogicalIDs: []string{node.LogicalID}, Kinds: schedule.Kinds})
				if err != nil {
					t.Fatal(err)
				}
				run := &domain.ProbeRun{ID: domain.MustNewUUIDv7(), IdempotencyKey: fmt.Sprintf("periodic:1:%s:%d", now.Format(time.RFC3339), i), ActorScope: "system:periodic-probe", State: domain.ProbeRunStateQueued, RequestFingerprint: fingerprint, DeadlineAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}
				if err := runs.(domain.ProbePlannedRunRepository).CreatePlanned(ctx, run, []domain.Node{node}, schedule.Kinds); err != nil {
					t.Fatal(err)
				}
				acceptedRuns[i] = run
			}
			// Chunk 0 really has committed observation/item evidence; chunk 1
			// has an accepted plan but its in-memory connection snapshot is gone.
			ledger := runs.(domain.ProbeItemRepository)
			first := acceptedRuns[0]
			if err := runs.UpdateState(ctx, first.ID, domain.ProbeRunStateRunning); err != nil {
				t.Fatal(err)
			}
			for _, state := range []string{"queued", "running"} {
				if err := ledger.TransitionItem(ctx, domain.ProbeItemID(first.ID, nodes[0].LogicalID, domain.ProbeKindBaseline), state, ""); err != nil {
					t.Fatal(err)
				}
			}
			observation := &domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: first.ID, NodeLogicalID: nodes[0].LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ConnectionRevision: &nodes[0].ConnectionRevision, EvidenceDigest: domain.ComputeProbeEvidenceDigest(first.ID, nodes[0].LogicalID, "fixture-v1", domain.VerdictAvailable, 204, "contract_matched"), ObservedAt: now}
			if err := sqlite.NewProbeObservationRepository(db).Create(ctx, observation); err != nil {
				t.Fatal(err)
			}
			if err := runs.UpdateState(ctx, first.ID, domain.ProbeRunStateSucceeded); err != nil {
				t.Fatal(err)
			}
			expiredLease := now.Add(-time.Second)
			batch := &domain.ProbeBatch{ID: domain.MustNewUUIDv7(), WindowAt: now, Generation: 1, Owner: "stopped-worker", LeaseUntil: &expiredLease, State: domain.ProbeBatchStateRunning, RunIDs: []string{first.ID, acceptedRuns[1].ID}, Counts: domain.ProbeBatchCounts{TotalNodes: 2, DispatchedRuns: 2, CompletedRuns: 1}, CreatedAt: now, UpdatedAt: now}
			if err := schedules.CreateBatch(ctx, batch); err != nil {
				t.Fatal(err)
			}
			// Current inventory must never replace the accepted item's revision.
			changed := nodes[1]
			changed.Server = "192.0.2.99"
			if err := nodesRepo.UpsertBatch(ctx, []domain.Node{changed}); err != nil {
				t.Fatal(err)
			}
			current, err := nodesRepo.GetByLogicalID(ctx, changed.LogicalID)
			if err != nil || current.ConnectionRevision <= nodes[1].ConnectionRevision {
				t.Fatalf("fixture did not advance the connection: %+v error=%v", current, err)
			}
			runner := &mockRunner{}
			coordinator := NewPeriodicCoordinator(schedules, nodesRepo, runs, runner, WithCoordinatorClock(func() time.Time { return now }), WithCoordinatorOwner("new-worker"), WithCoordinatorMaxTasks(1))
			wantBatchState, wantRunState, wantItemState := domain.ProbeBatchStateFailed, domain.ProbeRunStateQueued, "pending"
			if mode == "startup recovery" {
				wantBatchState, wantRunState, wantItemState = domain.ProbeBatchStateExpired, domain.ProbeRunStateExpired, "expired"
				for attempt := 0; attempt < 2; attempt++ {
					if err := coordinator.Recover(ctx); err != nil {
						t.Fatal(err)
					}
				}
			} else if err := coordinator.TriggerWindow(); err != nil {
				t.Fatal(err)
			}
			gotBatch, err := schedules.GetBatchByID(ctx, batch.ID)
			if err != nil || gotBatch.State != wantBatchState || gotBatch.Counts.CompletedRuns != 1 || gotBatch.Counts.DispatchedRuns != 2 || len(gotBatch.RunIDs) != 2 || len(runner.executedRuns) != 0 {
				t.Fatalf("planned takeover fabricated completion/execution: batch=%+v error=%v calls=%d", gotBatch, err, len(runner.executedRuns))
			}
			if mode == "window takeover" && (!strings.Contains(gotBatch.RedactedError, "execution_owner_unconfirmed") || !strings.Contains(gotBatch.RedactedError, acceptedRuns[1].ID)) {
				t.Fatalf("batch omitted unfinished plan identity: %+v", gotBatch)
			}
			for i, accepted := range acceptedRuns {
				got, err := runs.GetByID(ctx, accepted.ID)
				wantState := wantRunState
				if i == 0 {
					wantState = domain.ProbeRunStateSucceeded
				}
				if err != nil || got.State != wantState || got.RequestFingerprint != accepted.RequestFingerprint {
					t.Fatalf("original run changed: %+v error=%v", got, err)
				}
				items, total, err := ledger.ListItems(ctx, accepted.ID, 1, 100)
				if err != nil || total != 1 || len(items) != 1 || items[0].ConnectionRevision == nil || *items[0].ConnectionRevision != nodes[i].ConnectionRevision {
					t.Fatalf("accepted item identity/revision changed: %+v total=%d error=%v", items, total, err)
				}
				if i == 0 {
					if items[0].State != "completed" || items[0].ObservationID == nil || *items[0].ObservationID != observation.ID {
						t.Fatalf("completed evidence was overwritten: %+v", items[0])
					}
				} else if items[0].State != wantItemState || items[0].ObservationID != nil {
					t.Fatalf("unexecuted plan acquired invented evidence: %+v", items[0])
				}
			}
			var runCount, planCount, itemCount, observationCount int
			if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM probe_runs),(SELECT COUNT(*) FROM probe_run_plans),(SELECT COUNT(*) FROM probe_run_items),(SELECT COUNT(*) FROM probe_observations)`).Scan(&runCount, &planCount, &itemCount, &observationCount); err != nil {
				t.Fatal(err)
			}
			if runCount != 2 || planCount != 2 || itemCount != 2 || observationCount != 1 {
				t.Fatalf("takeover invented history: runs/plans/items/observations=%d/%d/%d/%d", runCount, planCount, itemCount, observationCount)
			}
		})
	}
}
