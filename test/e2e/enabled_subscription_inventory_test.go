package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
)

func TestEnabledSubscriptionInventoryE2E(t *testing.T) {
	harness := setupTestHarness(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := now.Format(time.RFC3339)

	// 1. Setup Subscriptions:
	// - subA: enabled = 1
	// - subB: enabled = 0
	// - subC: enabled = 1 (never had a successful fetch)
	// - subD: enabled = 1 (had successful fetch F1, then newer failed fetch F2 -> keeps F1)
	subA := "01a10000-0000-7000-8000-00000000000a"
	subB := "01a10000-0000-7000-8000-00000000000b"
	subC := "01a10000-0000-7000-8000-00000000000c"
	subD := "01a10000-0000-7000-8000-00000000000d"

	for _, s := range []struct {
		id      string
		name    string
		enabled int
	}{
		{subA, "Subscription A", 1},
		{subB, "Subscription B", 0},
		{subC, "Subscription C", 1},
		{subD, "Subscription D", 1},
	} {
		_, err := harness.DB.ExecContext(ctx, `
			INSERT INTO subscriptions (id, name, source_url_secret_ref, enabled, revision, created_at, updated_at)
			VALUES (?, ?, 'secret://url', ?, 'rev1', ?, ?);
		`, s.id, s.name, s.enabled, nowStr, nowStr)
		if err != nil {
			t.Fatalf("failed to insert subscription %s: %v", s.id, err)
		}
	}

	// 2. Setup Fetches:
	// - subA: fetchA1 (success)
	// - subB: fetchB1 (success)
	// - subC: fetchC1 (failed)
	// - subD: fetchD1 (success, started 2h ago), fetchD2 (failed, started 1h ago)
	fetchA1 := "01a10000-0000-7000-9000-0000000000a1"
	fetchB1 := "01a10000-0000-7000-9000-0000000000b1"
	fetchC1 := "01a10000-0000-7000-9000-0000000000c1"
	fetchD1 := "01a10000-0000-7000-9000-0000000000d1"
	fetchD2 := "01a10000-0000-7000-9000-0000000000d2"

	time2hAgo := now.Add(-2 * time.Hour).Format(time.RFC3339)
	time1hAgo := now.Add(-1 * time.Hour).Format(time.RFC3339)

	for _, f := range []struct {
		id      string
		subID   string
		started string
		outcome string
	}{
		{fetchA1, subA, nowStr, "success"},
		{fetchB1, subB, nowStr, "success"},
		{fetchC1, subC, nowStr, "failed"},
		{fetchD1, subD, time2hAgo, "success"},
		{fetchD2, subD, time1hAgo, "failed"},
	} {
		_, err := harness.DB.ExecContext(ctx, `
			INSERT INTO subscription_fetches (id, subscription_id, started_at, finished_at, outcome)
			VALUES (?, ?, ?, ?, ?);
		`, f.id, f.subID, f.started, f.started, f.outcome)
		if err != nil {
			t.Fatalf("failed to insert fetch %s: %v", f.id, err)
		}
	}

	// 3. Setup Nodes:
	// - node-a-only: only in subA, active=1
	// - node-shared-ab: in subA and subB, active=1
	// - node-inactive-a: in subA, active=0 (inactive proxy)
	// - node-orphan: no subscription source, active=1; explicitly confirmed manual below
	// - node-b-only: only in subB (disabled), active=1
	// - node-notice-a: in subA, confirmed notice (entry_kind='notice')
	// - node-unknown-a: in subA, normal unknown proxy (not confirmed notice)
	// - node-d-member: in subD's fetchD1, active=1 (retained despite fetchD2 failing)
	// - node-removed-a: was in old fetch of subA, not in fetchA1 -> excluded
	const (
		nodeA        = "node_00000000000000000000000000000001"
		nodeShared   = "node_00000000000000000000000000000002"
		nodeInactive = "node_00000000000000000000000000000003"
		nodeOrphan   = "node_00000000000000000000000000000004"
		nodeB        = "node_00000000000000000000000000000005"
		nodeNotice   = "node_00000000000000000000000000000006"
		nodeUnknown  = "node_00000000000000000000000000000007"
		nodeD        = "node_00000000000000000000000000000008"
		nodeRemoved  = "node_00000000000000000000000000000009"
	)
	nodes := []struct {
		id     string
		name   string
		proto  string
		active int
	}{
		{nodeA, "Node A Only", "ss", 1},
		{nodeShared, "Shared Node AB", "vmess", 1},
		{nodeInactive, "Inactive Node A", "vless", 0},
		{nodeOrphan, "Orphan Node No Source", "trojan", 1},
		{nodeB, "Node B Only", "ss", 1},
		{nodeNotice, "Notice Node A 127.0.0.1", "vmess", 1},
		{nodeUnknown, "Unknown Normal Proxy", "hysteria2", 1},
		{nodeD, "Node D Member Retained", "ss", 1},
		{nodeRemoved, "Old Removed Node A", "ss", 1},
	}

	for _, n := range nodes {
		credentials := domain.InboundProtocolCredential{}
		switch domain.Protocol(n.proto) {
		case domain.ProtocolSS:
			credentials.Method, credentials.Password = "aes-128-gcm", "synthetic-ss-password"
		case domain.ProtocolVMess, domain.ProtocolVLESS:
			credentials.UUID = "11111111-2222-4333-8444-555555555555"
		case domain.ProtocolTrojan, domain.ProtocolHysteria2:
			credentials.Password = "synthetic-tls-password"
		}
		if !domain.IsValidLogicalID(n.id) {
			t.Fatal("fixture requires a legal persistent node identity")
		}
		if err := harness.NodeRepo.UpsertBatch(ctx, []domain.Node{{LogicalID: n.id, Protocol: domain.Protocol(n.proto), DisplayName: n.name, Server: "198.51.100.1", Port: 8388, Credentials: credentials, Active: n.active == 1, ConnectionRevision: 1, CreatedAt: now, UpdatedAt: now}}); err != nil {
			t.Fatalf("persist synthetic node: %v", err)
		}
	}

	// No source is not positive manual evidence. Verify that the bare orphan is
	// excluded before giving this synthetic manual fixture an explicit audit row.
	unknownNodes, err := harness.NodeRepo.ListAll(ctx, domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions})
	if err != nil {
		t.Fatalf("read scope before manual confirmation: %v", err)
	}
	for _, node := range unknownNodes {
		if node.LogicalID == nodeOrphan {
			t.Fatal("an unknown orphan must not be admitted as a manual node")
		}
	}
	if _, err := harness.DB.ExecContext(ctx, `
		INSERT INTO node_source_history
		(id, node_logical_id, source_identity, source_label, relation_state, cause, evidence_kind, evidence_key, created_at)
		VALUES ('e2e-manual-orphan', ?, 'manual:user', 'Manual', 'verified', 'manual_confirmed', 'fixture', 'e2e-manual-orphan', ?);
	`, nodeOrphan, nowStr); err != nil {
		t.Fatalf("confirm synthetic manual node: %v", err)
	}

	// 4. Setup node_sources:
	if _, err := harness.DB.ExecContext(ctx, `INSERT INTO subscription_fetches (id,subscription_id,started_at,finished_at,outcome) VALUES ('old-stale-fetch-id',?,?,?,'success')`, subA, time2hAgo, time2hAgo); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []struct {
		nodeID  string
		subID   string
		fetchID string
	}{
		{nodeA, subA, fetchA1},
		{nodeShared, subA, fetchA1},
		{nodeShared, subB, fetchB1},
		{nodeInactive, subA, fetchA1},
		// Confirmed manual orphan has NO subscription source.
		{nodeB, subB, fetchB1},
		{nodeNotice, subA, fetchA1},
		{nodeUnknown, subA, fetchA1},
		{nodeD, subD, fetchD1},
		{nodeRemoved, subA, "old-stale-fetch-id"},
	} {
		_, err := harness.DB.ExecContext(ctx, `
			INSERT INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id)
			VALUES (?, ?, ?);
		`, ns.nodeID, ns.subID, ns.fetchID)
		if err != nil {
			t.Fatalf("failed to insert node_source (%s, %s): %v", ns.nodeID, ns.subID, err)
		}
	}

	// 5. Setup subscription_entries for notice classification:
	payloadA1 := "01a10000-0000-7000-a000-0000000000a1"
	_, err = harness.DB.ExecContext(ctx, `
		INSERT INTO subscription_payloads (id, subscription_id, fetch_id, content_digest, body_blob, http_status, headers_json, pinned, created_at)
		VALUES (?, ?, ?, 'sha256:digest', X'', 200, '{}', 0, ?);
	`, payloadA1, subA, fetchA1, nowStr)
	if err != nil {
		t.Fatalf("failed to insert payload: %v", err)
	}

	// entry for node-notice-a is confirmed notice
	_, err = harness.DB.ExecContext(ctx, `
		INSERT INTO subscription_entries (id, payload_id, subscription_id, ordinal, source_key, raw_name, protocol, server, port, entry_kind, classification_reason, node_logical_id, created_at)
		VALUES ('entry-notice-a', ?, ?, 0, 'k-notice', 'Notice Node A', 'vmess', '127.0.0.1', 1, 'notice', 'notice reason', ?, ?);
	`, payloadA1, subA, nodeNotice, nowStr)
	if err != nil {
		t.Fatalf("failed to insert notice entry: %v", err)
	}

	// entry for node-unknown-a is unknown (not notice)
	_, err = harness.DB.ExecContext(ctx, `
		INSERT INTO subscription_entries (id, payload_id, subscription_id, ordinal, source_key, raw_name, protocol, server, port, entry_kind, classification_reason, node_logical_id, created_at)
		VALUES ('entry-unknown-a', ?, ?, 1, 'k-unknown', 'Unknown Proxy', 'hysteria2', '198.51.100.2', 443, 'unknown', 'unknown reason', ?, ?);
	`, payloadA1, subA, nodeUnknown, nowStr)
	if err != nil {
		t.Fatalf("failed to insert unknown entry: %v", err)
	}

	sqlitetest.AdoptSourceFixture(t, harness.DB, subA, fetchA1)
	sqlitetest.AdoptSourceFixture(t, harness.DB, subB, fetchB1)
	sqlitetest.AdoptSourceFixture(t, harness.DB, subD, fetchD1)
	if _, err := harness.DB.ExecContext(ctx, `UPDATE subscription_current_state SET last_attempt_fetch_id=?,last_attempt_status='failed' WHERE subscription_id=?`, fetchD2, subD); err != nil {
		t.Fatal(err)
	}

	authHeader := "Bearer " + harness.InitialAdminToken

	// ==========================================
	// Test Case 1: GET /api/v1/nodes default scope = enabled_subscriptions
	// ==========================================
	t.Run("GET /nodes default scope returns Scope E", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/nodes", nil)
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}

		var body struct {
			Data struct {
				Items []inventory.NodeView `json:"items"`
				Total int                  `json:"total"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}

		// Expected in Scope E:
		// - node-a-only (subA enabled)
		// - node-shared-ab (subA enabled)
		// - node-inactive-a (subA enabled, active=0 is NOT excluded from E!)
		// - node-unknown-a (subA enabled, not notice)
		// - node-d-member (subD enabled, last good fetchD1)
		// - node-orphan (manual node without subscription sources)
		// Total = 6!
		// Excluded:
		// - node-b-only (subB disabled)
		// - node-notice-a (confirmed notice)
		// - node-removed-a (stale fetch)
		if body.Data.Total != 6 {
			var ids []string
			for _, it := range body.Data.Items {
				ids = append(ids, it.LogicalID)
			}
			t.Fatalf("expected total 6 in Scope E, got %d (ids: %v)", body.Data.Total, ids)
		}

		idsMap := make(map[string]bool)
		for _, it := range body.Data.Items {
			idsMap[it.LogicalID] = true
		}
		for _, expectedID := range []string{nodeA, nodeShared, nodeInactive, nodeUnknown, nodeD, nodeOrphan} {
			if !idsMap[expectedID] {
				t.Errorf("expected node %s in Scope E", expectedID)
			}
		}
		for _, excludedID := range []string{nodeB, nodeNotice, nodeRemoved} {
			if idsMap[excludedID] {
				t.Errorf("node %s must NOT be in Scope E", excludedID)
			}
		}
	})

	// ==========================================
	// Test Case 2: GET /api/v1/nodes?active_only=true on top of Scope E
	// ==========================================
	t.Run("GET /nodes active_only filters on top of Scope E", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/nodes?active_only=true", nil)
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		var body struct {
			Data struct {
				Items []inventory.NodeView `json:"items"`
				Total int                  `json:"total"`
			} `json:"data"`
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("active-only inventory failed: status=%d", resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode active-only inventory: %v", err)
		}

		// node-inactive-a excluded, so 6 - 1 = 5
		if body.Data.Total != 5 {
			t.Fatalf("expected total 5, got %d", body.Data.Total)
		}
	})

	// ==========================================
	// Test Case 3: GET /api/v1/nodes?scope=all_assets returns all 9 assets
	// ==========================================
	t.Run("GET /nodes scope=all_assets returns full ledger", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/nodes?scope=all_assets", nil)
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		var body struct {
			Data struct {
				Items []inventory.NodeView `json:"items"`
				Total int                  `json:"total"`
			} `json:"data"`
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("full-ledger inventory failed: status=%d", resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode full-ledger inventory: %v", err)
		}

		if body.Data.Total != 9 {
			t.Fatalf("expected total 9 in all_assets, got %d", body.Data.Total)
		}
	})

	// ==========================================
	// Test Case 4: Unknown scope returns 400 invalid_node_scope
	// ==========================================
	t.Run("GET /nodes unknown scope returns 400 invalid_node_scope", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/nodes?scope=unknown_scope", nil)
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", resp.StatusCode)
		}
		var errResp struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&errResp); err != nil {
			t.Fatalf("decode invalid-scope rejection: %v", err)
		}
		if errResp.Code != "invalid_node_scope" {
			t.Fatalf("expected error code invalid_node_scope, got %s", errResp.Code)
		}
	})

	// ==========================================
	// Test Case 5: Single Node GET and PATCH works for historical/orphan assets
	// ==========================================
	t.Run("GET and PATCH node detail works for orphan/historical node", func(t *testing.T) {
		// GET the confirmed manual node (no subscription source).
		req, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/nodes/"+nodeOrphan, nil)
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for orphan node detail, got %d", resp.StatusCode)
		}

		// PATCH node-orphan connection
		patchBody := `{"display_name": "Renamed Orphan Node"}`
		patchReq, _ := http.NewRequest(http.MethodPatch, harness.Server.URL+"/api/v1/nodes/"+nodeOrphan+"/connection", strings.NewReader(patchBody))
		patchReq.Header.Set("Authorization", authHeader)
		patchReq.Header.Set("Content-Type", "application/json")
		patchResp, err := http.DefaultClient.Do(patchReq)
		if err != nil {
			t.Fatal(err)
		}
		defer patchResp.Body.Close()
		if patchResp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for orphan patch, got %d", patchResp.StatusCode)
		}
		persisted, err := harness.NodeRepo.GetByLogicalID(ctx, nodeOrphan)
		if err != nil || persisted.DisplayName != "Renamed Orphan Node" || !domain.IsValidLogicalID(persisted.LogicalID) {
			t.Fatal("orphan connection edit did not persist on the legal node identity")
		}
	})

	// ==========================================
	// Test Case 6: GET /api/v1/subscriptions returns node_count, source_node_count, counts_scope
	// ==========================================
	t.Run("GET /subscriptions reports per-sub counts and overlap", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/subscriptions", nil)
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		var body struct {
			Data struct {
				Items []struct {
					ID              string `json:"id"`
					Name            string `json:"name"`
					Enabled         bool   `json:"enabled"`
					NodeCount       int    `json:"node_count"`
					SourceNodeCount int    `json:"source_node_count"`
					CountsScope     string `json:"counts_scope"`
				} `json:"items"`
			} `json:"data"`
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("subscription counts request failed: status=%d", resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode subscription counts: %v", err)
		}

		subMap := make(map[string]struct {
			Enabled         bool
			NodeCount       int
			SourceNodeCount int
			CountsScope     string
		})
		for _, it := range body.Data.Items {
			subMap[it.ID] = struct {
				Enabled         bool
				NodeCount       int
				SourceNodeCount int
				CountsScope     string
			}{it.Enabled, it.NodeCount, it.SourceNodeCount, it.CountsScope}
		}

		// subA (enabled): members in fetchA1 excluding notice (node-notice-a excluded):
		// - node-a-only
		// - node-shared-ab
		// - node-inactive-a
		// - node-unknown-a
		// Count = 4!
		subAInfo := subMap[subA]
		if subAInfo.CountsScope != "enabled_subscriptions" {
			t.Errorf("expected counts_scope enabled_subscriptions, got %s", subAInfo.CountsScope)
		}
		if subAInfo.NodeCount != 4 || subAInfo.SourceNodeCount != 4 {
			t.Errorf("subA: expected node_count 4 and source_node_count 4, got %d / %d", subAInfo.NodeCount, subAInfo.SourceNodeCount)
		}

		// subB (disabled):
		// - node-shared-ab
		// - node-b-only
		// source_node_count = 2, node_count = 0 (disabled)!
		subBInfo := subMap[subB]
		if subBInfo.NodeCount != 0 {
			t.Errorf("disabled subB node_count must be 0, got %d", subBInfo.NodeCount)
		}
		if subBInfo.SourceNodeCount != 2 {
			t.Errorf("disabled subB source_node_count must be 2, got %d", subBInfo.SourceNodeCount)
		}

		// subC (enabled, but all fetches failed):
		// node_count = 0, source_node_count = 0
		subCInfo := subMap[subC]
		if subCInfo.NodeCount != 0 || subCInfo.SourceNodeCount != 0 {
			t.Errorf("subC without good fetch: expected 0/0, got %d / %d", subCInfo.NodeCount, subCInfo.SourceNodeCount)
		}

		// subD (enabled, latest good fetchD1):
		// - node-d-member -> 1
		subDInfo := subMap[subD]
		if subDInfo.NodeCount != 1 || subDInfo.SourceNodeCount != 1 {
			t.Errorf("subD: expected 1/1, got %d / %d", subDInfo.NodeCount, subDInfo.SourceNodeCount)
		}
	})

	// ==========================================
	// Test Case 7: Toggle subA disabled -> Scope E changes instantly, node active untouched
	// ==========================================
	t.Run("Toggle subA disabled and re-enabled", func(t *testing.T) {
		// Disable subA: PATCH /api/v1/subscriptions/subA
		toggleReq, _ := http.NewRequest(http.MethodPatch, harness.Server.URL+"/api/v1/subscriptions/"+subA, strings.NewReader(`{"enabled": false}`))
		toggleReq.Header.Set("Authorization", authHeader)
		toggleReq.Header.Set("If-Match", "rev1")
		toggleReq.Header.Set("Content-Type", "application/json")
		toggleResp, err := http.DefaultClient.Do(toggleReq)
		if err != nil {
			t.Fatal(err)
		}
		defer toggleResp.Body.Close()
		if toggleResp.StatusCode != http.StatusOK {
			t.Fatalf("failed to disable subA: %d", toggleResp.StatusCode)
		}

		var toggleView struct {
			Data struct {
				Revision string `json:"revision"`
			} `json:"data"`
		}
		if err := json.NewDecoder(toggleResp.Body).Decode(&toggleView); err != nil {
			t.Fatalf("decode disabled subscription revision: %v", err)
		}
		if toggleView.Data.Revision == "" {
			t.Fatal("disabled subscription has no revision")
		}
		// Restore state even if a disabled-scope assertion fails, so the later
		// pool test reports its own behavior rather than a cascading fixture error.
		t.Cleanup(func() {
			enableReq, err := http.NewRequest(http.MethodPatch, harness.Server.URL+"/api/v1/subscriptions/"+subA, strings.NewReader(`{"enabled": true}`))
			if err != nil {
				t.Fatal(err)
			}
			enableReq.Header.Set("Authorization", authHeader)
			enableReq.Header.Set("If-Match", toggleView.Data.Revision)
			enableReq.Header.Set("Content-Type", "application/json")
			enableResp, err := http.DefaultClient.Do(enableReq)
			if err != nil {
				t.Fatalf("restore enabled subA: %v", err)
			}
			defer enableResp.Body.Close()
			if enableResp.StatusCode != http.StatusOK {
				t.Fatalf("restore enabled subA: status %d", enableResp.StatusCode)
			}
		})

		// Verify Scope E now: subA is disabled, subB is disabled, subC has 0.
		// Only subD has a subscription member; the confirmed manual node remains.
		req, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/nodes", nil)
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal("disabled-scope HTTP request failed")
		}
		var bodyAfterDisable struct {
			Data struct {
				Items []inventory.NodeView `json:"items"`
				Total int                  `json:"total"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&bodyAfterDisable); err != nil {
			resp.Body.Close()
			t.Fatalf("decode disabled inventory: %v", err)
		}
		resp.Body.Close()

		if bodyAfterDisable.Data.Total != 2 {
			t.Fatalf("expected Scope E to contain node-d-member and node-orphan after disabling subA, got total %d", bodyAfterDisable.Data.Total)
		}
	})

	t.Run("Scope E restored after re-enabling subA", func(t *testing.T) {
		// The preceding subtest's cleanup re-enables subA even on failure.
		req2, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/nodes", nil)
		req2.Header.Set("Authorization", authHeader)
		resp2, err := http.DefaultClient.Do(req2)
		if err != nil {
			t.Fatal("restored-scope HTTP request failed")
		}
		var bodyAfterReenable struct {
			Data struct {
				Total int `json:"total"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp2.Body).Decode(&bodyAfterReenable); err != nil {
			resp2.Body.Close()
			t.Fatalf("decode restored inventory: %v", err)
		}
		resp2.Body.Close()

		if bodyAfterReenable.Data.Total != 6 {
			t.Fatalf("expected Scope E restored to 6, got %d", bodyAfterReenable.Data.Total)
		}
	})

	// ==========================================
	// Test Case 8: GET /api/v1/probes/pool inventory_total vs candidate_total reconciliation
	// ==========================================
	t.Run("GET /probes/pool inventory vs candidate reconciliation", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/probes/pool", nil)
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		var poolResp struct {
			Data domain.ProbePoolStatus `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&poolResp); err != nil {
			t.Fatalf("decode pool: %v", err)
		}

		// Scope E total inventory = 6
		// Scope E candidate (active=1) = 5 (node-inactive-a has active=0)
		if poolResp.Data.Scope != "enabled_subscriptions" {
			t.Errorf("expected pool scope enabled_subscriptions, got %s", poolResp.Data.Scope)
		}
		if poolResp.Data.InventoryTotal != 6 {
			t.Errorf("expected inventory_total 6, got %d", poolResp.Data.InventoryTotal)
		}
		if poolResp.Data.CandidateTotal != 5 {
			t.Errorf("expected candidate_total 5, got %d", poolResp.Data.CandidateTotal)
		}
		if poolResp.Data.TotalCount != 5 {
			t.Errorf("expected legacy total_count 5 (matching candidate_total), got %d", poolResp.Data.TotalCount)
		}
	})

	// ==========================================
	// Test Case 9: Zero enabled / all disabled:
	// E=0, pool=0, publication preview keeps the inventory empty while emitting the global PASS group,
	// and prior published bytes remain immutable.
	// ==========================================
	t.Run("Zero enabled and orphan inventory: E=0, pool=0, global PASS preview, immutable old published bytes", func(t *testing.T) {
		// 1. Setup policy group and revision while subA is enabled
		revID := domain.MustNewUUIDv7()
		if err := harness.RevisionRepo.Create(ctx, &domain.ConfigurationRevision{
			ID: revID, ContentDigest: "sha256:e2e-rev-digest", State: domain.RevisionStateDraft, CreatedAt: domain.NowUTC(),
		}); err != nil {
			t.Fatalf("create publication revision: %v", err)
		}
		if err := harness.RevisionRepo.SetActive(ctx, revID); err != nil {
			t.Fatalf("activate publication revision: %v", err)
		}
		groupID := domain.MustNewUUIDv7()
		nodeAID := nodeA
		if _, err := harness.PolicyRepo.SaveGroupWithSources(ctx, &domain.NodeGroup{
			ID: groupID, Name: "TEST-GROUP", GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true, CreatedAt: now, UpdatedAt: now,
		}, 0, []domain.MemberSource{{ID: domain.MustNewUUIDv7(), Operation: domain.OperationAdd, Kind: domain.SourceKindManualNode, NodeLogicalID: &nodeAID}}); err != nil {
			t.Fatalf("persist explicit publication member: %v", err)
		}
		savedSources, err := harness.PolicyRepo.GetSourcesByGroup(ctx, groupID)
		if err != nil || len(savedSources) != 1 || savedSources[0].NodeLogicalID == nil || *savedSources[0].NodeLogicalID != nodeA {
			t.Fatal("explicit publication member was not saved")
		}
		if err := harness.PolicyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
			ID: domain.MustNewUUIDv7(), RevisionID: revID, TargetGroupID: groupID, Expression: "MATCH", Enabled: true,
		}); err != nil {
			t.Fatalf("persist publication route: %v", err)
		}

		// 2. Preview and Publish while subA is enabled
		prevReq, _ := http.NewRequest(http.MethodPost, harness.Server.URL+"/api/v1/publications/preview", strings.NewReader(`{"target": "mihomo"}`))
		prevReq.Header.Set("Authorization", authHeader)
		prevReq.Header.Set("Content-Type", "application/json")
		prevResp, err := http.DefaultClient.Do(prevReq)
		if err != nil {
			t.Fatal(err)
		}
		var prevData struct {
			Data struct {
				SnapshotID string `json:"snapshot_id"`
			} `json:"data"`
		}
		if prevResp.StatusCode != http.StatusOK {
			prevResp.Body.Close()
			t.Fatalf("first preview failed: status=%d", prevResp.StatusCode)
		}
		if err := json.NewDecoder(prevResp.Body).Decode(&prevData); err != nil {
			prevResp.Body.Close()
			t.Fatalf("decode first preview: %v", err)
		}
		prevResp.Body.Close()
		if !strings.HasPrefix(prevData.Data.SnapshotID, "snapshot_") || !domain.IsValidUUIDv7(strings.TrimPrefix(prevData.Data.SnapshotID, "snapshot_")) {
			t.Fatal("preview must return a legal persistent snapshot identity")
		}

		pubReq, _ := http.NewRequest(http.MethodPost, harness.Server.URL+"/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target": "mihomo", "snapshot_id": %q}`, prevData.Data.SnapshotID)))
		pubReq.Header.Set("Authorization", authHeader)
		pubReq.Header.Set("Content-Type", "application/json")
		pubResp, err := http.DefaultClient.Do(pubReq)
		if err != nil {
			t.Fatal(err)
		}
		var pubData struct {
			Data struct {
				Publication struct {
					ID string `json:"id"`
				} `json:"publication"`
				RawToken string `json:"raw_token"`
			} `json:"data"`
		}
		if pubResp.StatusCode != http.StatusCreated {
			pubResp.Body.Close()
			t.Fatalf("activate snapshot failed: status=%d", pubResp.StatusCode)
		}
		if err := json.NewDecoder(pubResp.Body).Decode(&pubData); err != nil {
			pubResp.Body.Close()
			t.Fatalf("decode activation: %v", err)
		}
		pubResp.Body.Close()
		pubID := pubData.Data.Publication.ID
		rawToken := pubData.Data.RawToken
		if pubID != prevData.Data.SnapshotID || rawToken == "" {
			t.Fatal("activation must retain the preview identity and return an export token")
		}

		// Fetch original published bytes
		exportReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/publish/v1/%s?token=%s", harness.Server.URL, pubID, rawToken), nil)
		exportResp, err := http.DefaultClient.Do(exportReq)
		if err != nil {
			t.Fatal("initial frozen export HTTP request failed")
		}
		origBytes, err := io.ReadAll(exportResp.Body)
		exportResp.Body.Close()
		if err != nil || exportResp.StatusCode != http.StatusOK || len(origBytes) == 0 || !strings.Contains(string(origBytes), "Node A Only") {
			t.Fatalf("initial frozen export must be 200 and contain its member: status=%d err=%v", exportResp.StatusCode, err)
		}

		// Helper to toggle sub enabled state with proper If-Match
		toggleSub := func(sID string, enabled bool) {
			getReq, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/subscriptions/"+sID, nil)
			getReq.Header.Set("Authorization", authHeader)
			getResp, err := http.DefaultClient.Do(getReq)
			if err != nil {
				t.Fatal(err)
			}
			var getView struct {
				Data struct {
					Revision string `json:"revision"`
				} `json:"data"`
			}
			if getResp.StatusCode != http.StatusOK {
				getResp.Body.Close()
				t.Fatalf("get subscription before toggle: status=%d", getResp.StatusCode)
			}
			if err := json.NewDecoder(getResp.Body).Decode(&getView); err != nil {
				getResp.Body.Close()
				t.Fatalf("decode subscription revision: %v", err)
			}
			getResp.Body.Close()
			if getView.Data.Revision == "" {
				t.Fatal("toggle requires the persisted subscription revision")
			}

			patchBody := fmt.Sprintf(`{"enabled": %t}`, enabled)
			r, _ := http.NewRequest(http.MethodPatch, harness.Server.URL+"/api/v1/subscriptions/"+sID, strings.NewReader(patchBody))
			r.Header.Set("Authorization", authHeader)
			r.Header.Set("If-Match", getView.Data.Revision)
			r.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != http.StatusOK {
				t.Fatalf("failed to toggle sub %s to %t, got status %d", sID, enabled, res.StatusCode)
			}
			res.Body.Close()
		}

		// 3. Disable all subscriptions (subA, subD) and remove orphan node to test zero-node condition
		if _, err := harness.DB.ExecContext(ctx, "DELETE FROM nodes WHERE logical_id = ?", nodeOrphan); err != nil {
			t.Fatalf("remove synthetic orphan for zero inventory: %v", err)
		}
		toggleSub(subA, false)
		toggleSub(subD, false)

		// 4. Verify Scope E = 0 (even though all 9 nodes exist in ledger)
		nodesReq, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/nodes", nil)
		nodesReq.Header.Set("Authorization", authHeader)
		nodesResp, err := http.DefaultClient.Do(nodesReq)
		if err != nil {
			t.Fatal("zero-inventory request failed")
		}
		if nodesResp.StatusCode != http.StatusOK {
			nodesResp.Body.Close()
			t.Fatalf("zero-inventory request failed: status=%d", nodesResp.StatusCode)
		}
		var nodesBody struct {
			Data struct {
				Total int                  `json:"total"`
				Items []inventory.NodeView `json:"items"`
			} `json:"data"`
		}
		if err := json.NewDecoder(nodesResp.Body).Decode(&nodesBody); err != nil {
			nodesResp.Body.Close()
			t.Fatalf("decode zero inventory: %v", err)
		}
		nodesResp.Body.Close()
		if nodesBody.Data.Total != 0 || len(nodesBody.Data.Items) != 0 {
			t.Fatalf("expected 0 nodes in Scope E when all subs disabled, got %d", nodesBody.Data.Total)
		}

		// 5. Verify probes pool = 0
		poolReq, _ := http.NewRequest(http.MethodGet, harness.Server.URL+"/api/v1/probes/pool", nil)
		poolReq.Header.Set("Authorization", authHeader)
		poolResp, err := http.DefaultClient.Do(poolReq)
		if err != nil {
			t.Fatal("zero-pool request failed")
		}
		if poolResp.StatusCode != http.StatusOK {
			poolResp.Body.Close()
			t.Fatalf("zero-pool request failed: status=%d", poolResp.StatusCode)
		}
		var poolBody struct {
			Data domain.ProbePoolStatus `json:"data"`
		}
		if err := json.NewDecoder(poolResp.Body).Decode(&poolBody); err != nil {
			poolResp.Body.Close()
			t.Fatalf("decode zero pool: %v", err)
		}
		poolResp.Body.Close()
		if poolBody.Data.InventoryTotal != 0 || poolBody.Data.CandidateTotal != 0 || poolBody.Data.TotalCount != 0 {
			t.Fatalf("expected 0 pool counts when all subs disabled, got inv=%d cand=%d total=%d",
				poolBody.Data.InventoryTotal, poolBody.Data.CandidateTotal, poolBody.Data.TotalCount)
		}

		// 6. With the global empty fallback PASS default, preview preserves the empty inventory
		// and emits PASS rather than adding fallback/orphan nodes.
		prevReqEmpty, _ := http.NewRequest(http.MethodPost, harness.Server.URL+"/api/v1/publications/preview", strings.NewReader(`{"target": "mihomo"}`))
		prevReqEmpty.Header.Set("Authorization", authHeader)
		prevReqEmpty.Header.Set("Content-Type", "application/json")
		prevRespEmpty, err := http.DefaultClient.Do(prevReqEmpty)
		if err != nil {
			t.Fatal(err)
		}
		previewBytes, err := io.ReadAll(prevRespEmpty.Body)
		prevRespEmpty.Body.Close()
		if err != nil {
			t.Fatal("read empty PASS preview failed")
		}
		if prevRespEmpty.StatusCode != http.StatusOK {
			t.Fatalf("empty inventory PASS preview failed: status=%d", prevRespEmpty.StatusCode)
		}
		var previewBody struct {
			Data struct {
				Content string `json:"content"`
			} `json:"data"`
		}
		if err := json.Unmarshal(previewBytes, &previewBody); err != nil {
			t.Fatalf("decode empty PASS preview: %v", err)
		}
		if !strings.Contains(previewBody.Data.Content, "proxies: []") {
			t.Error("preview did not preserve empty proxy inventory")
		}
		if !strings.Contains(previewBody.Data.Content, "empty-fallback: PASS") || !strings.Contains(previewBody.Data.Content, "- PASS") {
			t.Error("preview did not emit the authorized global empty PASS group")
		}
		if !strings.Contains(previewBody.Data.Content, "- MATCH,TEST-GROUP") {
			t.Error("preview did not preserve the MATCH route after PASS")
		}
		if strings.Contains(previewBody.Data.Content, nodeA) || strings.Contains(previewBody.Data.Content, nodeOrphan) {
			t.Error("preview unexpectedly contains disabled or orphan nodes")
		}

		// 7. Explicitly disable global empty-group PASS and verify strict preview rejection.
		// The harness router and publication service both use this same database.
		filterRepo := sqlite.NewNodeFilterRepository(harness.DB)
		globalFilter, err := filterRepo.GetGlobalFilter(ctx)
		if err != nil {
			t.Fatalf("get global node filter before strict preview: %v", err)
		}
		strictEmptyPass := false
		globalFilter.EmptyFallbackPass = &strictEmptyPass
		if err := filterRepo.SetGlobalFilter(ctx, globalFilter); err != nil {
			t.Fatalf("disable global empty-group PASS: %v", err)
		}
		strictReq, err := http.NewRequest(http.MethodPost, harness.Server.URL+"/api/v1/publications/preview", strings.NewReader(`{"target": "mihomo"}`))
		if err != nil {
			t.Fatalf("create strict preview request: %v", err)
		}
		strictReq.Header.Set("Authorization", authHeader)
		strictReq.Header.Set("Content-Type", "application/json")
		strictResp, err := http.DefaultClient.Do(strictReq)
		if err != nil {
			t.Fatalf("execute strict preview request: %v", err)
		}
		strictBytes, err := io.ReadAll(strictResp.Body)
		strictResp.Body.Close()
		if err != nil {
			t.Fatalf("read strict preview response: %v", err)
		}
		if strictResp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 for filter exhaustion with global PASS disabled, got %d", strictResp.StatusCode)
		}
		var strictBody struct {
			Code        string `json:"code"`
			Diagnostics []struct {
				Code string `json:"code"`
			} `json:"diagnostics"`
		}
		if err := json.Unmarshal(strictBytes, &strictBody); err != nil {
			t.Fatalf("decode strict preview error: %v", err)
		}
		foundFilteredEmpty := false
		for _, diagnostic := range strictBody.Diagnostics {
			foundFilteredEmpty = foundFilteredEmpty || diagnostic.Code == "filtered_nodes_empty"
		}
		if strictBody.Code != "publication_preflight_rejected" || !foundFilteredEmpty {
			t.Fatal("strict preview must reject filter exhaustion without inventing nodes or a PASS route")
		}

		// 8. Verify previously published bytes remain strictly immutable
		exportReq2, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/publish/v1/%s?token=%s", harness.Server.URL, pubID, rawToken), nil)
		exportResp2, err := http.DefaultClient.Do(exportReq2)
		if err != nil {
			t.Fatal("second frozen export HTTP request failed")
		}
		afterBytes, err := io.ReadAll(exportResp2.Body)
		exportResp2.Body.Close()
		if err != nil || exportResp2.StatusCode != http.StatusOK {
			t.Fatalf("second frozen export must remain 200: status=%d err=%v", exportResp2.StatusCode, err)
		}
		if string(afterBytes) != string(origBytes) {
			t.Fatal("published bytes changed after disabling subscriptions")
		}

		// Clean up: re-enable subA and subD, and restore default empty fallback pass
		globalFilter, err = filterRepo.GetGlobalFilter(ctx)
		if err != nil {
			t.Fatalf("get global node filter before restoring empty-group PASS: %v", err)
		}
		defaultEmptyPass := true
		globalFilter.EmptyFallbackPass = &defaultEmptyPass
		if err := filterRepo.SetGlobalFilter(ctx, globalFilter); err != nil {
			t.Fatalf("restore global empty-group PASS: %v", err)
		}
		toggleSub(subA, true)
		toggleSub(subD, true)
	})
}
