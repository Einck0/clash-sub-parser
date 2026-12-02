package probe_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

// Real service/repositories/runner; only the outbound HTTP/dial boundary is
// synthetic. Each fixture owns its database, deadline, and any scheduler.
type submissionFixture struct {
	ctx          context.Context
	db           *sql.DB
	nodes        domain.NodeRepository
	runs         domain.ProbeRunRepository
	observations domain.ProbeObservationRepository
}

func newSubmissionFixture(t *testing.T) submissionFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	db, err := sqlite.Open(sqlite.DefaultConfig(filepath.Join(t.TempDir(), "submission.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := sqlite.NewMigrationRunner(db, migrations.FS).Run(ctx); err != nil {
		t.Fatal(err)
	}
	return submissionFixture{ctx, db, sqlite.NewNodeRepository(db), sqlite.NewProbeRunRepository(db), sqlite.NewProbeObservationRepository(db)}
}

func (f submissionFixture) seed(t *testing.T, nodes ...domain.Node) {
	t.Helper()
	if err := f.nodes.UpsertBatch(f.ctx, nodes); err != nil {
		t.Fatal(err)
	}
}

func submissionNode(id string) domain.Node {
	return domain.Node{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
}

func requireSubmissionCounts(t *testing.T, f submissionFixture, runs, plans, items int) {
	t.Helper()
	var gotRuns, gotPlans, gotItems int
	if err := f.db.QueryRowContext(f.ctx, `SELECT (SELECT COUNT(*) FROM probe_runs),(SELECT COUNT(*) FROM probe_run_plans),(SELECT COUNT(*) FROM probe_run_items)`).Scan(&gotRuns, &gotPlans, &gotItems); err != nil {
		t.Fatal(err)
	}
	if gotRuns != runs || gotPlans != plans || gotItems != items {
		t.Fatalf("persisted runs/plans/items=%d/%d/%d, want %d/%d/%d", gotRuns, gotPlans, gotItems, runs, plans, items)
	}
}

func requireSubmissionError(t *testing.T, err error, code string) {
	t.Helper()
	de, ok := domain.AsDomainError(err)
	if !ok || de.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func TestServiceSubmissionAcceptsPlanAndFreezesSnapshot(t *testing.T) {
	f := newSubmissionFixture(t)
	node := submissionNode("accepted-node")
	node.Credentials.Transport = map[string]string{"path": "/accepted"}
	node.Credentials.ALPN = []string{"h2"}
	f.seed(t, node)
	accepted, err := f.nodes.GetByLogicalID(f.ctx, node.LogicalID)
	if err != nil {
		t.Fatal(err)
	}
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	seen := make(chan domain.Node, 1)
	runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs,
		probe.WithNodeScope(domain.NodeScopeAllAssets),
		probe.WithNodeDialer(func(_ context.Context, n domain.Node) (*http.Client, func() error, error) {
			seen <- n
			return mockHTTPClient(http.StatusNoContent, "", nil), nil, nil
		}))
	service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	ids, kinds := []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline}
	run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "snapshot", NodeLogicalIDs: ids, Kinds: kinds})
	if err != nil {
		t.Fatal(err)
	}
	before, err := service.Get(f.ctx, run.ID)
	if err != nil || before.State != domain.ProbeRunStateQueued || !before.ProgressAvailable || before.Source != "manual" || before.TargetNodeCount != 1 || before.Progress == nil || *before.Progress != (domain.ProbeProgress{Total: 1, Pending: 1}) {
		t.Fatalf("accepted plan not queryable: %+v error=%v", before, err)
	}
	// Neither later inventory nor caller-owned request slices may rewrite work.
	node.Server, node.Active = "192.0.2.2", false
	node.Credentials.Transport["path"] = "/changed"
	node.Credentials.ALPN[0] = "http/1.1"
	f.seed(t, node, submissionNode("later-node"))
	ids[0], kinds[0] = "later-node", domain.ProbeKindGeo
	current, err := f.nodes.GetByLogicalID(f.ctx, node.LogicalID)
	if err != nil || current.ConnectionRevision <= accepted.ConnectionRevision {
		t.Fatalf("fixture did not advance revision: %+v %v", current, err)
	}
	// A different service has no accepted connection snapshot. Its retry may
	// read the run, but must not re-plan it from now-ineligible inventory.
	foreign := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	retry, err := foreign.Create(f.ctx, probe.CreateRunCommand{Target: "selected", IdempotencyKey: "snapshot", NodeLogicalIDs: []string{node.LogicalID}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}})
	if err != nil || retry.ID != run.ID {
		t.Fatalf("idempotent retry revalidated current inventory: %+v %v", retry, err)
	}
	requireSubmissionError(t, foreign.TriggerRun(f.ctx, run.ID, ids, kinds, nil), "execution_owner_unconfirmed")
	foreignView, err := foreign.Get(f.ctx, run.ID)
	if err != nil || foreignView.ExecutionNote != "execution_owner_unconfirmed" || foreignView.State != domain.ProbeRunStateQueued {
		t.Fatalf("foreign GET must explain local snapshot gap without claiming running: %+v %v", foreignView, err)
	}
	requireSubmissionError(t, runner.Run(f.ctx, retry, ids, kinds), "probe_plan_exists")
	untouched, err := service.Get(f.ctx, run.ID)
	if err != nil || untouched.State != domain.ProbeRunStateQueued || untouched.Progress.Pending != 1 {
		t.Fatalf("foreign producer changed owner's run: %+v %v", untouched, err)
	}
	if err := service.TriggerRun(f.ctx, run.ID, ids, kinds, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-seen:
		if !reflect.DeepEqual(got, *accepted) {
			t.Fatalf("dial did not use accepted node snapshot: got revision=%d server=%s, want revision=%d server=%s", got.ConnectionRevision, got.Server, accepted.ConnectionRevision, accepted.Server)
		}
	default:
		t.Fatal("accepted node was not executed")
	}
	results, err := f.observations.ListByRun(f.ctx, run.ID)
	if err != nil || len(results) != 1 || results[0].NodeLogicalID != node.LogicalID || results[0].Kind != domain.ProbeKindBaseline || results[0].ConnectionRevision == nil || *results[0].ConnectionRevision != accepted.ConnectionRevision {
		t.Fatalf("wrong evidence identity/revision: %+v %v", results, err)
	}
	completed, err := service.Get(f.ctx, run.ID)
	if err != nil || completed.State != domain.ProbeRunStateSucceeded || *completed.Progress != (domain.ProbeProgress{Total: 1, Completed: 1}) {
		t.Fatalf("completion did not close accepted plan: %+v %v", completed, err)
	}
	foreignView, err = foreign.Get(f.ctx, run.ID)
	if err != nil || foreignView.ExecutionNote != "" || foreignView.State != domain.ProbeRunStateSucceeded {
		t.Fatalf("terminal owner completion must clear local warning: %+v %v", foreignView, err)
	}
	requireSubmissionCounts(t, f, 1, 1, 1)
}

func TestServiceSubmissionRejectsInvalidWorkWithoutPersistence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command probe.CreateRunCommand
		code    string
		empty   bool
		budget  int
	}{
		{name: "empty selection", command: probe.CreateRunCommand{Target: "selected"}, code: "empty_probe_selection"},
		{name: "all with IDs", command: probe.CreateRunCommand{Target: "all", NodeLogicalIDs: []string{"active"}}, code: "invalid_probe_target"},
		{name: "unknown target", command: probe.CreateRunCommand{Target: "everything"}, code: "invalid_probe_target"},
		{name: "unknown kind", command: probe.CreateRunCommand{NodeLogicalIDs: []string{"active"}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline, "typo"}}, code: "invalid_probe_kind"},
		{name: "partial target", command: probe.CreateRunCommand{Target: "selected", NodeLogicalIDs: []string{"active", "missing"}}, code: "invalid_probe_target"},
		{name: "inactive target", command: probe.CreateRunCommand{NodeLogicalIDs: []string{"inactive"}}, code: "invalid_probe_target"},
		{name: "padded target", command: probe.CreateRunCommand{NodeLogicalIDs: []string{" active "}}, code: "invalid_probe_target"},
		{name: "empty all", command: probe.CreateRunCommand{Target: "all"}, code: "no_probe_targets", empty: true},
		{name: "expanded budget", command: probe.CreateRunCommand{NodeLogicalIDs: []string{"active"}, Kinds: []domain.ProbeKind{domain.ProbeKindGeo}}, code: "probe_plan_too_large", budget: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSubmissionFixture(t)
			if !tc.empty {
				inactive := submissionNode("inactive")
				inactive.Active = false
				f.seed(t, submissionNode("active"), inactive)
			}
			budget := probe.DefaultRunBudget
			if tc.budget > 0 {
				budget.MaxTasks = tc.budget
			}
			runner := probe.NewDefaultRunner(f.nodes, f.observations, nil, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithRunBudget(budget))
			service := probe.NewService(f.runs, probe.WithRunner(runner))
			tc.command.IdempotencyKey = "rejected"
			_, err := service.Create(f.ctx, tc.command)
			requireSubmissionError(t, err, tc.code)
			requireSubmissionCounts(t, f, 0, 0, 0)
		})
	}
}

func TestServiceSubmissionIdempotencyUsesSemanticPayload(t *testing.T) {
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode("a"), submissionNode("b"))
	runner := probe.NewDefaultRunner(f.nodes, f.observations, nil, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets))
	service := probe.NewService(f.runs, probe.WithRunner(runner))
	command := probe.CreateRunCommand{ActorScope: "admin", IdempotencyKey: "semantic", Target: "selected", NodeLogicalIDs: []string{"b", "a", "a"}, Kinds: []domain.ProbeKind{domain.ProbeKindGeo, domain.ProbeKindBaseline, domain.ProbeKindGeo}, ConfigRevision: " revision "}
	run, err := service.Create(f.ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Cancel(context.Background(), run.ID)
	equivalent := command
	equivalent.Target, equivalent.ConfigRevision = "", "revision"
	equivalent.NodeLogicalIDs, equivalent.Kinds = []string{"a", "b"}, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}
	retry, err := service.Create(f.ctx, equivalent)
	if err != nil || retry.ID != run.ID {
		t.Fatalf("equivalent request was not deduplicated: %+v %v", retry, err)
	}
	for _, change := range []struct {
		name string
		edit func(*probe.CreateRunCommand)
	}{
		{"nodes", func(c *probe.CreateRunCommand) { c.NodeLogicalIDs = []string{"a"} }},
		{"kind", func(c *probe.CreateRunCommand) { c.Kinds = []domain.ProbeKind{domain.ProbeKindBaseline} }},
		{"scope", func(c *probe.CreateRunCommand) { c.Target, c.NodeLogicalIDs = "all", nil }},
		{"revision", func(c *probe.CreateRunCommand) { c.ConfigRevision = "other" }},
		{"deadline", func(c *probe.CreateRunCommand) { c.Deadline = time.Now().Add(time.Hour) }},
	} {
		t.Run(change.name, func(t *testing.T) {
			changed := equivalent
			change.edit(&changed)
			_, err := service.Create(f.ctx, changed)
			requireSubmissionError(t, err, "idempotency_payload_conflict")
		})
	}
	requireSubmissionCounts(t, f, 1, 1, 4)
}

// Both acceptors must observe a missing key before either inserts. This is a
// real SQLite uniqueness race, not repeated calls protected by one createMu.
type submissionRaceRuns struct {
	domain.ProbeRunRepository
	lookedUp atomic.Bool
	accepted atomic.Bool
	arrived  chan<- struct{}
	release  <-chan struct{}
}

func (r *submissionRaceRuns) GetByIdempotencyKey(ctx context.Context, actor, key string) (*domain.ProbeRun, error) {
	run, err := r.ProbeRunRepository.GetByIdempotencyKey(ctx, actor, key)
	if r.lookedUp.CompareAndSwap(false, true) {
		r.arrived <- struct{}{}
		select {
		case <-r.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return run, err
}

func (r *submissionRaceRuns) CreatePlanned(ctx context.Context, run *domain.ProbeRun, nodes []domain.Node, kinds []domain.ProbeKind) error {
	err := r.ProbeRunRepository.(domain.ProbePlannedRunRepository).CreatePlanned(ctx, run, nodes, kinds)
	if err == nil {
		r.accepted.Store(true)
	}
	return err
}

func TestServiceSubmissionConcurrentAcceptors(t *testing.T) {
	for _, different := range []bool{false, true} {
		name := "same payload"
		if different {
			name = "different payload"
		}
		t.Run(name, func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("race-node"))
			arrived, release := make(chan struct{}, 2), make(chan struct{})
			type result struct {
				run *domain.ProbeRun
				err error
			}
			results := make(chan result, 2)
			services := make([]*probe.Service, 2)
			repositories := make([]*submissionRaceRuns, 2)
			for i := range services {
				repo := &submissionRaceRuns{ProbeRunRepository: f.runs, arrived: arrived, release: release}
				repositories[i] = repo
				runner := probe.NewDefaultRunner(f.nodes, f.observations, nil, repo, probe.WithNodeScope(domain.NodeScopeAllAssets))
				services[i] = probe.NewService(repo, probe.WithRunner(runner))
				command := probe.CreateRunCommand{IdempotencyKey: "race", Target: "selected", NodeLogicalIDs: []string{"race-node"}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}}
				if i == 1 && different {
					command.Kinds = []domain.ProbeKind{domain.ProbeKindGeo}
				}
				go func(service *probe.Service, command probe.CreateRunCommand) {
					run, err := service.Create(f.ctx, command)
					results <- result{run, err}
				}(services[i], command)
			}
			for range 2 {
				select {
				case <-arrived:
				case <-f.ctx.Done():
					t.Fatal(f.ctx.Err())
				}
			}
			close(release)
			var runID string
			conflicts := 0
			for range 2 {
				select {
				case got := <-results:
					if got.err != nil {
						requireSubmissionError(t, got.err, "idempotency_payload_conflict")
						conflicts++
					} else if runID != "" && got.run.ID != runID {
						t.Fatal("concurrent equivalent requests created different runs")
					} else {
						runID = got.run.ID
					}
				case <-f.ctx.Done():
					t.Fatal(f.ctx.Err())
				}
			}
			wantConflicts := 0
			if different {
				wantConflicts = 1
			}
			if runID == "" || conflicts != wantConflicts {
				t.Fatalf("run=%q conflicts=%d want=%d", runID, conflicts, wantConflicts)
			}
			expectedItems := 1
			if different && repositories[1].accepted.Load() {
				expectedItems = 2 // the Geo request won; its plan includes baseline
			}
			requireSubmissionCounts(t, f, 1, 1, expectedItems)
			owners := 0
			for i, repo := range repositories {
				if repo.accepted.Load() {
					owners++
					if err := services[i].Cancel(f.ctx, runID); err != nil {
						t.Fatal(err)
					}
				}
			}
			if owners != 1 {
				t.Fatalf("accepting producers=%d, want 1", owners)
			}
		})
	}
}

func TestServiceSubmissionRetrySurvivesConcurrentInventoryRemoval(t *testing.T) {
	f := newSubmissionFixture(t)
	node := submissionNode("removed-after-acceptance")
	f.seed(t, node)
	gate := &nodeAdmissionBarrier{NodeRepository: f.nodes, entered: make(chan struct{}), resume: make(chan struct{})}
	ownerRunner := probe.NewDefaultRunner(f.nodes, f.observations, nil, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets))
	retryRunner := probe.NewDefaultRunner(gate, f.observations, nil, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets))
	owner := probe.NewService(f.runs, probe.WithRunner(ownerRunner))
	retrying := probe.NewService(f.runs, probe.WithRunner(retryRunner))
	command := probe.CreateRunCommand{IdempotencyKey: "inventory-race", Target: "selected", NodeLogicalIDs: []string{node.LogicalID}}
	type result struct {
		run *domain.ProbeRun
		err error
	}
	done := make(chan result, 1)
	go func() {
		run, err := retrying.Create(f.ctx, command)
		done <- result{run, err}
	}()
	select {
	case <-gate.entered:
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	// The retry has already observed absence. A different acceptor commits,
	// then the target ceases to be eligible before the retry's snapshot read.
	accepted, err := owner.Create(f.ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Cancel(context.Background(), accepted.ID)
	node.Active = false
	f.seed(t, node)
	close(gate.resume)
	select {
	case got := <-done:
		if got.err != nil || got.run.ID != accepted.ID || got.run.Progress == nil || got.run.Progress.Pending != 1 {
			t.Fatalf("accepted retry was invalidated by later inventory: %+v %v", got.run, got.err)
		}
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	requireSubmissionCounts(t, f, 1, 1, 1)
}

func TestServiceAcceptedPlanClosesOnCancelOrRecovery(t *testing.T) {
	for _, action := range []string{"cancel", "expire"} {
		t.Run(action, func(t *testing.T) {
			f := newSubmissionFixture(t)
			f.seed(t, submissionNode("a"), submissionNode("b"))
			now := time.Now().UTC()
			runner := probe.NewDefaultRunner(f.nodes, f.observations, nil, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets))
			service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithClock(func() time.Time { return now }))
			run, err := service.Create(f.ctx, probe.CreateRunCommand{Target: "all", IdempotencyKey: action, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}})
			if err != nil {
				t.Fatal(err)
			}
			want, reason := domain.ProbeRunStateCancelled, "cancelled"
			if action == "cancel" {
				if err := service.Cancel(f.ctx, run.ID); err != nil {
					t.Fatal(err)
				}
				if err := service.Cancel(f.ctx, run.ID); err != nil {
					t.Fatalf("cancel retry: %v", err)
				}
			} else {
				now = run.DeadlineAt.Add(time.Second)
				count, err := service.ExpireStaleRuns(f.ctx)
				if err != nil || count != 1 {
					t.Fatalf("expiry count=%d error=%v", count, err)
				}
				want, reason = domain.ProbeRunStateExpired, "deadline_exceeded"
			}
			if err := service.TriggerRun(f.ctx, run.ID, nil, nil, nil); err != nil {
				t.Fatalf("terminal run attempted to execute: %v", err)
			}
			got, err := service.Get(f.ctx, run.ID)
			if err != nil || got.State != want || got.Progress == nil || got.Progress.Total != 4 || got.Progress.Pending+got.Progress.Queued+got.Progress.Running != 0 {
				t.Fatalf("unclosed accepted run: %+v %v", got, err)
			}
			items, total, err := f.runs.(domain.ProbeItemRepository).ListItems(f.ctx, run.ID, 1, 100)
			if err != nil || total != 4 {
				t.Fatalf("items total=%d err=%v", total, err)
			}
			for _, item := range items {
				if item.State != string(want) || item.Reason != reason || item.ObservationID != nil || item.Verdict != nil || item.FinishedAt == nil {
					t.Fatalf("incorrect terminal item: %+v", item)
				}
			}
		})
	}
}

func TestServiceAcceptedSubmissionCancelDrainsAndDeduplicates(t *testing.T) {
	f := newSubmissionFixture(t)
	f.seed(t, submissionNode("a"), submissionNode("b"))
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	entered := make(chan struct{}, 1)
	var dials atomic.Int32
	runner := probe.NewDefaultRunner(f.nodes, f.observations, scheduler, f.runs, probe.WithNodeScope(domain.NodeScopeAllAssets), probe.WithNodeDialer(func(ctx context.Context, _ domain.Node) (*http.Client, func() error, error) {
		dials.Add(1)
		entered <- struct{}{}
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}))
	service := probe.NewService(f.runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	command := probe.CreateRunCommand{Target: "all", IdempotencyKey: "running-cancel", Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}}
	run, err := service.Create(f.ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Cancel(context.Background(), run.ID)
	done := make(chan error, 1)
	go func() { done <- service.TriggerRun(f.ctx, run.ID, nil, nil, nil) }()
	select {
	case <-entered:
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	retry, err := service.Create(f.ctx, command)
	if err != nil || retry.ID != run.ID {
		t.Fatalf("active retry: %+v %v", retry, err)
	}
	if err := service.TriggerRun(f.ctx, run.ID, nil, nil, nil); err != nil {
		t.Fatalf("duplicate trigger: %v", err)
	}
	if err := service.Cancel(f.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("producer result=%v", err)
		}
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	if err := scheduler.Drain(f.ctx); err != nil {
		t.Fatal(err)
	}
	got, err := service.Get(f.ctx, run.ID)
	if err != nil || got.State != domain.ProbeRunStateCancelled || *got.Progress != (domain.ProbeProgress{Total: 2, Cancelled: 2}) || dials.Load() != 1 {
		t.Fatalf("cancel result=%+v error=%v dials=%d", got, err, dials.Load())
	}
	if snapshot := scheduler.SnapshotNodePool(); snapshot.ActiveTaskCount+snapshot.QueuedTaskCount+snapshot.CallbackCount != 0 || len(snapshot.DrainingRunIDs) != 0 {
		t.Fatalf("resources not drained: %+v", snapshot)
	}
	requireSubmissionCounts(t, f, 1, 1, 2)
}
