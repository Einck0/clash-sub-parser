package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
)

// Task 5.4: TestAPISemantic_ProbesAndPublications
// Comprehensive, isolated semantic integration test covering Probes and Publications modules.
// Verifies:
//  1. Probes: Missing Idempotency-Key validation, Idempotent Creation & Replay, List, Get, Cancellation state transition, Pool status, Schedule CRUD
//  2. Publications: current preflight, immediate target previews, and genuine 404s for retired frozen URLs
func TestAPISemantic_ProbesAndPublications(t *testing.T) {
	harness := setupTestHarness(t)
	ctx := context.Background()

	// 0. Enable Admin Auth & Export Auth
	harness.TokenHolder.SetAuthSwitches(true, true)

	// Seed an active test node so that policy snapshot and probes have real entities
	now := domain.NowUTC()
	testNodeID := "node_0123456789abcdef0123456789abcdef"
	err := harness.NodeRepo.UpsertBatch(ctx, []domain.Node{
		{
			LogicalID:          testNodeID,
			Protocol:           domain.ProtocolSS,
			DisplayName:        "E2E Probe Edge Node",
			Server:             "198.51.100.222",
			Port:               8388,
			Active:             true,
			ConnectionRevision: 1,
			Credentials:        domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "test-password-1"},
			CreatedAt:          now,
			UpdatedAt:          now,
		},
	})
	if err != nil {
		t.Fatalf("failed to seed test node: %v", err)
	}

	// Attach test node to an enabled subscription with a successful fetch
	subID := "sub-e2e-probe-pub-01"
	fetchID := "fetch-e2e-probe-pub-01"
	nowStr := now.Format(time.RFC3339)
	_, err = harness.DB.ExecContext(ctx, `
		INSERT INTO subscriptions (id, name, source_url_secret_ref, enabled, revision, created_at, updated_at)
		VALUES (?, 'E2E Probe Sub', 'secret://url', 1, 'rev1', ?, ?);
	`, subID, nowStr, nowStr)
	if err != nil {
		t.Fatalf("failed to seed subscription: %v", err)
	}
	_, err = harness.DB.ExecContext(ctx, `
		INSERT INTO subscription_fetches (id, subscription_id, started_at, finished_at, outcome)
		VALUES (?, ?, ?, ?, 'success');
	`, fetchID, subID, nowStr, nowStr)
	if err != nil {
		t.Fatalf("failed to seed subscription fetch: %v", err)
	}
	_, err = harness.DB.ExecContext(ctx, `
		INSERT INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id)
		VALUES (?, ?, ?);
	`, testNodeID, subID, fetchID)
	if err != nil {
		t.Fatalf("failed to seed node source: %v", err)
	}

	sqlitetest.AdoptSourceFixture(t, harness.DB, subID, fetchID)

	// Ensure an active policy revision exists with default group/rule covering this node
	activeRev, err := harness.RevisionService.GetActive(ctx)
	if err != nil || activeRev == nil {
		t.Fatalf("failed to get active revision: %v", err)
	}

	groupID := domain.MustNewUUIDv7()
	if _, err := harness.PolicyRepo.SaveGroupWithSources(ctx, &domain.NodeGroup{
		ID: groupID, Name: "Probe Publication Route", GroupType: domain.GroupTypeSelect,
		InheritGlobalFilter: true, CreatedAt: now, UpdatedAt: now,
	}, 0, []domain.MemberSource{{ID: domain.MustNewUUIDv7(), Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &testNodeID}}); err != nil {
		t.Fatalf("persist publication route members: %v", err)
	}
	members, err := harness.PolicyRepo.GetSourcesByGroup(ctx, groupID)
	if err != nil || len(members) != 1 || members[0].NodeLogicalID == nil || *members[0].NodeLogicalID != testNodeID {
		t.Fatal("publication route member did not persist")
	}
	if err := harness.PolicyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
		ID: domain.MustNewUUIDv7(), RevisionID: activeRev.ID, TargetGroupID: groupID,
		Expression: "MATCH", Enabled: true,
	}); err != nil {
		t.Fatalf("persist publication MATCH route: %v", err)
	}

	// =========================================================================
	// Part 1: Probes Lifecycle, Idempotency & State Machine
	// =========================================================================

	// 1.1 Unauthenticated POST /api/v1/probes/runs -> 401 Unauthorized
	probeBody := map[string]any{
		"target":           "selected",
		"config_revision":  activeRev.ID,
		"node_logical_ids": []string{testNodeID},
		"kinds":            []string{"baseline"},
	}
	resp, err := harness.Request(http.MethodPost, "/api/v1/probes/runs", probeBody, nil, nil)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated probe run creation, got %d", resp.StatusCode)
	}

	// 1.2 Missing Idempotency-Key Header -> 422 Unprocessable Entity
	resp, err = harness.AuthRequest(http.MethodPost, "/api/v1/probes/runs", probeBody, nil)
	if err != nil || resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for missing Idempotency-Key header, got %d", resp.StatusCode)
	}

	// 1.3 Valid Probe Run Creation with Idempotency-Key -> 201 Created
	idempKey := "e2e-idemp-probe-key-001"
	headers := map[string]string{"Idempotency-Key": idempKey}
	resp, err = harness.AuthRequest(http.MethodPost, "/api/v1/probes/runs", probeBody, headers)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for valid probe run creation, got %d body=%s", resp.StatusCode, resp.Body)
	}
	var createdRun struct {
		Data struct {
			RunID string `json:"run_id"`
			State string `json:"state"`
		} `json:"data"`
	}
	if err := resp.JSON(&createdRun); err != nil || createdRun.Data.RunID == "" {
		t.Fatalf("unmarshal created probe run: %v", err)
	}
	runID1 := createdRun.Data.RunID

	// DB verification: probe run row exists in `probe_runs` table!
	var dbRunCount int
	err = harness.DB.QueryRowContext(ctx, "SELECT count(1) FROM probe_runs WHERE id = ?", runID1).Scan(&dbRunCount)
	if err != nil || dbRunCount != 1 {
		t.Fatalf("DB verification failed: probe_runs record not found, count=%d", dbRunCount)
	}

	// 1.4 Idempotency Replay: Re-sending request with the SAME Idempotency-Key
	// MUST return the SAME runID without inserting a second row into `probe_runs`!
	resp, err = harness.AuthRequest(http.MethodPost, "/api/v1/probes/runs", probeBody, headers)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("idempotency replay failed: status=%d", resp.StatusCode)
	}
	var replayRun struct {
		Data struct {
			RunID string `json:"run_id"`
		} `json:"data"`
	}
	if err := resp.JSON(&replayRun); err != nil {
		t.Fatalf("decode replay run: %v", err)
	}
	if replayRun.Data.RunID != runID1 {
		t.Fatalf("IDEMPOTENCY VIOLATION: expected identical runID %s on replay, got %s", runID1, replayRun.Data.RunID)
	}
	var totalRuns int
	if err := harness.DB.QueryRowContext(ctx, "SELECT count(1) FROM probe_runs WHERE idempotency_key = ?", idempKey).Scan(&totalRuns); err != nil {
		t.Fatalf("read idempotency persistence: %v", err)
	}
	if totalRuns != 1 {
		t.Fatalf("IDEMPOTENCY VIOLATION: multiple rows created for same idempotency key: %d", totalRuns)
	}

	// 1.5 List Probe Runs: GET /api/v1/probes/runs -> 200 OK
	resp, err = harness.AuthRequest(http.MethodGet, "/api/v1/probes/runs?page=1&page_size=10", nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/probes/runs failed: %d", resp.StatusCode)
	}

	// 1.6 Get Probe Run Detail: GET /api/v1/probes/runs/{run_id} -> 200 OK
	resp, err = harness.AuthRequest(http.MethodGet, "/api/v1/probes/runs/"+runID1, nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/probes/runs/%s failed: %d", runID1, resp.StatusCode)
	}

	// 1.7 Probe Run Cancellation: POST /api/v1/probes/runs/{run_id}/cancel
	// Seed a queued probe run directly to test active cancellation
	queuedRunID := "run-e2e-queued-for-cancel"
	err = harness.ProbeRunRepo.Create(ctx, &domain.ProbeRun{
		ID:             queuedRunID,
		IdempotencyKey: "idemp-cancel-target-001",
		ActorScope:     "default",
		State:          domain.ProbeRunStateQueued,
		DeadlineAt:     domain.NowUTC().Add(time.Hour),
		CreatedAt:      domain.NowUTC(),
		UpdatedAt:      domain.NowUTC(),
	})
	if err != nil {
		t.Fatalf("failed to seed queued probe run: %v", err)
	}

	// Active cancellation on queued run -> 200 OK
	resp, err = harness.AuthRequest(http.MethodPost, fmt.Sprintf("/api/v1/probes/runs/%s/cancel", queuedRunID), nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/probes/runs/%s/cancel failed: %d body=%s", queuedRunID, resp.StatusCode, resp.Body)
	}

	// DB verification: state in `probe_runs` has transitioned to 'cancelled'
	var runState string
	if err := harness.DB.QueryRowContext(ctx, "SELECT state FROM probe_runs WHERE id = ?", queuedRunID).Scan(&runState); err != nil {
		t.Fatalf("read cancelled run state: %v", err)
	}
	if runState != string(domain.ProbeRunStateCancelled) {
		t.Fatalf("expected state 'cancelled' after cancellation, got %q", runState)
	}

	// Idempotent cancellation: re-cancelling returns 200 OK with state 'cancelled'
	resp, err = harness.AuthRequest(http.MethodPost, fmt.Sprintf("/api/v1/probes/runs/%s/cancel", queuedRunID), nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on idempotent probe cancel, got %d", resp.StatusCode)
	}

	// 1.8 Probe Run Observations: GET /api/v1/probes/runs/{run_id}/observations -> 200 OK
	resp, err = harness.AuthRequest(http.MethodGet, fmt.Sprintf("/api/v1/probes/runs/%s/observations", runID1), nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/probes/runs/%s/observations failed: %d", runID1, resp.StatusCode)
	}

	// 1.9 Probe Pool Status: GET /api/v1/probes/pool -> 200 OK
	resp, err = harness.AuthRequest(http.MethodGet, "/api/v1/probes/pool", nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/probes/pool failed: %d", resp.StatusCode)
	}

	// 1.10 Probe Schedule CRUD: GET and PUT /api/v1/probes/schedule -> 200 OK
	resp, err = harness.AuthRequest(http.MethodGet, "/api/v1/probes/schedule", nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/probes/schedule failed: %d", resp.StatusCode)
	}
	scheduleUpdate := map[string]any{
		"enabled":                true,
		"kind_intervals_seconds": map[string]int{"baseline": 600},
	}
	resp, err = harness.AuthRequest(http.MethodPut, "/api/v1/probes/schedule", scheduleUpdate, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/probes/schedule failed: %d", resp.StatusCode)
	}

	// =========================================================================
	// Part 2: current preflight, immediate preview and removed frozen routes
	// =========================================================================
	for _, target := range []string{"mihomo", "singbox", "surge", "qx"} {
		resp, err = harness.AuthRequest(http.MethodPost, "/api/v1/publications/preflight", map[string]any{"target": target}, nil)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("preflight %s failed: status=%d body=%s err=%v", target, resp.StatusCode, resp.Body, err)
		}
		for _, suffix := range []string{"", "?format=raw"} {
			resp, err = harness.AuthRequest(http.MethodPost, "/api/v1/publications/preview"+suffix, map[string]any{
				"target": target, "revision_id": activeRev.ID,
			}, nil)
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("preview %s%s failed: status=%d body=%s err=%v", target, suffix, resp.StatusCode, resp.Body, err)
			}
			if len(resp.Body) == 0 || strings.Contains(string(resp.Body), `"snapshot_id"`) || strings.Contains(string(resp.Body), `"publication_id"`) || !strings.Contains(string(resp.Body), "E2E Probe Edge Node") {
				t.Fatalf("preview %s%s must contain consumer config without frozen publication identity: %s", target, suffix, resp.Body)
			}
			if suffix == "?format=raw" {
				disposition := resp.Header.Get("Content-Disposition")
				if !strings.HasPrefix(disposition, "inline; filename=") || resp.Header.Get("Cache-Control") != "no-store" {
					t.Fatalf("raw preview must be inline and non-cacheable: %v", resp.Header)
				}
				if target == "mihomo" && disposition != `inline; filename="mihomo.yaml"` {
					t.Fatalf("Mihomo raw preview filename changed: %q", disposition)
				}
			}
		}
	}

	// Old frozen URLs must not be served or fall through to the SPA.
	for _, path := range []string{"/publish/v1/retired-id", "/p/retired-id"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			resp, err = harness.Request(method, path, nil, nil, nil)
			if err != nil || resp.StatusCode != http.StatusNotFound {
				t.Fatalf("retired frozen route %s %s returned %d, err=%v", method, path, resp.StatusCode, err)
			}
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		path := "/api/v1/publications"
		if method != http.MethodPost {
			path += "/retired-id"
		}
		resp, err = harness.AuthRequest(method, path, map[string]any{"target": "mihomo"}, nil)
		if err != nil || resp.StatusCode != http.StatusNotFound {
			t.Fatalf("retired management route %s %s returned %d, err=%v", method, path, resp.StatusCode, err)
		}
	}

	// Preview must not create frozen state; live subscription links remain supported.
	var publicationTableCount int
	if err := harness.DB.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='publications'`).Scan(&publicationTableCount); err != nil || publicationTableCount != 0 {
		t.Fatalf("frozen publication table remains: count=%d err=%v", publicationTableCount, err)
	}
	if _, err := harness.DB.ExecContext(ctx, `SELECT 1 FROM subscription_links LIMIT 0`); err != nil {
		t.Fatalf("live subscription-link storage is unavailable: %v", err)
	}
	// 1.8 Probes Schedule Trigger & Batches
	resp, err = harness.AuthRequest(http.MethodPost, "/api/v1/probes/schedule/trigger", map[string]any{}, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/probes/schedule/trigger failed: %d body=%s", resp.StatusCode, resp.Body)
	}

	resp, err = harness.AuthRequest(http.MethodGet, "/api/v1/probes/batches", nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/probes/batches failed: %d", resp.StatusCode)
	}
}
