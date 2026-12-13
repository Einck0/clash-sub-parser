package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func TestProbeItemsHTTPAndExactEvidenceLink(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenAndMigrate(ctx, sqlite.DefaultConfig(filepath.Join(t.TempDir(), "api.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	runs := sqlite.NewProbeRunRepository(db)
	ledger := runs.(domain.ProbeItemRepository)
	obsRepo := sqlite.NewProbeObservationRepository(db)
	node := domain.Node{LogicalID: "http-node", DisplayName: "Synthetic", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, ConnectionRevision: 1}
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	run := &domain.ProbeRun{ID: "http-run", IdempotencyKey: "http-run", ActorScope: "test", State: domain.ProbeRunStateRunning, DeadlineAt: time.Now().Add(time.Minute)}
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := ledger.PlanItems(ctx, run.ID, "manual", []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo}); err != nil {
		t.Fatal(err)
	}
	id := domain.ProbeItemID(run.ID, node.LogicalID, domain.ProbeKindBaseline)
	for _, state := range []string{"queued", "running"} {
		if err := ledger.TransitionItem(ctx, id, state, ""); err != nil {
			t.Fatal(err)
		}
	}
	observation := &domain.ProbeObservation{ID: "http-obs", ProbeRunID: run.ID, NodeLogicalID: node.LogicalID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictRestricted, ObservedAt: time.Now(), ConnectionRevision: &node.ConnectionRevision}
	if err := obsRepo.Create(ctx, observation); err != nil {
		t.Fatal(err)
	}
	service := probe.NewService(runs)
	router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: probeTestAdminToken, ProbeService: service, ProbeRunRepository: runs, ProbeObservationRepository: obsRepo})
	request := func(path string, authenticated bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if authenticated {
			req.Header.Set("Authorization", "Bearer "+probeTestAdminToken)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	rec := request("/api/v1/probes/runs/http-run/items?page=1&page_size=1", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("items status=%d %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Data transporthttp.PaginatedData[domain.ProbeItem] `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	// Verify the public envelope independently of the in-memory ledger.
	if len(response.Data.Items) != 1 || response.Data.Total != 2 || response.Data.Items[0].ObservationID == nil || *response.Data.Items[0].ObservationID != "http-obs" {
		t.Fatalf("item link response %s", rec.Body.String())
	}
	if rec := request("/api/v1/probes/runs/http-run/observations/http-obs", true); rec.Code != http.StatusOK {
		t.Fatalf("exact evidence %d %s", rec.Code, rec.Body.String())
	}
	if rec := request("/api/v1/probes/runs/wrong-run/observations/http-obs", true); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-run tuple accepted %d", rec.Code)
	}
	if rec := request("/api/v1/probes/runs/http-run/items", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated item history %d", rec.Code)
	}
}
