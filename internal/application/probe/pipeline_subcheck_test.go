package probe_test

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	"clash-sub-parser/migrations"
)

// setupPipelineSQLite initializes a real SQLite database with all migrations applied.
func setupPipelineSQLite(t *testing.T) *sql.DB {
	t.Helper()
	cfg := sqlite.Config{
		Path:        fmt.Sprintf("file:test_pipeline_%d?mode=memory&cache=shared", time.Now().UnixNano()),
		BusyTimeout: 5 * time.Second,
		ForeignKeys: true,
		WALMode:     false,
	}
	db, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatalf("failed to open test sqlite db: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.Run(context.Background()); err != nil {
		t.Fatalf("failed to run migrations on test db: %v", err)
	}
	return db
}

// 1. alive failure skips media & speed
func TestPipelineAliveFailureSkipsMediaAndSpeed(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_pass"] = domain.Node{LogicalID: "node_pass", Protocol: domain.ProtocolSS, Active: true}
	nodesRepo.items["node_dead"] = domain.Node{LogicalID: "node_dead", Protocol: domain.ProtocolVMess, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	var reqMu sync.Mutex
	nodeRequests := make(map[string][]string)

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			client := &http.Client{
				Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					reqMu.Lock()
					nodeRequests[node.LogicalID] = append(nodeRequests[node.LogicalID], req.URL.String())
					reqMu.Unlock()

					// node_dead returns 503 for generate_204 baseline
					if node.LogicalID == "node_dead" {
						return &http.Response{
							StatusCode: http.StatusServiceUnavailable,
							Header:     make(http.Header),
							Body:       io.NopCloser(strings.NewReader("service unavailable")),
							Request:    req,
						}, nil
					}

					// node_pass returns valid 204 for baseline, 200 for others
					if strings.Contains(req.URL.Path, "generate_204") {
						return &http.Response{
							StatusCode: http.StatusNoContent,
							Header:     make(http.Header),
							Body:       io.NopCloser(strings.NewReader("")),
							Request:    req,
						}, nil
					}
					if strings.Contains(req.URL.Path, "__down") {
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     make(http.Header),
							Body:       io.NopCloser(strings.NewReader(strings.Repeat("x", 4096))),
							Request:    req,
						}, nil
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader("<html>ok</html>")),
						Request:    req,
					}, nil
				}),
			}
			return client, nil, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:         "run_alive_funnel",
		State:      domain.ProbeRunStateQueued,
		DeadlineAt: time.Now().Add(time.Minute),
	}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}

	kinds := []domain.ProbeKind{
		domain.ProbeKindBaseline,
		domain.ProbeKindStreaming,
		domain.ProbeKindSpeed,
	}
	if err := runner.Run(context.Background(), run, []string{"node_pass", "node_dead"}, kinds); err != nil {
		t.Fatalf("runner.Run: %v", err)
	}

	reqMu.Lock()
	deadReqs := len(nodeRequests["node_dead"])
	passReqs := len(nodeRequests["node_pass"])
	reqMu.Unlock()

	// node_dead must only execute baseline (1 request) and NEVER enter stage 2 or stage 3
	if deadReqs != 1 {
		t.Fatalf("expected node_dead to have exactly 1 request (baseline), got %d: %v", deadReqs, nodeRequests["node_dead"])
	}
	if passReqs < 3 {
		t.Fatalf("expected node_pass to have at least 3 requests, got %d", passReqs)
	}

	obs, err := obsRepo.ListByRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var deadObsCount, passObsCount int
	for _, o := range obs {
		if o.NodeLogicalID == "node_dead" {
			deadObsCount++
			if o.Verdict == domain.VerdictAvailable {
				t.Fatalf("dead node observation should not be available: %+v", o)
			}
		}
		if o.NodeLogicalID == "node_pass" {
			passObsCount++
		}
	}
	if deadObsCount != 3 {
		t.Fatalf("expected baseline plus 2 dependency_skipped observations for node_dead, got %d", deadObsCount)
	}
	if passObsCount != 3 {
		t.Fatalf("expected 3 observations for node_pass (baseline, streaming, speed), got %d", passObsCount)
	}
}

// Speed and selected children share the node slot, not independent stage caps.
func TestPipelineSpeedAndStreamingRunConcurrently(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()
	nodesRepo.items["node_sync"] = domain.Node{LogicalID: "node_sync", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	mediaStarted, speedStarted := make(chan struct{}), make(chan struct{})
	var mediaOnce, speedOnce sync.Once
	var violation atomic.Bool

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			client := &http.Client{
				Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if strings.Contains(req.URL.Path, "generate_204") {
						return &http.Response{
							StatusCode: http.StatusNoContent,
							Body:       io.NopCloser(strings.NewReader("")),
							Request:    req,
						}, nil
					}
					// Each branch must start while the other is still in flight.
					if strings.Contains(req.URL.Host, "netflix") || strings.Contains(req.URL.Host, "fast.com") ||
						strings.Contains(req.URL.Host, "youtube") || strings.Contains(req.URL.Host, "disney") {
						mediaOnce.Do(func() { close(mediaStarted) })
						select {
						case <-speedStarted:
						case <-req.Context().Done():
							violation.Store(true)
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader("ok")),
							Request:    req,
						}, nil
					}
					if strings.Contains(req.URL.Path, "__down") {
						speedOnce.Do(func() { close(speedStarted) })
						select {
						case <-mediaStarted:
						case <-req.Context().Done():
							violation.Store(true)
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader(strings.Repeat("x", 4096))),
							Request:    req,
						}, nil
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Request: req}, nil
				}),
			}
			return client, nil, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:         "run_phase_ordering",
		State:      domain.ProbeRunStateQueued,
		DeadlineAt: time.Now().Add(time.Minute),
	}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}

	kinds := []domain.ProbeKind{
		domain.ProbeKindBaseline,
		domain.ProbeKindStreaming,
		domain.ProbeKindSpeed,
	}
	if err := runner.Run(context.Background(), run, []string{"node_sync"}, kinds); err != nil {
		t.Fatalf("runner.Run: %v", err)
	}

	if violation.Load() {
		t.Fatal("speed and streaming waited on a stage barrier")
	}
	select {
	case <-mediaStarted:
	default:
		t.Fatal("streaming never started")
	}
	select {
	case <-speedStarted:
	default:
		t.Fatal("speed never started")
	}
}

// All network branches are bounded by two live node plans, not child permits.
func TestPipelineNodeConcurrencyBounds(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	for i := 1; i <= 6; i++ {
		id := fmt.Sprintf("node_%02d", i)
		nodesRepo.items[id] = domain.Node{LogicalID: id, Protocol: domain.ProtocolSS, Active: true}
	}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	var (
		curAlive, maxAlive atomic.Int32
		curMedia, maxMedia atomic.Int32
		curSpeed, maxSpeed atomic.Int32
	)

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			client := &http.Client{
				Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					switch {
					case strings.Contains(req.URL.Path, "generate_204"):
						cur := curAlive.Add(1)
						for prev := maxAlive.Load(); cur > prev && !maxAlive.CompareAndSwap(prev, cur); prev = maxAlive.Load() {
						}
						time.Sleep(20 * time.Millisecond)
						curAlive.Add(-1)
						return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil

					case strings.Contains(req.URL.Host, "netflix") || strings.Contains(req.URL.Host, "fast.com") ||
						strings.Contains(req.URL.Host, "youtube") || strings.Contains(req.URL.Host, "disney"):
						cur := curMedia.Add(1)
						for prev := maxMedia.Load(); cur > prev && !maxMedia.CompareAndSwap(prev, cur); prev = maxMedia.Load() {
						}
						time.Sleep(20 * time.Millisecond)
						curMedia.Add(-1)
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Request: req}, nil

					case strings.Contains(req.URL.Path, "__down"):
						cur := curSpeed.Add(1)
						for prev := maxSpeed.Load(); cur > prev && !maxSpeed.CompareAndSwap(prev, cur); prev = maxSpeed.Load() {
						}
						time.Sleep(20 * time.Millisecond)
						curSpeed.Add(-1)
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", 4096))), Request: req}, nil
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Request: req}, nil
				}),
			}
			return client, nil, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:         "run_stage_concurrency",
		State:      domain.ProbeRunStateQueued,
		DeadlineAt: time.Now().Add(time.Minute),
	}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}

	kinds := []domain.ProbeKind{
		domain.ProbeKindBaseline,
		domain.ProbeKindStreaming,
		domain.ProbeKindSpeed,
	}
	if err := runner.Run(context.Background(), run, nil, kinds); err != nil {
		t.Fatalf("runner.Run: %v", err)
	}

	if maxAlive.Load() > 2 {
		t.Fatalf("expected Alive peak concurrency <= 2, got %d", maxAlive.Load())
	}
	// Streaming has three parallel platforms per admitted node.
	if maxMedia.Load() > 6 {
		t.Fatalf("expected Media peak <= 6 (2 nodes x 3 platforms), got %d", maxMedia.Load())
	}
	if maxSpeed.Load() > 2 {
		t.Fatalf("expected Speed peak <= 2 nodes, got %d", maxSpeed.Load())
	}
}

// 4. 用户单选与混选 (Single-select and mixed-select probe kinds)
func TestPipelineUserSelectionsSingleAndMixed(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()
	nodesRepo.items["node_sel"] = domain.Node{LogicalID: "node_sel", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			return contractAwareMockHTTPClient(), nil, nil
		}),
	)

	t.Run("single_select_speed_only", func(t *testing.T) {
		run := &domain.ProbeRun{ID: "run_single_speed", IdempotencyKey: "key_single_speed", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
		if err := runsRepo.Create(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		if err := runner.Run(context.Background(), run, []string{"node_sel"}, []domain.ProbeKind{domain.ProbeKindSpeed}); err != nil {
			t.Fatalf("Run speed: %v", err)
		}
		obs, _ := obsRepo.ListByRun(context.Background(), run.ID)
		if len(obs) != 2 {
			t.Fatalf("expected baseline and speed observations, got: %+v", obs)
		}
		baseline := requireFixtureObservationByKind(t, obs, domain.ProbeKindBaseline)
		if baseline.Verdict != domain.VerdictAvailable {
			t.Fatalf("expected passing baseline, got: %+v", baseline)
		}
		speed := requireFixtureObservationByKind(t, obs, domain.ProbeKindSpeed)
		if speed.Verdict != domain.VerdictAvailable || speed.Throughput == nil || *speed.Throughput <= 0 {
			t.Fatalf("expected valid speed observation with positive throughput, got: %+v", speed)
		}
	})

	t.Run("mixed_select_streaming_and_speed_without_baseline", func(t *testing.T) {
		run := &domain.ProbeRun{ID: "run_mixed_stream_speed", IdempotencyKey: "key_mixed_stream_speed", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
		if err := runsRepo.Create(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		kinds := []domain.ProbeKind{domain.ProbeKindStreaming, domain.ProbeKindSpeed}
		if err := runner.Run(context.Background(), run, []string{"node_sel"}, kinds); err != nil {
			t.Fatalf("Run mixed: %v", err)
		}
		obs, _ := obsRepo.ListByRun(context.Background(), run.ID)
		if len(obs) != 3 {
			t.Fatalf("expected 3 observations (baseline, streaming, speed), got %d", len(obs))
		}
	})

	t.Run("mixed_select_baseline_and_speed_skips_stage2", func(t *testing.T) {
		run := &domain.ProbeRun{ID: "run_mixed_base_speed", IdempotencyKey: "key_mixed_base_speed", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
		if err := runsRepo.Create(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		kinds := []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindSpeed}
		if err := runner.Run(context.Background(), run, []string{"node_sel"}, kinds); err != nil {
			t.Fatalf("Run mixed base+speed: %v", err)
		}
		obs, _ := obsRepo.ListByRun(context.Background(), run.ID)
		if len(obs) != 2 {
			t.Fatalf("expected 2 observations (baseline, speed), got %d", len(obs))
		}
	})
}

// 5. 连接复用与优雅关闭 (Client reuse across all stages and single close)
func TestPipelineClientReuseAndGracefulClose(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()
	nodesRepo.items["node_reuse"] = domain.Node{LogicalID: "node_reuse", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	var (
		dials, cleanups atomic.Int32
		clientClosed    atomic.Bool
		closedPremature atomic.Bool
	)

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(dialCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
			dials.Add(1)
			client := &http.Client{
				Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if clientClosed.Load() {
						closedPremature.Store(true)
						return nil, fmt.Errorf("client already closed")
					}
					return contractAwareMockHTTPClient().Transport.RoundTrip(req)
				}),
			}
			cleanup := func() error {
				clientClosed.Store(true)
				cleanups.Add(1)
				return nil
			}
			return client, cleanup, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:         "run_reuse_test",
		State:      domain.ProbeRunStateQueued,
		DeadlineAt: time.Now().Add(time.Minute),
	}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}

	kinds := []domain.ProbeKind{
		domain.ProbeKindBaseline,
		domain.ProbeKindGeo,
		domain.ProbeKindStreaming,
		domain.ProbeKindAI,
		domain.ProbeKindSpeed,
	}
	if err := runner.Run(context.Background(), run, []string{"node_reuse"}, kinds); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if dials.Load() != 1 {
		t.Fatalf("expected 1 dial across all 5 kinds, got %d", dials.Load())
	}
	if cleanups.Load() != 1 {
		t.Fatalf("expected 1 cleanup after all 5 kinds completed, got %d", cleanups.Load())
	}
	if closedPremature.Load() {
		t.Fatal("client was closed prematurely while requests were still executing")
	}
}

// 6. 任务取消 (Run cancellation halts in-flight tasks and cleans up)
func TestPipelineCancellationHaltsInFlight(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()
	nodesRepo.items["node_cancel"] = domain.Node{LogicalID: "node_cancel", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	var cleanups atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(dialCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
			client := &http.Client{
				Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					// Cancel when request arrives
					cancel()
					<-req.Context().Done()
					return nil, req.Context().Err()
				}),
			}
			return client, func() error {
				cleanups.Add(1)
				return nil
			}, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:         "run_cancel_test",
		State:      domain.ProbeRunStateQueued,
		DeadlineAt: time.Now().Add(time.Minute),
	}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}

	err = runner.Run(ctx, run, []string{"node_cancel"}, []domain.ProbeKind{domain.ProbeKindBaseline})
	if err == nil {
		t.Fatal("expected cancellation error from runner.Run")
	}

	updated, _ := runsRepo.GetByID(context.Background(), run.ID)
	if updated.State != domain.ProbeRunStateCancelled {
		t.Fatalf("expected run state cancelled, got %s", updated.State)
	}
	if cleanups.Load() != 1 {
		t.Fatalf("expected session to be cleaned up on cancel, cleanups=%d", cleanups.Load())
	}
}

// 7. 测速 float64 KB/s 及 5MB 应用读取预算截断
func TestPipelineSpeedThroughputFloat64KBpsAndBudget(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()
	nodesRepo.items["node_speed_bgt"] = domain.Node{LogicalID: "node_speed_bgt", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	// Server returns 8 MB payload, which exceeds the 5 MB application read budget
	totalOffered := 8 * 1024 * 1024
	var serverBytesRead atomic.Int64

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			client := &http.Client{
				Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Path == "/generate_204" {
						return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body: io.NopCloser(&slowChunkReader{
							remaining: totalOffered,
							maxRead:   32 * 1024,
							onRead: func() {
								serverBytesRead.Add(32 * 1024)
							},
						}),
						Request: req,
					}, nil
				}),
			}
			return client, nil, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:         "run_speed_bgt",
		State:      domain.ProbeRunStateQueued,
		DeadlineAt: time.Now().Add(time.Minute),
	}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}

	if err := runner.Run(context.Background(), run, []string{"node_speed_bgt"}, []domain.ProbeKind{domain.ProbeKindSpeed}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	obs, err := obsRepo.ListByRun(context.Background(), run.ID)
	if err != nil || len(obs) != 2 {
		t.Fatalf("expected baseline and speed observations, got %d: %v", len(obs), err)
	}
	speed := requireFixtureObservationByKind(t, obs, domain.ProbeKindSpeed)
	if speed.Verdict != domain.VerdictAvailable {
		t.Fatalf("expected VerdictAvailable with budget truncation, got %s", speed.Verdict)
	}
	if speed.Throughput == nil || *speed.Throughput <= 0 {
		t.Fatalf("expected non-nil, positive Throughput (float64 KB/s), got %v", speed.Throughput)
	}

	// Application read must be truncated around the 5MB budget (5 * 1024 * 1024)
	expectedCap := int64(platform.DefaultDownloadMB * 1024 * 1024)
	if serverBytesRead.Load() > expectedCap+64*1024 {
		t.Fatalf("expected server read to be bounded around 5MB (%d), got %d", expectedCap, serverBytesRead.Load())
	}
}

// 8. SQLite 真实持久化与多平台数据链路 (SQLite to Run and Node view integration)
func TestPipelineSQLiteEndToEndWithNodeView(t *testing.T) {
	db := setupPipelineSQLite(t)
	runsRepo := sqlite.NewProbeRunRepository(db)
	obsRepo := sqlite.NewProbeObservationRepository(db)
	nodeRepo := sqlite.NewNodeRepository(db)

	ctx := context.Background()
	rev := int64(1)
	node := domain.Node{
		LogicalID:          "node_sql_01",
		DisplayName:        "SQLite Test Node",
		Protocol:           domain.ProtocolVMess,
		Active:             true,
		ConnectionRevision: rev,
	}
	if err := nodeRepo.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatalf("failed to insert test node: %v", err)
	}

	subID := "sub_sql_01"
	fetchID := "fetch_sql_01"
	nowStr := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(ctx, `INSERT INTO subscriptions (id, name, source_url_secret_ref, enabled, revision, created_at, updated_at) VALUES (?, 'Test Sub', 'secret', 1, 'rev1', ?, ?);`, subID, nowStr, nowStr); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_fetches (id, subscription_id, started_at, finished_at, outcome) VALUES (?, ?, ?, ?, 'success');`, fetchID, subID, nowStr, nowStr); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id) VALUES (?, ?, ?);`, "node_sql_01", subID, fetchID); err != nil {
		t.Fatal(err)
	}
	sqlitetest.AdoptSourceFixture(t, db, subID, fetchID)

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	runner := probe.NewDefaultRunner(
		nodeRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			return contractAwareMockHTTPClient(), nil, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:             "run_sql_subcheck",
		IdempotencyKey: "key_sql_subcheck",
		ActorScope:     "admin",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Minute),
	}
	if err := runsRepo.Create(ctx, run); err != nil {
		t.Fatalf("runsRepo.Create: %v", err)
	}

	kinds := []domain.ProbeKind{
		domain.ProbeKindBaseline,
		domain.ProbeKindStreaming,
		domain.ProbeKindAI,
		domain.ProbeKindSpeed,
	}
	if err := runner.Run(ctx, run, []string{"node_sql_01"}, kinds); err != nil {
		t.Fatalf("runner.Run: %v", err)
	}

	// Verify ProbeRun state updated to Succeeded in SQLite
	persistedRun, err := runsRepo.GetByID(ctx, run.ID)
	if err != nil {
		t.Fatalf("runsRepo.GetByID: %v", err)
	}
	if persistedRun.State != domain.ProbeRunStateSucceeded {
		t.Fatalf("expected run state Succeeded, got %s", persistedRun.State)
	}

	// Verify observations persisted in SQLite with structured evidence data
	persistedObs, err := obsRepo.ListByRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("obsRepo.ListByRun: %v", err)
	}
	if len(persistedObs) != 4 {
		t.Fatalf("expected 4 observations, got %d", len(persistedObs))
	}

	for _, o := range persistedObs {
		if o.NodeLogicalID != "node_sql_01" {
			t.Fatalf("unexpected node_logical_id: %s", o.NodeLogicalID)
		}
		if o.ConnectionRevision == nil || *o.ConnectionRevision != rev {
			t.Fatalf("connection revision not persisted: %+v", o.ConnectionRevision)
		}
		switch o.Kind {
		case domain.ProbeKindSpeed:
			if o.Throughput == nil || *o.Throughput <= 0 {
				t.Fatalf("speed observation missing positive throughput: %+v", o)
			}
		case domain.ProbeKindStreaming:
			if len(o.Platforms) == 0 {
				t.Fatalf("streaming observation missing platforms map: %+v", o)
			}
		case domain.ProbeKindAI:
			if len(o.Platforms) == 0 {
				t.Fatalf("AI observation missing platforms map: %+v", o)
			}
		}
	}
}
