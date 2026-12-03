package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
	transporthttp "clash-sub-parser/internal/transport/http"
)

type poolReadCounter struct {
	domain.NodeRepository
	reads atomic.Int32
}

func (r *poolReadCounter) List(_ context.Context, _ domain.NodeFilter) ([]domain.Node, int, error) {
	r.reads.Add(1)
	return []domain.Node{}, 0, nil
}

func (r *poolReadCounter) ListAll(context.Context, domain.NodeFilter) ([]domain.Node, error) {
	r.reads.Add(1)
	return []domain.Node{}, nil
}

func TestPoolActivityViewAvoidsInventoryScanAndRetainsLiveMembership(t *testing.T) {
	runs := &probeRunMemory{data: map[string]domain.ProbeRun{}}
	observations := &observationMemory{}
	nodes := &poolReadCounter{}
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 1, RunConcurrency: 1, QueueSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Close()
	service := probe.NewService(runs, probe.WithScheduler(sched), probe.WithNodeRepository(nodes))
	router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: probeTestAdminToken, ProbeService: service, ProbeRunRepository: runs, ProbeObservationRepository: observations})
	read := func(path string) map[string]json.RawMessage {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+probeTestAdminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var response struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data
	}
	read("/api/v1/probes/pool")
	fullReads := nodes.reads.Load()
	if fullReads == 0 {
		t.Fatal("full metrics fixture did not read inventory")
	}
	entered := make(chan struct{})
	if err := sched.Submit(queue.Task{RunID: "live", LogicalID: "node-a", Kinds: []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}, Execute: func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() }}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("task did not start")
	}
	activity := read("/api/v1/probes/pool?view=activity")
	if string(activity["unit"]) != `"node_lifecycle"` {
		t.Fatalf("missing explicit pool unit: %s", activity["unit"])
	}
	var plans []queue.PoolTask
	if err := json.Unmarshal(activity["tasks"], &plans); err != nil || len(plans) != 1 || len(plans[0].SelectedKinds) != 2 {
		t.Fatalf("node plan projection=%+v err=%v", plans, err)
	}
	if _, ok := activity["total_count"]; ok {
		t.Fatal("activity view invented inventory totals")
	}
	var ids []string
	if err := json.Unmarshal(activity["probing_node_ids"], &ids); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "node-a" {
		t.Fatalf("membership=%v", ids)
	}
	if nodes.reads.Load() != fullReads {
		t.Fatal("activity polling scanned inventory")
	}
	sched.CancelRun("live")
	sched.Wait()
	idle := read("/api/v1/probes/pool?view=activity")
	if string(idle["queue_nodes_count"]) != "0" {
		t.Fatalf("pool not drained: %s", idle["queue_nodes_count"])
	}
	t.Logf("POOL_ACTIVITY_COMPARE full_inventory_reads=%d activity_inventory_reads=0", fullReads)
}
