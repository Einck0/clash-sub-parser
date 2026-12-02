package probe_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

type memoryRuns struct {
	mu    sync.RWMutex
	items map[string]domain.ProbeRun
}

func newMemoryRuns() *memoryRuns {
	return &memoryRuns{items: make(map[string]domain.ProbeRun)}
}

func (m *memoryRuns) GetByID(_ context.Context, id string) (*domain.ProbeRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	run, ok := m.items[id]
	if !ok {
		return nil, domain.NewNotFoundError("run_not_found", "run not found")
	}
	return &run, nil
}

func (m *memoryRuns) GetByIdempotencyKey(_ context.Context, actor, key string) (*domain.ProbeRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.items {
		if r.ActorScope == actor && r.IdempotencyKey == key {
			return &r, nil
		}
	}
	return nil, domain.NewNotFoundError("run_not_found", "run not found")
}

func (m *memoryRuns) Create(_ context.Context, run *domain.ProbeRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.items {
		if existing.ActorScope == run.ActorScope && existing.IdempotencyKey == run.IdempotencyKey {
			return domain.NewConflictError("run_already_exists", "duplicate idempotency key")
		}
	}
	m.items[run.ID] = *run
	return nil
}

func (m *memoryRuns) UpdateState(_ context.Context, id string, state domain.ProbeRunState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	run, ok := m.items[id]
	if !ok {
		return domain.NewNotFoundError("run_not_found", "run not found")
	}
	if err := run.TransitionTo(state); err != nil {
		return err
	}
	m.items[id] = run
	return nil
}

func (m *memoryRuns) List(_ context.Context, state *domain.ProbeRunState, page, pageSize int) ([]domain.ProbeRun, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []domain.ProbeRun
	for _, r := range m.items {
		if state == nil || r.State == *state {
			res = append(res, r)
		}
	}
	return res, len(res), nil
}

func (m *memoryRuns) ListActive(_ context.Context) ([]domain.ProbeRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []domain.ProbeRun
	for _, r := range m.items {
		if !r.IsTerminal() {
			res = append(res, r)
		}
	}
	return res, nil
}

func (m *memoryRuns) PruneHistory(_ context.Context, _ int) error {
	return nil
}

type memoryObservations struct {
	mu    sync.RWMutex
	items []domain.ProbeObservation
}

func newMemoryObservations() *memoryObservations {
	return &memoryObservations{items: make([]domain.ProbeObservation, 0)}
}

func (m *memoryObservations) GetByID(_ context.Context, id string) (*domain.ProbeObservation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, obs := range m.items {
		if obs.ID == id {
			return &obs, nil
		}
	}
	return nil, domain.NewNotFoundError("obs_not_found", "observation not found")
}

func (m *memoryObservations) ListByRun(_ context.Context, runID string) ([]domain.ProbeObservation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []domain.ProbeObservation
	for _, obs := range m.items {
		if obs.ProbeRunID == runID {
			res = append(res, obs)
		}
	}
	return res, nil
}

func (m *memoryObservations) ListByNode(_ context.Context, nodeLogicalID string, limit int) ([]domain.ProbeObservation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []domain.ProbeObservation
	for _, obs := range m.items {
		if obs.NodeLogicalID == nodeLogicalID {
			res = append(res, obs)
			if limit > 0 && len(res) >= limit {
				break
			}
		}
	}
	return res, nil
}

func (m *memoryObservations) ListLatestByNodes(_ context.Context, nodeLogicalIDs []string, kinds []domain.ProbeKind) (map[string]map[domain.ProbeKind]domain.ProbeObservation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make(map[string]map[domain.ProbeKind]domain.ProbeObservation)
	nodeSet := make(map[string]bool, len(nodeLogicalIDs))
	for _, id := range nodeLogicalIDs {
		nodeSet[id] = true
		res[id] = make(map[domain.ProbeKind]domain.ProbeObservation)
	}
	for _, item := range m.items {
		if !nodeSet[item.NodeLogicalID] {
			continue
		}
		existing, ok := res[item.NodeLogicalID][item.Kind]
		if !ok || item.ObservedAt.After(existing.ObservedAt) {
			res[item.NodeLogicalID][item.Kind] = item
		}
	}
	return res, nil
}

func (m *memoryObservations) Create(_ context.Context, obs *domain.ProbeObservation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items = append(m.items, *obs)
	return nil
}

type memoryNodes struct {
	mu    sync.RWMutex
	items map[string]domain.Node
}

func newMemoryNodes() *memoryNodes {
	return &memoryNodes{items: make(map[string]domain.Node)}
}

func (m *memoryNodes) GetByLogicalID(_ context.Context, logicalID string) (*domain.Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	node, ok := m.items[logicalID]
	if !ok {
		return nil, domain.NewNotFoundError("node_not_found", "node not found")
	}
	return &node, nil
}

func (m *memoryNodes) List(_ context.Context, filter domain.NodeFilter) ([]domain.Node, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []domain.Node
	idSet := make(map[string]bool, len(filter.LogicalIDs))
	for _, id := range filter.LogicalIDs {
		idSet[id] = true
	}
	for _, node := range m.items {
		if len(filter.LogicalIDs) > 0 && !idSet[node.LogicalID] {
			continue
		}
		if filter.ActiveOnly && !node.Active {
			continue
		}
		res = append(res, node)
	}
	sort.Slice(res, func(i, j int) bool {
		return res[i].LogicalID < res[j].LogicalID
	})
	total := len(res)
	pageSize := filter.Pagination.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	page := filter.Pagination.Page
	if page <= 0 {
		page = 1
	}
	offset := (page - 1) * pageSize
	if offset >= total {
		return []domain.Node{}, total, nil
	}
	end := offset + pageSize
	if end > total {
		end = total
	}
	return res[offset:end], total, nil
}

func (m *memoryNodes) ListAll(_ context.Context, filter domain.NodeFilter) ([]domain.Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := make(map[string]bool, len(filter.LogicalIDs))
	for _, id := range filter.LogicalIDs {
		ids[id] = true
	}
	var nodes []domain.Node
	for _, node := range m.items {
		if len(ids) > 0 && !ids[node.LogicalID] || filter.ActiveOnly && !node.Active {
			continue
		}
		nodes = append(nodes, node)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].LogicalID < nodes[j].LogicalID })
	return nodes, nil
}

func (m *memoryNodes) ListReadModel(_ context.Context, filter domain.NodeFilter) ([]domain.NodeReadModel, int, error) {
	return nil, 0, nil
}

func (m *memoryNodes) GetReadModel(_ context.Context, logicalID string, policyRevisionID string) (*domain.NodeReadModel, error) {
	return nil, nil
}

func (m *memoryNodes) UpsertBatch(_ context.Context, nodes []domain.Node) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range nodes {
		m.items[n.LogicalID] = n
	}
	return nil
}

func (m *memoryNodes) DeactivateNodesNotIn(_ context.Context, activeLogicalIDs []string) error {
	return nil
}

type roundTripperFunc func(req *http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func mockHTTPClient(statusCode int, body string, err error) *http.Client {
	return &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: statusCode,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		}),
	}
}

// mockOpenAIPartialPreflightClient models valid compliance evidence alongside a
// generic web-entry denial. The result is unknown, never product success.
func mockOpenAIPartialPreflightClient() *http.Client {
	return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, "OK"
		switch {
		case req.URL.Host == "api.openai.com" && req.URL.Path == "/compliance/cookie_requirements":
			body = `{"cookie_consent_required":false}`
		case req.URL.Host == "chatgpt.com" && req.URL.Path == "/":
			status, body = http.StatusForbidden, "Forbidden"
		case req.URL.Host == "chat.openai.com" && req.URL.Path == "/cdn-cgi/trace":
			body = "loc=US\n"
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})}
}

func contractAwareMockHTTPClient() *http.Client {
	return &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			var (
				status = http.StatusOK
				body   = "<html><body>home</body></html>"
			)
			switch {
			case strings.Contains(req.URL.Path, "generate_204"):
				status = http.StatusNoContent
				body = ""
			case strings.Contains(req.URL.Host, "api.ip.sb") || strings.Contains(req.URL.Path, "geoip"):
				status = http.StatusOK
				body = `{"ip":"203.0.113.10","country_code":"SG","asn":13335}`
			case strings.Contains(req.URL.Path, "__down"):
				status = http.StatusOK
				body = strings.Repeat("x", 4096)
			case strings.Contains(req.URL.Path, "cdn-cgi/trace"):
				status = http.StatusOK
				body = "ip=203.0.113.10\nloc=SG\n"
			}
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		}),
	}
}

func TestProbeRunnerLifecycleSucceeded(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_1"] = domain.Node{LogicalID: "node_1", DisplayName: "HK 01", Protocol: domain.ProtocolSS, Active: true}
	nodesRepo.items["node_2"] = domain.Node{LogicalID: "node_2", DisplayName: "US 01", Protocol: domain.ProtocolVMess, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	var dialCount, cleanupCount atomic.Int32
	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			dialCount.Add(1)
			client := mockHTTPClient(http.StatusNoContent, "", nil)
			return client, func() error {
				cleanupCount.Add(1)
				return nil
			}, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:             "run_test_01",
		IdempotencyKey: "test_key_01",
		ActorScope:     "admin",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatalf("failed to create run: %v", err)
	}

	err = runner.Run(context.Background(), run, nil, []domain.ProbeKind{domain.ProbeKindBaseline})
	if err != nil {
		t.Fatalf("runner.Run returned unexpected error: %v", err)
	}

	updatedRun, err := runsRepo.GetByID(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("failed to fetch updated run: %v", err)
	}
	if updatedRun.State != domain.ProbeRunStateSucceeded {
		t.Fatalf("expected run state %s, got %s", domain.ProbeRunStateSucceeded, updatedRun.State)
	}

	observations, err := obsRepo.ListByRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("failed to list observations: %v", err)
	}
	if len(observations) != 2 {
		t.Fatalf("expected 2 observations, got %d", len(observations))
	}
	for _, obs := range observations {
		if obs.Verdict != domain.VerdictAvailable {
			t.Errorf("expected observation verdict available, got %s", obs.Verdict)
		}
	}
	if dialCount.Load() != 2 || cleanupCount.Load() != 2 {
		t.Fatalf("expected 2 dials and 2 cleanups for 2 nodes, got dials=%d cleanups=%d", dialCount.Load(), cleanupCount.Load())
	}
}

func TestProbeRunnerSpecificNodesAndKinds(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_1"] = domain.Node{LogicalID: "node_1", DisplayName: "HK 01", Protocol: domain.ProtocolSS, Active: true}
	nodesRepo.items["node_2"] = domain.Node{LogicalID: "node_2", DisplayName: "US 01", Protocol: domain.ProtocolVMess, Active: true}
	nodesRepo.items["node_3"] = domain.Node{LogicalID: "node_3", DisplayName: "JP 01", Protocol: domain.ProtocolTrojan, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	var dialCount, cleanupCount atomic.Int32
	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			dialCount.Add(1)
			return contractAwareMockHTTPClient(), func() error {
				cleanupCount.Add(1)
				return nil
			}, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:             "run_test_02",
		IdempotencyKey: "test_key_02",
		ActorScope:     "admin",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	_ = runsRepo.Create(context.Background(), run)

	// Target only node_1 and node_3, with 2 kinds: Baseline and Geo
	err = runner.Run(context.Background(), run, []string{"node_1", "node_3"}, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo})
	if err != nil {
		t.Fatalf("runner.Run returned unexpected error: %v", err)
	}

	observations, _ := obsRepo.ListByRun(context.Background(), run.ID)
	if len(observations) != 4 {
		t.Fatalf("expected 4 observations (2 nodes * 2 kinds), got %d", len(observations))
	}
	if dialCount.Load() != 2 || cleanupCount.Load() != 2 {
		t.Fatalf("expected 1 dial and 1 cleanup per node across 2 phases (total 2), got dials=%d cleanups=%d", dialCount.Load(), cleanupCount.Load())
	}
}

func TestProbeRunnerDialerFailureProducesVerdictError(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_broken"] = domain.Node{LogicalID: "node_broken", DisplayName: "Broken", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			return nil, nil, errors.New("dial error: connection refused")
		}),
	)

	run := &domain.ProbeRun{
		ID:             "run_test_broken",
		IdempotencyKey: "test_key_broken",
		ActorScope:     "admin",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	_ = runsRepo.Create(context.Background(), run)

	err = runner.Run(context.Background(), run, []string{"node_broken"}, []domain.ProbeKind{domain.ProbeKindBaseline})
	if err != nil {
		t.Fatalf("runner.Run returned unexpected error: %v", err)
	}

	updatedRun, _ := runsRepo.GetByID(context.Background(), run.ID)
	if updatedRun.State != domain.ProbeRunStateSucceeded {
		t.Fatalf("run should still reach succeeded even if individual probes failed, got %s", updatedRun.State)
	}

	observations, _ := obsRepo.ListByRun(context.Background(), run.ID)
	if len(observations) != 1 {
		t.Fatalf("expected 1 observation, got %d", len(observations))
	}
	if observations[0].Verdict != domain.VerdictError {
		t.Fatalf("expected verdict error, got %s", observations[0].Verdict)
	}
}

func TestProbeServiceTriggerRunIntegration(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_1"] = domain.Node{LogicalID: "node_1", DisplayName: "Node 1", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			return mockHTTPClient(http.StatusNoContent, "", nil), nil, nil
		}),
	)

	svc := probe.NewService(runsRepo, probe.WithRunner(runner))

	run, err := svc.Create(context.Background(), probe.CreateRunCommand{
		ActorScope:     "admin",
		IdempotencyKey: "trig-run-key",
		Deadline:       time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("failed to create run: %v", err)
	}

	// Trigger run with default runner configured in service
	if err := svc.TriggerRun(context.Background(), run.ID, nil, nil, nil); err != nil {
		t.Fatalf("TriggerRun failed: %v", err)
	}

	finalRun, _ := runsRepo.GetByID(context.Background(), run.ID)
	if finalRun.State != domain.ProbeRunStateSucceeded {
		t.Fatalf("final state = %s, want succeeded", finalRun.State)
	}
}

func TestProbeRunnerEmptyNodesFails(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	runner := probe.NewDefaultRunner(nodesRepo, obsRepo, sched, runsRepo)

	run := &domain.ProbeRun{
		ID:             "run_empty",
		IdempotencyKey: "key_empty",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	_ = runsRepo.Create(context.Background(), run)

	err = runner.Run(context.Background(), run, nil, nil)
	if err == nil {
		t.Fatal("expected error for empty nodes run, got nil")
	}

	updated, _ := runsRepo.GetByID(context.Background(), run.ID)
	if updated.State != domain.ProbeRunStateFailed {
		t.Fatalf("expected state failed, got %s", updated.State)
	}
}

func TestProbeRunnerDefaultDialerFailsClosedWithoutPlaceholderLoopback(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_opaque"] = domain.Node{
		LogicalID:   "node_opaque",
		DisplayName: "Opaque Node",
		Protocol:    domain.ProtocolSS,
		Active:      true,
	}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	// Use default dialer - NO WithNodeDialer option
	runner := probe.NewDefaultRunner(nodesRepo, obsRepo, sched, runsRepo)

	run := &domain.ProbeRun{
		ID:             "run_fail_closed",
		IdempotencyKey: "key_fail_closed",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	_ = runsRepo.Create(context.Background(), run)

	err = runner.Run(context.Background(), run, []string{"node_opaque"}, []domain.ProbeKind{domain.ProbeKindBaseline})
	if err == nil {
		t.Fatal("expected runner.Run to fail when credentials are unavailable, got nil")
	}

	updated, _ := runsRepo.GetByID(context.Background(), run.ID)
	if updated.State != domain.ProbeRunStateFailed {
		t.Fatalf("expected run state failed, got %s", updated.State)
	}

	obs, _ := obsRepo.ListByRun(context.Background(), run.ID)
	if len(obs) != 1 {
		t.Fatalf("expected 1 observation, got %d", len(obs))
	}
	if obs[0].Verdict == domain.VerdictAvailable {
		t.Fatalf("verdict must NOT be available, got %s", obs[0].Verdict)
	}
	if obs[0].Verdict != domain.VerdictSkipped || obs[0].Attempt == nil || obs[0].Attempt.Executed {
		t.Fatalf("missing runtime must produce non-executed evidence, got %+v", obs[0])
	}
	if !strings.Contains(obs[0].RedactedSummary, "dns_runtime_unavailable") {
		t.Fatalf("expected runtime-unavailable evidence, got %s", obs[0].RedactedSummary)
	}
}

func TestProbeRunnerBaselineUnavailableCompletesWithoutMediaStage(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()
	nodesRepo.items["node_down"] = domain.Node{LogicalID: "node_down", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	var dialKinds atomic.Int32
	runner := probe.NewDefaultRunner(nodesRepo, obsRepo, sched, runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			dialKinds.Add(1)
			return mockHTTPClient(503, "unavailable", nil), nil, nil
		}),
	)
	run := &domain.ProbeRun{ID: "baseline_down", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Hour)}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if err := runner.Run(context.Background(), run, []string{"node_down"}, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindStreaming}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	updated, _ := runsRepo.GetByID(context.Background(), run.ID)
	if updated.State != domain.ProbeRunStateSucceeded {
		t.Fatalf("state = %s", updated.State)
	}
	observations, _ := obsRepo.ListByRun(context.Background(), run.ID)
	if len(observations) != 2 || observations[0].Verdict == domain.VerdictAvailable || observations[1].Attempt == nil || observations[1].Attempt.Category != "dependency_skipped" {
		t.Fatalf("observations = %#v", observations)
	}
	if dialKinds.Load() != 1 {
		t.Fatalf("dial count = %d, want baseline only", dialKinds.Load())
	}
}

func TestProbeRunnerAccessRestrictedVerdict(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_cf"] = domain.Node{LogicalID: "node_cf", DisplayName: "Cloudflare Block", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			return mockHTTPClient(403, "<html><title>Just a moment...</title><body><div class=\"cf-turnstile\">verify you are human</div></body></html>", nil), nil, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:             "run_cf",
		IdempotencyKey: "key_cf",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	_ = runsRepo.Create(context.Background(), run)

	if err := runner.Run(context.Background(), run, []string{"node_cf"}, []domain.ProbeKind{domain.ProbeKindBaseline}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	obs, _ := obsRepo.ListByRun(context.Background(), run.ID)
	if len(obs) != 1 {
		t.Fatalf("expected 1 observation, got %d", len(obs))
	}
	if obs[0].Verdict != domain.VerdictRestricted {
		t.Fatalf("expected verdict restricted, got %s", obs[0].Verdict)
	}
}

func TestProbeRunnerContextCancellation(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_slow"] = domain.Node{LogicalID: "node_slow", DisplayName: "Slow Node", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	ctx, cancel := context.WithCancel(context.Background())

	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(dCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
			cancel() // cancel immediately
			return mockHTTPClient(200, "OK", nil), nil, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:             "run_cancel",
		IdempotencyKey: "key_cancel",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	_ = runsRepo.Create(context.Background(), run)

	_ = runner.Run(ctx, run, []string{"node_slow"}, []domain.ProbeKind{domain.ProbeKindBaseline})

	updated, _ := runsRepo.GetByID(context.Background(), run.ID)
	if updated.State != domain.ProbeRunStateCancelled {
		t.Fatalf("expected state cancelled, got %s", updated.State)
	}
}

func TestProbeRunnerPartialSubmitFailureFailsRun(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	nodesRepo.items["node_1"] = domain.Node{LogicalID: "node_1", DisplayName: "N1", Protocol: domain.ProtocolSS, Active: true}
	nodesRepo.items["node_2"] = domain.Node{LogicalID: "node_2", DisplayName: "N2", Protocol: domain.ProtocolSS, Active: true}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}

	defer sched.Close()
	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithStageConcurrency(probe.StageConcurrency{Alive: 1}),
		probe.WithNodeDialer(func(dCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
			// Close admission after the first accepted task starts. Alive=1
			// prevents the next producer admission until this callback drains.
			_ = sched.Close()
			return mockHTTPClient(200, "OK", nil), nil, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:             "run_partial_submit",
		IdempotencyKey: "key_partial_submit",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	_ = runsRepo.Create(context.Background(), run)

	err = runner.Run(context.Background(), run, []string{"node_1", "node_2"}, []domain.ProbeKind{domain.ProbeKindBaseline})
	if !errors.Is(err, queue.ErrSchedulerClosed) || errors.Is(err, context.Canceled) {
		t.Fatalf("expected genuine second-task admission failure, got %v", err)
	}

	updated, _ := runsRepo.GetByID(context.Background(), run.ID)
	if updated.State != domain.ProbeRunStateFailed {
		t.Fatalf("expected run state failed, got %s", updated.State)
	}
}

func TestProbeRunnerFullInventoryPaginationAndLargeTaskBudget(t *testing.T) {
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	// Seed 120 active nodes + 15 inactive nodes (> 50 default page size and > 100 max page size)
	for i := 1; i <= 120; i++ {
		id := fmt.Sprintf("node_active_%03d", i)
		nodesRepo.items[id] = domain.Node{
			LogicalID:   id,
			DisplayName: fmt.Sprintf("Active Node %03d", i),
			Protocol:    domain.ProtocolSS,
			Active:      true,
		}
	}
	for i := 1; i <= 15; i++ {
		id := fmt.Sprintf("node_inactive_%03d", i)
		nodesRepo.items[id] = domain.Node{
			LogicalID:   id,
			DisplayName: fmt.Sprintf("Inactive Node %03d", i),
			Protocol:    domain.ProtocolVMess,
			Active:      false,
		}
	}

	sched, err := queue.NewScheduler(queue.Config{Concurrency: 16})
	if err != nil {
		t.Fatalf("failed to create scheduler: %v", err)
	}
	defer sched.Close()

	var dialCount, cleanupCount atomic.Int32
	runner := probe.NewDefaultRunner(
		nodesRepo,
		obsRepo,
		sched,
		runsRepo,
		probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
			dialCount.Add(1)
			return contractAwareMockHTTPClient(), func() error {
				cleanupCount.Add(1)
				return nil
			}, nil
		}),
	)

	run := &domain.ProbeRun{
		ID:             "run_full_inventory_120",
		IdempotencyKey: "key_full_inventory_120",
		ActorScope:     "admin",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	if err := runsRepo.Create(context.Background(), run); err != nil {
		t.Fatalf("create run: %v", err)
	}

	// 120 active nodes * 5 kinds = 600 tasks (> old 512 budget limit)
	kinds := []domain.ProbeKind{
		domain.ProbeKindBaseline,
		domain.ProbeKindGeo,
		domain.ProbeKindStreaming,
		domain.ProbeKindAI,
		domain.ProbeKindSpeed,
	}
	if err := runner.Run(context.Background(), run, nil, kinds); err != nil {
		t.Fatalf("runner.Run failed on 120 nodes x 5 kinds: %v", err)
	}

	updated, err := runsRepo.GetByID(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if updated.State != domain.ProbeRunStateSucceeded {
		t.Fatalf("expected run state succeeded, got %s", updated.State)
	}

	observations, err := obsRepo.ListByRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("ListByRun: %v", err)
	}
	if len(observations) != 600 {
		t.Fatalf("expected 600 observations (120 active nodes * 5 kinds), got %d", len(observations))
	}
	if dialCount.Load() != 120 || cleanupCount.Load() != 120 {
		t.Fatalf("expected 120 dials and 120 cleanups (1 per active node across 5 kinds), got dials=%d cleanups=%d", dialCount.Load(), cleanupCount.Load())
	}
}

func TestServiceGetPoolStatusFiveMetrics(t *testing.T) {
	ctx := context.Background()
	runsRepo := newMemoryRuns()
	obsRepo := newMemoryObservations()
	nodesRepo := newMemoryNodes()

	rev1 := int64(1)
	// Seed 10 active nodes: 4 healthy, 2 unhealthy (unavailable=2), 4 untested/unknown (node_05 restricted, node_08..10 untested)
	for i := 1; i <= 10; i++ {
		id := fmt.Sprintf("node_%02d", i)
		nodesRepo.items[id] = domain.Node{
			LogicalID:          id,
			DisplayName:        fmt.Sprintf("Node %02d", i),
			Protocol:           domain.ProtocolVMess,
			Active:             true,
			ConnectionRevision: rev1,
		}
	}

	now := time.Now().UTC()
	for i := 1; i <= 4; i++ {
		_ = obsRepo.Create(ctx, &domain.ProbeObservation{
			ID:                 fmt.Sprintf("obs_h_%d", i),
			ProbeRunID:         "run_seed",
			NodeLogicalID:      fmt.Sprintf("node_%02d", i),
			Kind:               domain.ProbeKindBaseline,
			Verdict:            domain.VerdictAvailable,
			LatencyMS:          int64(30 + i),
			ObservedAt:         now,
			ConnectionRevision: &rev1,
		})
	}
	_ = obsRepo.Create(ctx, &domain.ProbeObservation{
		ID:                 "obs_ai_5",
		ProbeRunID:         "run_seed",
		NodeLogicalID:      "node_05",
		Kind:               domain.ProbeKindAI,
		Verdict:            domain.VerdictAvailable,
		LatencyMS:          180,
		ObservedAt:         now,
		ConnectionRevision: &rev1,
	})
	for i := 6; i <= 7; i++ {
		_ = obsRepo.Create(ctx, &domain.ProbeObservation{
			ID:                 fmt.Sprintf("obs_err_%d", i),
			ProbeRunID:         "run_seed",
			NodeLogicalID:      fmt.Sprintf("node_%02d", i),
			Kind:               domain.ProbeKindBaseline,
			Verdict:            domain.VerdictError,
			RedactedSummary:    "reason=node_connect_failed",
			LatencyMS:          0,
			ObservedAt:         now,
			ConnectionRevision: &rev1,
		})
	}

	// Create scheduler with 10 workers; occupy 8 with dummy blockers and 2 with node_01, node_02
	// so node_01 and node_02 are probing, and node_03, node_04, node_05 wait in queue.
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 10, RunConcurrency: 10, QueueSize: 32})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()

	holdWorkers := make(chan struct{})
	workersStarted := make(chan struct{})
	var started atomic.Int32

	for i := 0; i < 8; i++ {
		_ = sched.Submit(queue.Task{
			RunID:     "run-dummy",
			LogicalID: "", // empty logicalID does not count toward node pool IDs
			Kind:      domain.ProbeKindBaseline,
			Mode:      queue.EnqueuePeriodicDedupe,
			Execute: func(context.Context) error {
				if started.Add(1) == 10 {
					close(workersStarted)
				}
				<-holdWorkers
				return nil
			},
		})
	}
	for _, nid := range []string{"node_01", "node_02"} {
		nodeID := nid
		_ = sched.Submit(queue.Task{
			RunID:     "run-probing",
			LogicalID: nodeID,
			Kind:      domain.ProbeKindBaseline,
			Mode:      queue.EnqueuePeriodicDedupe,
			Execute: func(context.Context) error {
				if started.Add(1) == 10 {
					close(workersStarted)
				}
				<-holdWorkers
				return nil
			},
		})
	}
	<-workersStarted

	for _, nid := range []string{"node_03", "node_04", "node_05"} {
		_ = sched.Submit(queue.Task{
			RunID:     "run-queued",
			LogicalID: nid,
			Kind:      domain.ProbeKindBaseline,
			Mode:      queue.EnqueuePeriodicDedupe,
			Execute:   func(context.Context) error { return nil },
		})
	}

	svc := probe.NewService(
		runsRepo,
		probe.WithNodeRepository(nodesRepo),
		probe.WithObservationRepository(obsRepo),
		probe.WithScheduler(sched),
	)

	status, err := svc.GetPoolStatus(ctx)
	if err != nil {
		t.Fatalf("GetPoolStatus failed: %v", err)
	}

	if status.QueueNodesCount != 5 || status.ProbingCount != 2 || status.QueuedWaitingCount != 3 {
		t.Fatalf("expected queue_nodes_count=5 (probing=2, queued=3), got %+v", status)
	}
	if status.TotalCount != 10 || status.AvailableCount != 4 || status.HealthyCount != 4 || status.DegradedCount != 0 || status.UnavailableCount != 2 || status.UndeterminedCount != 4 || status.UntestedCount != 0 {
		t.Fatalf("unexpected pool status metrics: %+v", status)
	}
	if !status.ValidateConservation() {
		t.Fatalf("expected status to satisfy conservation, got %+v", status)
	}

	close(holdWorkers)
	sched.Wait()
}

func TestProbeRunnerTruthfulContractsPerKind(t *testing.T) {
	for _, tc := range []struct {
		name            string
		kind            domain.ProbeKind
		statusCode      int
		body            string
		doErr           error
		wantVerdict     domain.ProbeVerdict
		wantReason      string
		wantContains    string
		wantNotContains string
		clientFactory   func() *http.Client
	}{
		// Baseline
		{
			name:        "baseline_204_empty_is_available",
			kind:        domain.ProbeKindBaseline,
			statusCode:  http.StatusNoContent,
			body:        "",
			wantVerdict: domain.VerdictAvailable,
			wantReason:  "contract_matched",
		},
		{
			name:        "baseline_200_ok_text_normalized_available",
			kind:        domain.ProbeKindBaseline,
			statusCode:  http.StatusOK,
			body:        "OK",
			wantVerdict: domain.VerdictAvailable,
			wantReason:  "contract_matched",
		},
		{
			name:        "baseline_200_empty_normalized_available",
			kind:        domain.ProbeKindBaseline,
			statusCode:  http.StatusOK,
			body:        "",
			wantVerdict: domain.VerdictAvailable,
			wantReason:  "contract_matched",
		},
		{
			name:        "baseline_200_captive_portal_html_normalized_available",
			kind:        domain.ProbeKindBaseline,
			statusCode:  http.StatusOK,
			body:        "<html><body>Welcome to Airport Wi-Fi</body></html>",
			wantVerdict: domain.VerdictAvailable,
			wantReason:  "contract_matched",
		},
		{
			name:        "baseline_204_non_empty_normalized_available",
			kind:        domain.ProbeKindBaseline,
			statusCode:  http.StatusNoContent,
			body:        "unexpected",
			wantVerdict: domain.VerdictAvailable,
			wantReason:  "contract_matched",
		},
		// Geo
		{
			name:            "geo_200_valid_ip_and_country_is_available_and_redacts_ip",
			kind:            domain.ProbeKindGeo,
			statusCode:      http.StatusOK,
			body:            `{"ip":"203.0.113.10","country_code":"SG","asn":13335}`,
			wantVerdict:     domain.VerdictAvailable,
			wantReason:      "contract_matched",
			wantContains:    "country=SG",
			wantNotContains: "203.0.113.10",
		},
		{
			name:        "geo_200_ok_text_rejected_as_error",
			kind:        domain.ProbeKindGeo,
			statusCode:  http.StatusOK,
			body:        "OK",
			wantVerdict: domain.VerdictError,
			wantReason:  "contract_drift",
		},
		{
			name:        "geo_204_empty_rejected_as_error",
			kind:        domain.ProbeKindGeo,
			statusCode:  http.StatusNoContent,
			body:        "",
			wantVerdict: domain.VerdictError,
			wantReason:  "contract_drift",
		},
		{
			name:        "geo_200_missing_country_rejected_as_error",
			kind:        domain.ProbeKindGeo,
			statusCode:  http.StatusOK,
			body:        `{"ip":"203.0.113.10"}`,
			wantVerdict: domain.VerdictError,
			wantReason:  "contract_drift",
		},
		// Streaming & AI
		{
			name:        "streaming_200_homepage_never_available",
			kind:        domain.ProbeKindStreaming,
			statusCode:  http.StatusOK,
			body:        "<html><head><title>Netflix</title></head><body>Watch anywhere</body></html>",
			wantVerdict: domain.VerdictError,
			wantReason:  "detection_failed",
		},
		{
			name:        "streaming_204_empty_never_available",
			kind:        domain.ProbeKindStreaming,
			statusCode:  http.StatusNoContent,
			body:        "",
			wantVerdict: domain.VerdictError,
			wantReason:  "detection_failed",
		},
		{
			name:        "streaming_403_is_restricted",
			kind:        domain.ProbeKindStreaming,
			statusCode:  http.StatusForbidden,
			body:        "Forbidden",
			wantVerdict: domain.VerdictRestricted,
			wantReason:  "access_restricted",
		},
		{
			name:          "ai_valid_compliance_with_generic_web_denial_never_available",
			kind:          domain.ProbeKindAI,
			statusCode:    http.StatusOK,
			body:          "OK",
			clientFactory: mockOpenAIPartialPreflightClient,
			wantVerdict:   domain.VerdictUnknown,
			wantReason:    "evidence_inconclusive",
		},
		{
			name:        "ai_451_is_restricted",
			kind:        domain.ProbeKindAI,
			statusCode:  http.StatusUnavailableForLegalReasons,
			body:        "Unavailable for legal reasons",
			wantVerdict: domain.VerdictRestricted,
			wantReason:  "access_restricted",
		},
		{
			name:        "ai_transport_error_is_error",
			kind:        domain.ProbeKindAI,
			doErr:       errors.New("connection reset by peer"),
			wantVerdict: domain.VerdictError,
			wantReason:  "detection_failed",
		},
		// Enabled settings are insufficient without an executable official adapter.
		{
			name:        "ip_risk_enabled_without_adapter_is_not_executed",
			kind:        domain.ProbeKindIPRisk,
			statusCode:  http.StatusOK,
			body:        "ip=203.0.113.10\nloc=SG\n",
			wantVerdict: domain.VerdictSkipped,
			wantReason:  "risk_provider_adapter_unavailable",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runsRepo := newMemoryRuns()
			obsRepo := newMemoryObservations()
			nodesRepo := newMemoryNodes()
			nodesRepo.items["node_1"] = domain.Node{LogicalID: "node_1", DisplayName: "Node 1", Protocol: domain.ProtocolSS, Active: true}

			sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
			if err != nil {
				t.Fatal(err)
			}
			defer sched.Close()

			var baselineRequests atomic.Int32
			runner := probe.NewDefaultRunner(
				nodesRepo,
				obsRepo,
				sched,
				runsRepo,
				probe.WithIPRiskProviderSettingsRepository(enabledRiskSettingsFixture()),
				probe.WithNodeDialer(func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
					client := mockHTTPClient(tc.statusCode, tc.body, tc.doErr)
					if tc.clientFactory != nil {
						client = tc.clientFactory()
					}
					transport := client.Transport
					client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						if req.URL.Path == "/generate_204" {
							baselineRequests.Add(1)
							if tc.kind != domain.ProbeKindBaseline {
								return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
							}
						}
						if tc.kind != domain.ProbeKindBaseline && baselineRequests.Load() != 1 {
							t.Errorf("%s request preceded fresh baseline: %s", tc.kind, req.URL.Path)
						}
						return transport.RoundTrip(req)
					})
					return client, nil, nil
				}),
			)

			run := &domain.ProbeRun{
				ID:             "run_" + tc.name,
				IdempotencyKey: "key_" + tc.name,
				ActorScope:     "admin",
				State:          domain.ProbeRunStateQueued,
				DeadlineAt:     time.Now().Add(time.Hour),
			}
			if err := runsRepo.Create(context.Background(), run); err != nil {
				t.Fatal(err)
			}

			if err := runner.Run(context.Background(), run, []string{"node_1"}, []domain.ProbeKind{tc.kind}); err != nil {
				t.Fatalf("Run failed: %v", err)
			}

			if baselineRequests.Load() != 1 {
				t.Fatalf("baseline requests=%d, want one fresh prerequisite", baselineRequests.Load())
			}
			wantObservations := 2
			if tc.kind == domain.ProbeKindBaseline {
				wantObservations = 1
			}
			obs, err := obsRepo.ListByRun(context.Background(), run.ID)
			if err != nil || len(obs) != wantObservations {
				t.Fatalf("expected %d observations, got %#v (err=%v)", wantObservations, obs, err)
			}
			byKind := make(map[domain.ProbeKind]domain.ProbeObservation, len(obs))
			for _, observation := range obs {
				byKind[observation.Kind] = observation
			}
			if tc.kind != domain.ProbeKindBaseline && byKind[domain.ProbeKindBaseline].Verdict != domain.VerdictAvailable {
				t.Fatalf("fresh baseline did not pass: %+v", byKind[domain.ProbeKindBaseline])
			}
			got, ok := byKind[tc.kind]
			if !ok {
				t.Fatalf("selected kind %s observation missing: %#v", tc.kind, obs)
			}
			if got.Verdict != tc.wantVerdict {
				t.Fatalf("verdict = %s, want %s (summary=%s)", got.Verdict, tc.wantVerdict, got.RedactedSummary)
			}
			if tc.clientFactory != nil {
				openAI, ok := got.Platforms["openai"]
				if !ok || openAI.Verdict != domain.VerdictUnknown || openAI.Reason != "partial_preflight" {
					t.Fatalf("partial OpenAI entry evidence must remain unknown, got %+v", openAI)
				}
				if openAI.Checks["cookie_requirements"].Verdict != domain.VerdictAvailable || openAI.Checks["chatgpt_web"].Verdict != domain.VerdictUnknown {
					t.Fatalf("OpenAI fixture did not route through compliance pass + inconclusive web entry: %+v", openAI.Checks)
				}
			}
			if !strings.Contains(got.RedactedSummary, "reason="+tc.wantReason) {
				t.Fatalf("summary = %q, want reason=%s", got.RedactedSummary, tc.wantReason)
			}
			if tc.wantContains != "" && !strings.Contains(got.RedactedSummary, tc.wantContains) {
				t.Fatalf("summary = %q, want to contain %q", got.RedactedSummary, tc.wantContains)
			}
			if tc.wantNotContains != "" && strings.Contains(got.RedactedSummary, tc.wantNotContains) {
				t.Fatalf("summary = %q, must NOT contain %q", got.RedactedSummary, tc.wantNotContains)
			}
		})
	}
}

func TestProbeRunnerNodeSessionReuseAndCleanupLifecycle(t *testing.T) {
	t.Run("two_phase_and_session_ctx_survives_across_tasks", func(t *testing.T) {
		runsRepo := newMemoryRuns()
		obsRepo := newMemoryObservations()
		nodesRepo := newMemoryNodes()
		nodesRepo.items["node_pass"] = domain.Node{LogicalID: "node_pass", DisplayName: "Pass Node", Protocol: domain.ProtocolSS, Active: true}
		nodesRepo.items["node_drift"] = domain.Node{LogicalID: "node_drift", DisplayName: "Drift Node", Protocol: domain.ProtocolSS, Active: true}

		sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
		if err != nil {
			t.Fatal(err)
		}
		defer sched.Close()

		var (
			mu          sync.Mutex
			dialCounts  = make(map[string]int)
			cleanCounts = make(map[string]int)
			reqCounts   = make(map[string]int)
			reqURLs     = make(map[string][]string)
			closedByCtx = make(map[string]*atomic.Bool)
		)

		runner := probe.NewDefaultRunner(
			nodesRepo,
			obsRepo,
			sched,
			runsRepo,
			probe.WithNodeDialer(func(dialCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
				closedFlag := &atomic.Bool{}
				stopAfter := context.AfterFunc(dialCtx, func() {
					closedFlag.Store(true)
				})
				mu.Lock()
				dialCounts[node.LogicalID]++
				closedByCtx[node.LogicalID] = closedFlag
				mu.Unlock()

				client := &http.Client{
					Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						if closedFlag.Load() {
							return nil, errors.New("runtime prematurely closed by task context cancellation")
						}
						mu.Lock()
						reqCounts[node.LogicalID]++
						reqURLs[node.LogicalID] = append(reqURLs[node.LogicalID], req.URL.String())
						mu.Unlock()

						if node.LogicalID == "node_drift" && strings.Contains(req.URL.Path, "generate_204") {
							// Any 2xx, including nonempty HTTP 200, advances under the v2 contract.
							return &http.Response{
								StatusCode: http.StatusOK,
								Header:     make(http.Header),
								Body:       io.NopCloser(strings.NewReader("OK")),
								Request:    req,
							}, nil
						}
						return contractAwareMockHTTPClient().Transport.RoundTrip(req)
					}),
				}
				cleanup := func() error {
					stopAfter()
					closedFlag.Store(true)
					mu.Lock()
					cleanCounts[node.LogicalID]++
					mu.Unlock()
					return nil
				}
				return client, cleanup, nil
			}),
		)

		run := &domain.ProbeRun{
			ID:             "run_two_phase_reuse",
			IdempotencyKey: "key_two_phase_reuse",
			ActorScope:     "admin",
			State:          domain.ProbeRunStateQueued,
			DeadlineAt:     time.Now().Add(time.Hour),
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
		if err := runner.Run(context.Background(), run, []string{"node_pass", "node_drift"}, kinds); err != nil {
			t.Fatalf("Run failed: %v", err)
		}

		mu.Lock()
		defer mu.Unlock()
		if dialCounts["node_pass"] != 1 || cleanCounts["node_pass"] != 1 {
			t.Fatalf("node_pass dials=%d cleanups=%d, want 1 and 1", dialCounts["node_pass"], cleanCounts["node_pass"])
		}
		// OpenAI probes the two required preflight endpoints plus the legacy iOS
		// diagnostic and auxiliary CDN trace; neither optional request changes the verdict.
		if reqCounts["node_pass"] != 17 {
			t.Fatalf("node_pass requests=%d, want 17 including OpenAI preflight+diagnostic+trace, Antigravity, and Disney fallback requests", reqCounts["node_pass"])
		}
		if dialCounts["node_drift"] != 1 || cleanCounts["node_drift"] != 1 {
			t.Fatalf("node_drift dials=%d cleanups=%d, want 1 and 1", dialCounts["node_drift"], cleanCounts["node_drift"])
		}
		if reqCounts["node_drift"] != 17 {
			t.Fatalf("node_drift requests=%d, want 17 including OpenAI preflight+diagnostic+trace, Antigravity, and Disney fallback requests (normalized baseline 200 enters stage 2)", reqCounts["node_drift"])
		}
		for _, nodeID := range []string{"node_pass", "node_drift"} {
			var hasDisneyFallback bool
			for _, u := range reqURLs[nodeID] {
				if strings.Contains(u, "disneyplus.com") {
					hasDisneyFallback = true
					break
				}
			}
			if !hasDisneyFallback {
				t.Fatalf("%s expected Disney homepage fallback request among urls: %v", nodeID, reqURLs[nodeID])
			}
		}
	})

	t.Run("implicit_baseline_multi_kind_reuses_client_and_cleans_up_once", func(t *testing.T) {
		runsRepo := newMemoryRuns()
		obsRepo := newMemoryObservations()
		nodesRepo := newMemoryNodes()
		nodesRepo.items["node_single"] = domain.Node{LogicalID: "node_single", DisplayName: "Single Stage", Protocol: domain.ProtocolSS, Active: true}

		sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
		if err != nil {
			t.Fatal(err)
		}
		defer sched.Close()

		var dials, cleanups, requests atomic.Int32
		var clientClosed atomic.Bool
		var urlsMu sync.Mutex
		var singleURLs []string
		runner := probe.NewDefaultRunner(
			nodesRepo,
			obsRepo,
			sched,
			runsRepo,
			probe.WithNodeDialer(func(dialCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
				dials.Add(1)
				stopAfter := context.AfterFunc(dialCtx, func() {
					clientClosed.Store(true)
				})
				client := &http.Client{
					Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						if clientClosed.Load() {
							return nil, errors.New("client already closed before all node tasks completed")
						}
						requests.Add(1)
						urlsMu.Lock()
						singleURLs = append(singleURLs, req.URL.String())
						urlsMu.Unlock()
						return contractAwareMockHTTPClient().Transport.RoundTrip(req)
					}),
				}
				return client, func() error {
					stopAfter()
					clientClosed.Store(true)
					cleanups.Add(1)
					return nil
				}, nil
			}),
		)

		run := &domain.ProbeRun{
			ID:             "run_single_stage_reuse",
			IdempotencyKey: "key_single_stage_reuse",
			ActorScope:     "admin",
			State:          domain.ProbeRunStateQueued,
			DeadlineAt:     time.Now().Add(time.Hour),
		}
		if err := runsRepo.Create(context.Background(), run); err != nil {
			t.Fatal(err)
		}

		// The implicit baseline shares the session with all selected kinds. AI
		// checks both required OpenAI preflight endpoints, the legacy iOS
		// diagnostic, an auxiliary CDN trace, and independent Antigravity.
		// Disney triggers an intentional public-page fallback on malformed assertion.
		kinds := []domain.ProbeKind{
			domain.ProbeKindGeo,
			domain.ProbeKindStreaming,
			domain.ProbeKindAI,
			domain.ProbeKindSpeed,
		}
		if err := runner.Run(context.Background(), run, []string{"node_single"}, kinds); err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if dials.Load() != 1 || cleanups.Load() != 1 || requests.Load() != 17 {
			t.Fatalf("expected dials=1 cleanups=1 requests=17 including the baseline, OpenAI preflight+diagnostic+trace, Antigravity, and Disney fallback requests, got dials=%d cleanups=%d requests=%d", dials.Load(), cleanups.Load(), requests.Load())
		}
		observations, err := obsRepo.ListByRun(context.Background(), run.ID)
		if err != nil || len(observations) != len(kinds)+1 {
			t.Fatalf("implicit baseline or selected observations missing: %+v err=%v", observations, err)
		}
		byKind := make(map[domain.ProbeKind]domain.ProbeObservation, len(observations))
		for _, observation := range observations {
			byKind[observation.Kind] = observation
		}
		if byKind[domain.ProbeKindBaseline].Verdict != domain.VerdictAvailable {
			t.Fatalf("implicit baseline did not pass: %+v", byKind[domain.ProbeKindBaseline])
		}
		for _, kind := range kinds {
			if _, ok := byKind[kind]; !ok {
				t.Fatalf("selected kind %s observation missing: %+v", kind, observations)
			}
		}
		urlsMu.Lock()
		if len(singleURLs) == 0 || !strings.Contains(singleURLs[0], "/generate_204") {
			urlsMu.Unlock()
			t.Fatalf("implicit baseline was not the first request: %v", singleURLs)
		}
		var hasDisneyFallback bool
		for _, u := range singleURLs {
			if strings.Contains(u, "disneyplus.com") {
				hasDisneyFallback = true
				break
			}
		}
		urlsMu.Unlock()
		if !hasDisneyFallback {
			t.Fatalf("expected Disney homepage fallback request among urls: %v", singleURLs)
		}
	})

	t.Run("cancellation_and_partial_submit_failure_cleanup_exactly_once", func(t *testing.T) {
		runsRepo := newMemoryRuns()
		obsRepo := newMemoryObservations()
		nodesRepo := newMemoryNodes()
		nodesRepo.items["node_cancel"] = domain.Node{LogicalID: "node_cancel", DisplayName: "Cancel Node", Protocol: domain.ProtocolSS, Active: true}

		sched, err := queue.NewScheduler(queue.Config{Concurrency: 10})
		if err != nil {
			t.Fatal(err)
		}
		defer sched.Close()

		ctx, cancel := context.WithCancel(context.Background())
		var dials, cleanups atomic.Int32
		runner := probe.NewDefaultRunner(
			nodesRepo,
			obsRepo,
			sched,
			runsRepo,
			probe.WithNodeDialer(func(dialCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
				dials.Add(1)
				cancel()
				return contractAwareMockHTTPClient(), func() error {
					cleanups.Add(1)
					return nil
				}, nil
			}),
		)

		run := &domain.ProbeRun{
			ID:             "run_cancel_cleanup",
			IdempotencyKey: "key_cancel_cleanup",
			ActorScope:     "admin",
			State:          domain.ProbeRunStateQueued,
			DeadlineAt:     time.Now().Add(time.Hour),
		}
		if err := runsRepo.Create(context.Background(), run); err != nil {
			t.Fatal(err)
		}

		_ = runner.Run(ctx, run, []string{"node_cancel"}, []domain.ProbeKind{domain.ProbeKindGeo, domain.ProbeKindStreaming, domain.ProbeKindAI})
		if dials.Load() != 1 || cleanups.Load() != 1 {
			t.Fatalf("expected dials=1 cleanups=1 on cancellation, got dials=%d cleanups=%d", dials.Load(), cleanups.Load())
		}

		// Genuine partial admission failure, independently of duplicate input.
		nodesRepo.items["node_second"] = domain.Node{LogicalID: "node_second", DisplayName: "Second", Protocol: domain.ProtocolSS, Active: true}
		failureScheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1})
		if err != nil {
			t.Fatal(err)
		}
		defer failureScheduler.Close()
		var submitFailDials, submitFailCleanups atomic.Int32
		runnerSubmitFail := probe.NewDefaultRunner(
			nodesRepo,
			obsRepo,
			failureScheduler,
			runsRepo,
			probe.WithStageConcurrency(probe.StageConcurrency{Alive: 1}),
			probe.WithNodeDialer(func(dialCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
				submitFailDials.Add(1)
				_ = failureScheduler.Close()
				return contractAwareMockHTTPClient(), func() error {
					submitFailCleanups.Add(1)
					return nil
				}, nil
			}),
		)
		runSubmitFail := &domain.ProbeRun{
			ID:             "run_submit_fail_cleanup",
			IdempotencyKey: "key_submit_fail_cleanup",
			ActorScope:     "admin",
			State:          domain.ProbeRunStateQueued,
			DeadlineAt:     time.Now().Add(time.Hour),
		}
		if err := runsRepo.Create(context.Background(), runSubmitFail); err != nil {
			t.Fatal(err)
		}
		if err := runnerSubmitFail.Run(context.Background(), runSubmitFail, []string{"node_cancel", "node_second"}, []domain.ProbeKind{domain.ProbeKindBaseline}); !errors.Is(err, queue.ErrSchedulerClosed) || errors.Is(err, context.Canceled) {
			t.Fatalf("expected actual admission failure, got %v", err)
		}
		if stored, err := runsRepo.GetByID(context.Background(), runSubmitFail.ID); err != nil || stored.State != domain.ProbeRunStateFailed {
			t.Fatalf("failed admission run=%+v err=%v", stored, err)
		}
		if submitFailDials.Load() != 1 || submitFailCleanups.Load() != 1 {
			t.Fatalf("expected dials=1 cleanups=1 on partial submit failure, got dials=%d cleanups=%d", submitFailDials.Load(), submitFailCleanups.Load())
		}

		// Fatal dial error with non-nil cleanup across multiple kinds
		var fatalDials, fatalCleanups atomic.Int32
		runnerFatal := probe.NewDefaultRunner(
			nodesRepo,
			obsRepo,
			sched,
			runsRepo,
			probe.WithNodeDialer(func(dialCtx context.Context, node domain.Node) (*http.Client, func() error, error) {
				fatalDials.Add(1)
				return nil, func() error {
					fatalCleanups.Add(1)
					return nil
				}, fmt.Errorf("%w: fatal dial failure", probe.ErrCredentialsUnavailable)
			}),
		)
		runFatal := &domain.ProbeRun{
			ID:             "run_fatal_dial_cleanup",
			IdempotencyKey: "key_fatal_dial_cleanup",
			ActorScope:     "admin",
			State:          domain.ProbeRunStateQueued,
			DeadlineAt:     time.Now().Add(time.Hour),
		}
		if err := runsRepo.Create(context.Background(), runFatal); err != nil {
			t.Fatal(err)
		}
		if err := runnerFatal.Run(context.Background(), runFatal, []string{"node_cancel"}, []domain.ProbeKind{domain.ProbeKindGeo, domain.ProbeKindStreaming}); err == nil {
			t.Fatal("expected fatal dial error to fail run")
		}
		if fatalDials.Load() != 1 || fatalCleanups.Load() != 1 {
			t.Fatalf("expected dials=1 cleanups=1 on fatal dial error, got dials=%d cleanups=%d", fatalDials.Load(), fatalCleanups.Load())
		}
	})
}
