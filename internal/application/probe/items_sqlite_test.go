package probe_test

import (
	"context"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

// Real runner + real SQLite + worker=1. Only the HTTP/dial boundary is
// synthetic; channels freeze execution so phases are facts, not timing guesses.
func TestProbeLedgerVerticalSlice(t *testing.T) {
	for _, scenario := range []string{"complete", "cancel", "dependency", "deduplicate"} {
		t.Run(scenario, func(t *testing.T) {
			probeLedgerVerticalSlice(t, scenario)
		})
	}
}

func probeLedgerVerticalSlice(t *testing.T, scenario string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := sqlite.Open(sqlite.DefaultConfig(filepath.Join(t.TempDir(), "ledger.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.NewMigrationRunner(db, migrations.FS).Run(ctx); err != nil {
		t.Fatal(err)
	}
	nodes := sqlite.NewNodeRepository(db)
	values := []domain.Node{{LogicalID: "ledger-a", DisplayName: "A", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}, {LogicalID: "ledger-b", DisplayName: "B", Protocol: domain.ProtocolSS, Server: "192.0.2.2", Port: 8388, Active: true}}
	if err := nodes.UpsertBatch(ctx, values); err != nil {
		t.Fatal(err)
	}
	runs := sqlite.NewProbeRunRepository(db)
	ledger := runs.(domain.ProbeItemRepository)
	observations := sqlite.NewProbeObservationRepository(db)
	run := &domain.ProbeRun{ID: "ledger-run", IdempotencyKey: "ledger-run", ActorScope: "admin", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Drain(ctx)
	entered, release := make(chan struct{}), make(chan struct{})
	var once, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	runner := probe.NewDefaultRunner(nodes, observations, scheduler, runs, probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithNodeDialer(func(dialCtx context.Context, _ domain.Node) (*http.Client, func() error, error) {
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-dialCtx.Done():
			if scenario == "cancel" {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return nil, nil, dialCtx.Err()
		}
		status := http.StatusNoContent
		if scenario == "dependency" {
			status = http.StatusForbidden
		}
		return mockHTTPClient(status, "", nil), func() error { return nil }, nil
	}))
	enqueued := make(chan struct{})
	done := make(chan error, 1)
	ids, kinds := []string{"ledger-a", "ledger-b"}, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}
	if scenario == "deduplicate" {
		ids = []string{"ledger-a", "ledger-a", "ledger-b", "ledger-b"}
		kinds = []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindBaseline, domain.ProbeKindGeo}
	}
	go func() {
		done <- runner.Run(probe.WithTasksEnqueuedHook(ctx, func() { close(enqueued) }), run, ids, kinds)
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-enqueued:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	current, err := runs.GetByID(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !current.ProgressAvailable || current.TargetNodeCount != 2 || current.Progress == nil || *current.Progress != (domain.ProbeProgress{Total: 4, Queued: 3, Running: 1}) {
		t.Fatalf("phase truth: %+v", current)
	}
	items, total, err := ledger.ListItems(ctx, run.ID, 1, 2)
	if err != nil || total != 4 || len(items) != 2 {
		t.Fatalf("pagination: items=%+v total=%d err=%v", items, total, err)
	}
	for _, item := range items {
		if item.ConnectionRevision == nil || *item.ConnectionRevision != 1 || item.ObservationID != nil {
			t.Fatalf("captured target: %+v", item)
		}
	}
	activity := scheduler.SnapshotNodePool()
	if activity.ActiveTaskCount != 1 || activity.QueuedTaskCount != 1 || activity.WorkerLimit != 1 || len(activity.Tasks) != 2 {
		t.Fatalf("activity units: %+v", activity)
	}
	for _, task := range activity.Tasks {
		if task.ItemID != task.RunID+"/"+task.NodeLogicalID || len(task.SelectedKinds) != 2 || activity.Unit != "node_lifecycle" {
			t.Fatalf("unsafe/unlinked activity %+v", task)
		}
	}
	if scenario == "cancel" {
		service := probe.NewService(runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
		if err := service.Cancel(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
		cancelled, err := runs.GetByID(ctx, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cancelled.State != domain.ProbeRunStateCancelled || cancelled.Progress.Cancelled != 4 {
			t.Fatalf("cancel facts %+v", cancelled)
		}
		if snap := scheduler.SnapshotNodePool(); len(snap.DrainingRunIDs) != 1 {
			t.Fatalf("missing resource drain %+v", snap)
		}
	}
	unblock()
	select {
	case err := <-done:
		if err != nil && scenario != "cancel" {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := scheduler.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if snap := scheduler.SnapshotNodePool(); snap.ActiveTaskCount != 0 || snap.QueuedTaskCount != 0 || snap.CallbackCount != 0 || len(snap.DrainingRunIDs) != 0 {
		t.Fatalf("resources not drained %+v", snap)
	}
	current, err = runs.GetByID(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantCompleted, wantSkipped, wantCancelled := 4, 0, 0
	if scenario == "dependency" {
		wantCompleted, wantSkipped = 2, 2
	}
	if scenario == "cancel" {
		wantCompleted, wantCancelled = 0, 4
	}
	if current.Progress.Total != 4 || current.Progress.Completed != wantCompleted || current.Progress.Skipped != wantSkipped || current.Progress.Cancelled != wantCancelled || current.Progress.Pending+current.Progress.Queued+current.Progress.Running != 0 {
		t.Fatalf("terminal ledger: %+v", current.Progress)
	}
	items, _, err = ledger.ListItems(ctx, run.ID, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.State != "completed" {
			if item.ObservationID != nil || item.Verdict != nil {
				t.Fatalf("non-executed item has fabricated evidence %+v", item)
			}
			if scenario == "dependency" && item.Reason != "dependency_skipped" {
				t.Fatalf("missing skip reason %+v", item)
			}
			continue
		}
		if item.ObservationID == nil || item.Verdict == nil {
			t.Fatalf("missing evidence link %+v", item)
		}
		obs, err := observations.GetByID(ctx, *item.ObservationID)
		if err != nil || obs.NodeLogicalID != item.NodeLogicalID || obs.Kind != item.Kind || obs.ConnectionRevision == nil || *obs.ConnectionRevision != *item.ConnectionRevision {
			t.Fatalf("evidence tuple: obs=%+v item=%+v err=%v", obs, item, err)
		}
	}
}
