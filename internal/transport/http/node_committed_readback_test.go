package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

type readbackFailureHTTPRepository struct {
	domain.NodeRepository
}

func (r readbackFailureHTTPRepository) GetReadModel(context.Context, string, string) (*domain.NodeReadModel, error) {
	return nil, errors.New("sensitive-sentinel-password-internal")
}

func TestNodePatchRoutesDistinguishCommittedReadbackFailure(t *testing.T) {
	for _, suffix := range []string{"", "/connection"} {
		t.Run(fmt.Sprintf("route_%q", suffix), func(t *testing.T) {
			ctx := context.Background()
			db := newCleanSQLiteDB(t)
			nodes := sqlite.NewNodeRepository(db)
			if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: "http-readback", DisplayName: "Before", Protocol: domain.ProtocolSS, Server: "192.0.2.10", Port: 8388, Active: true}}); err != nil {
				t.Fatal(err)
			}
			before, err := nodes.GetByLogicalID(ctx, "http-readback")
			if err != nil {
				t.Fatal(err)
			}
			cfg := newTestRouterConfig(true)
			cfg.InventoryService = inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), readbackFailureHTTPRepository{nodes}, sqlite.NewNodeSourceRepository(db), nil)
			router := transporthttp.NewRouter(cfg)
			patch := func(body string) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(http.MethodPatch, "/api/v1/nodes/http-readback"+suffix, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+testAdminToken)
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				return rec
			}
			committed := patch(fmt.Sprintf(`{"display_name":"After","expected_connection_revision":%d,"expected_display_name":"Before"}`, before.ConnectionRevision))
			var envelope map[string]any
			if err := json.Unmarshal(committed.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if committed.Code != http.StatusInternalServerError || envelope["code"] != "node_connection_committed_readback_failed" || envelope["message"] != "Connection saved, but node details could not be read; reload node details" || strings.Contains(committed.Body.String(), "sensitive-sentinel") {
				t.Fatalf("committed response status=%d body=%s", committed.Code, committed.Body.String())
			}
			if _, present := envelope["details"]; present {
				t.Fatalf("committed response contains details: %s", committed.Body.String())
			}
			after, err := nodes.GetByLogicalID(ctx, before.LogicalID)
			if err != nil || after.DisplayName != "After" || after.ConnectionRevision != before.ConnectionRevision {
				t.Fatalf("commit state=%+v err=%v", after, err)
			}
			conflict := patch(`{"server":"192.0.2.11","expected_display_name":"Before"}`)
			if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "node_connection_conflict") || strings.Contains(conflict.Body.String(), "node_connection_committed_readback_failed") {
				t.Fatalf("stale guard status=%d body=%s", conflict.Code, conflict.Body.String())
			}
			unchanged, err := nodes.GetByLogicalID(ctx, before.LogicalID)
			if err != nil || unchanged.DisplayName != after.DisplayName || unchanged.Server != after.Server || unchanged.ConnectionRevision != after.ConnectionRevision {
				t.Fatalf("stale guard mutated state=%+v previous=%+v err=%v", unchanged, after, err)
			}
			if _, err := db.ExecContext(ctx, `CREATE TRIGGER http_reject_node_update BEFORE UPDATE OF display_name ON nodes BEGIN SELECT RAISE(ABORT, 'fixture rollback'); END`); err != nil {
				t.Fatal(err)
			}
			rollback := patch(`{"server":"192.0.2.12","expected_display_name":"After"}`)
			if rollback.Code != http.StatusInternalServerError || strings.Contains(rollback.Body.String(), "node_connection_committed_readback_failed") {
				t.Fatalf("rollback status=%d body=%s", rollback.Code, rollback.Body.String())
			}
			final, err := nodes.GetByLogicalID(ctx, before.LogicalID)
			if err != nil || final.Server != after.Server || final.DisplayName != after.DisplayName || final.ConnectionRevision != after.ConnectionRevision {
				t.Fatalf("rollback state=%+v previous=%+v err=%v", final, after, err)
			}
		})
	}
}
