package http_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

// Two Services share real SQLite. Only the dial and HTTP response boundary is
// synthetic; the HTTP handler, immutable plan, execution and item joins are real.
func TestProbeHTTPForeignReplayExplainsOwnershipWithoutStealingExecution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db := newCleanSQLiteDB(t)
	nodes, runs, observations := sqlite.NewNodeRepository(db), sqlite.NewProbeRunRepository(db), sqlite.NewProbeObservationRepository(db)
	if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: "owned-node", DisplayName: "Owned", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
		t.Fatal(err)
	}
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 1, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var dialCalls atomic.Int32
	runner := probe.NewDefaultRunner(nodes, observations, scheduler, runs, probe.WithNodeScope(domain.NodeScopeAllAssets),
		probe.WithNodeDialer(func(dialCtx context.Context, _ domain.Node) (*http.Client, func() error, error) {
			if dialCalls.Add(1) == 1 {
				close(entered)
			}
			select {
			case <-release:
			case <-dialCtx.Done():
				return nil, nil, dialCtx.Err()
			}
			return &http.Client{Transport: speedRoundTripper(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusNoContent, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}, nil, nil
		}))
	owner := probe.NewService(runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	foreign := probe.NewService(runs, probe.WithRunner(runner), probe.WithScheduler(scheduler))
	accepted, err := owner.Create(ctx, probe.CreateRunCommand{ActorScope: "admin", Target: "selected", IdempotencyKey: "same-request", NodeLogicalIDs: []string{"owned-node"}, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}})
	if err != nil {
		t.Fatal(err)
	}
	// HTTP returns the durable run read back from SQLite. Compare every replay
	// against that accepted deadline, including its persisted time precision.
	persisted, err := runs.GetByID(ctx, accepted.ID)
	if err != nil {
		t.Fatal(err)
	}
	acceptedDeadline := persisted.DeadlineAt.UTC().Format(time.RFC3339Nano)
	router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: probeTestAdminToken, ProbeService: foreign, ProbeRunRepository: runs, ProbeObservationRepository: observations})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Authorization", "Bearer "+probeTestAdminToken)
		r.Header.Set("Idempotency-Key", "same-request")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	read := func() domain.ProbeRun {
		t.Helper()
		w := request(http.MethodGet, "/api/v1/probes/runs/"+accepted.ID, "")
		var response struct {
			Data domain.ProbeRun `json:"data"`
		}
		if w.Code != http.StatusOK {
			t.Fatalf("GET %d %s", w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data
	}
	replay := func(state domain.ProbeRunState) {
		t.Helper()
		w := request(http.MethodPost, "/api/v1/probes/runs", `{"target":"selected","node_logical_ids":["owned-node"],"kinds":["baseline"]}`)
		var response struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusConflict || response.Code != "execution_owner_unconfirmed" || response.Details["run_id"] != accepted.ID || response.Details["state"] != string(state) || response.Details["deadline_at"] != acceptedDeadline {
			t.Fatalf("foreign replay lost its conflict identity: %d %s", w.Code, w.Body.String())
		}
	}
	// The explanation is available before any replay, including after restart.
	if got := read(); got.State != domain.ProbeRunStateQueued || got.ExecutionNote != "execution_owner_unconfirmed" || got.Progress.Pending != 1 {
		t.Fatalf("unstarted foreign view=%+v", got)
	}
	replay(domain.ProbeRunStateQueued)
	if dialCalls.Load() != 0 {
		t.Fatal("foreign replay dialed without a snapshot")
	}
	done := make(chan error, 1)
	go func() { done <- owner.TriggerRun(ctx, accepted.ID, nil, nil, nil) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := read(); got.State != domain.ProbeRunStateRunning || got.ExecutionNote != "execution_owner_unconfirmed" {
		t.Fatalf("foreign read stole or misdiagnosed live owner: %+v", got)
	}
	replay(domain.ProbeRunStateRunning)
	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := read(); got.State != domain.ProbeRunStateSucceeded || got.ExecutionNote != "" || got.Progress.Completed != 1 {
		t.Fatalf("owner completion not visible: %+v", got)
	}
	if dialCalls.Load() != 1 {
		t.Fatalf("duplicate execution count=%d", dialCalls.Load())
	}
	w := request(http.MethodGet, "/api/v1/probes/runs/"+accepted.ID+"/items?node_logical_id=owned-node", "")
	var page struct {
		Data struct {
			Items []domain.ProbeItem `json:"items"`
			Total int                `json:"total"`
		} `json:"data"`
	}
	if w.Code != http.StatusOK {
		t.Fatalf("items %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Data.Total != 1 || len(page.Data.Items) != 1 || page.Data.Items[0].State != "completed" || page.Data.Items[0].ObservationReason != "contract_matched" || page.Data.Items[0].ObservationID == nil {
		t.Fatalf("exact item lost observation identity/reason: %+v", page)
	}
	w = request(http.MethodGet, "/api/v1/probes/runs/"+accepted.ID+"/items?node_logical_id=unrelated", "")
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || page.Data.Total != 0 || len(page.Data.Items) != 0 {
		t.Fatalf("item filter leaked another node: %d %s", w.Code, w.Body.String())
	}
}
