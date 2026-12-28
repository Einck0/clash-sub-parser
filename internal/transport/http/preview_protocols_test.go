package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/resolver"
)

// previewProtocolContent exercises the current, ephemeral preview endpoint. These
// protocol regression cases intentionally do not create or fetch publications.
func previewProtocolContent(t *testing.T, router http.Handler, target string) (string, []byte) {
	t.Helper()
	body := `{"target":"` + target + `"}`
	jsonRec := previewRequest(router, "/api/v1/publications/preview", body)
	if jsonRec.Code != http.StatusOK {
		t.Fatalf("Mihomo JSON preview returned %d: %s", jsonRec.Code, jsonRec.Body.String())
	}
	var response struct {
		Data struct {
			Content string `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal(jsonRec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode JSON preview: %v", err)
	}
	if response.Data.Content == "" {
		t.Fatal("JSON preview content is empty")
	}
	assertNoSnapshotID(t, jsonRec.Body.Bytes())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview?format=raw", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("Mihomo raw preview returned %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("raw preview Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if rec.Body.String() != response.Data.Content {
		t.Fatalf("raw and JSON preview content differ\nJSON: %q\nraw: %q", response.Data.Content, rec.Body.String())
	}
	return rec.Body.String(), jsonRec.Body.Bytes()
}

func TestMihomoRawPreviewPreservesHysteria2KernelFields(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	ctx := context.Background()
	nodeID := domain.ComputeNodeLogicalID(domain.ProtocolHysteria2, "hy2.gateway.example.com", 443, nil)
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{{
		LogicalID: nodeID, Protocol: domain.ProtocolHysteria2, DisplayName: "Hy2-Direct",
		Server: "hy2.gateway.example.com", Port: 443,
		Credentials: domain.InboundProtocolCredential{Password: "hy2-strong-password-456", Transport: map[string]string{
			"sni": "hy2.gateway.example.com", "skip_cert_verify": "true", "up": "100 Mbps", "down": "500 Mbps",
		}},
		Active: true, UpdatedAt: domain.NowUTC(),
	}}); err != nil {
		t.Fatalf("insert Hysteria2 node: %v", err)
	}
	attachTestNodeToEnabledSub(t, db, nodeID)

	revID, err := domain.NewUUIDv7()
	if err != nil {
		t.Fatal(err)
	}
	revRepo := sqlite.NewRevisionRepository(db)
	if err := revRepo.Create(ctx, &domain.ConfigurationRevision{ID: revID, ContentDigest: "sha256:hy2-preview", State: domain.RevisionStateDraft, CreatedAt: domain.NowUTC()}); err != nil {
		t.Fatal(err)
	}
	if err := revRepo.SetActive(ctx, revID); err != nil {
		t.Fatal(err)
	}
	policyRepo := sqlite.NewPolicyRepository(db)
	groupID, err := domain.NewUUIDv7()
	if err != nil {
		t.Fatal(err)
	}
	if err := policyRepo.CreateGroup(ctx, &domain.NodeGroup{ID: groupID, Name: "HY2-GROUP", GroupType: domain.GroupTypeSelect}); err != nil {
		t.Fatal(err)
	}
	edgeID, err := domain.NewUUIDv7()
	if err != nil {
		t.Fatal(err)
	}
	if err := policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{{ID: edgeID, ParentGroupID: groupID, NodeLogicalID: &nodeID, Position: 0}}); err != nil {
		t.Fatal(err)
	}
	ruleID, err := domain.NewUUIDv7()
	if err != nil {
		t.Fatal(err)
	}
	if err := policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{ID: ruleID, RevisionID: revID, TargetGroupID: groupID, Expression: "MATCH", Position: 0, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	content, body := previewProtocolContent(t, router, "mihomo")
	for _, expected := range []string{"type: hysteria2", "server: hy2.gateway.example.com", "password: hy2-strong-password-456", "sni: hy2.gateway.example.com", "up: 100 Mbps", "down: 500 Mbps"} {
		if !strings.Contains(content, expected) {
			t.Errorf("raw preview missing %q:\n%s", expected, content)
		}
	}
	assertNoSnapshotID(t, body)

	if bin := findMihomoBinaryForPreview(); bin != "" {
		tmpDir := t.TempDir()
		configPath := filepath.Join(tmpDir, "config.yaml")
		if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write preview config: %v", err)
		}
		output, err := exec.Command(bin, "-t", "-d", tmpDir, "-f", configPath).CombinedOutput()
		if err != nil {
			t.Fatalf("official mihomo -t rejected raw preview: %v\n%s", err, output)
		}
	}
	assertNoFrozenPublicationTable(t, db)
}

func TestFourTargetPreviewWireGuardTUICInclusionAndQXExclusion(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	ctx := context.Background()
	protocols := []struct {
		protocol domain.Protocol
		name     string
		server   string
		port     int
		cred     domain.InboundProtocolCredential
	}{
		{domain.ProtocolWireGuard, "WG-Core-01", "198.51.100.70", 51820, domain.InboundProtocolCredential{
			PrivateKey: "cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXByaXZhdGUta2V5", PublicKey: "cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXB1YmxpYy1rZXk=",
			PreSharedKey: "cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXBzaw==", LocalAddress: []string{"10.0.0.2/32", "fd00::2/128"},
			Reserved: []uint8{1, 2, 3}, MTU: 1400, DNS: []string{"1.1.1.1"},
		}},
		{domain.ProtocolTUIC, "TUIC-Core-01", "198.51.100.71", 8443, domain.InboundProtocolCredential{
			UUID: "22222222-3333-4444-5555-666666666666", Password: "tuic-top-secret-password-999",
			CongestionControl: "bbr", UDPRelayMode: "native", ALPN: []string{"h3"}, SNI: "tuic.example.com",
		}},
		{domain.ProtocolSS, "SS-Core-01", "198.51.100.72", 8388, domain.InboundProtocolCredential{Method: "aes-256-gcm", Password: "ss-top-secret-password-888"}},
	}
	nodes := make([]domain.Node, 0, len(protocols))
	ids := make([]string, 0, len(protocols))
	for _, tc := range protocols {
		id := domain.ComputeNodeLogicalID(tc.protocol, tc.server, tc.port, nil)
		ids = append(ids, id)
		nodes = append(nodes, domain.Node{LogicalID: id, Protocol: tc.protocol, DisplayName: tc.name, Server: tc.server, Port: tc.port, Credentials: tc.cred, Active: true, UpdatedAt: domain.NowUTC()})
	}
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, nodes); err != nil {
		t.Fatalf("insert protocol nodes: %v", err)
	}
	attachTestNodeToEnabledSub(t, db, ids...)

	revID := domain.MustNewUUIDv7()
	revRepo := sqlite.NewRevisionRepository(db)
	if err := revRepo.Create(ctx, &domain.ConfigurationRevision{ID: revID, ContentDigest: "sha256:wg-tuic-preview", State: domain.RevisionStateActive, CreatedAt: domain.NowUTC()}); err != nil {
		t.Fatal(err)
	}
	policyRepo := sqlite.NewPolicyRepository(db)
	groupID := domain.MustNewUUIDv7()
	if err := policyRepo.CreateGroup(ctx, &domain.NodeGroup{ID: groupID, Name: "ProxySelect", GroupType: domain.GroupTypeSelect}); err != nil {
		t.Fatal(err)
	}
	edges := make([]domain.GroupEdge, 0, len(ids))
	for i := range ids {
		nodeID := ids[i]
		edges = append(edges, domain.GroupEdge{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &nodeID, Position: i})
	}
	if err := policyRepo.SetEdgesForGroup(ctx, groupID, edges); err != nil {
		t.Fatal(err)
	}
	if err := policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{ID: domain.MustNewUUIDv7(), RevisionID: revID, TargetGroupID: groupID, Expression: "MATCH", Position: 0, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{"mihomo", "singbox", "surge"} {
		content, body := previewProtocolContent(t, router, target)
		for _, expected := range []string{"cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXByaXZhdGUta2V5", "cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXB1YmxpYy1rZXk=", "22222222-3333-4444-5555-666666666666", "tuic-top-secret-password-999", "ss-top-secret-password-888"} {
			if !strings.Contains(content, expected) {
				t.Errorf("%s raw preview missing supported protocol value %q:\n%s", target, expected, content)
			}
		}
		assertNoSnapshotID(t, body)
	}
	qxJSON := previewRequest(router, "/api/v1/publications/preview", `{"target":"qx"}`)
	if qxJSON.Code != http.StatusOK {
		t.Fatalf("QX JSON preview returned %d: %s", qxJSON.Code, qxJSON.Body.String())
	}
	var qxResponse struct {
		Data struct {
			Manifest struct {
				NodeCount     int `json:"node_count"`
				ExcludedCount int `json:"excluded_count"`
			} `json:"manifest"`
		} `json:"data"`
	}
	if err := json.Unmarshal(qxJSON.Body.Bytes(), &qxResponse); err != nil {
		t.Fatal(err)
	}
	if qxResponse.Data.Manifest.NodeCount != 1 || qxResponse.Data.Manifest.ExcludedCount != 2 {
		t.Fatalf("QX manifest node/exclusion counts = %d/%d, want 1/2", qxResponse.Data.Manifest.NodeCount, qxResponse.Data.Manifest.ExcludedCount)
	}
	qxRaw := previewRequest(router, "/api/v1/publications/preview?format=raw", `{"target":"qx"}`)
	if qxRaw.Code != http.StatusOK || !strings.Contains(qxRaw.Body.String(), "SS-Core-01") || strings.Contains(qxRaw.Body.String(), "cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXByaXZhdGUta2V5") || strings.Contains(qxRaw.Body.String(), "tuic-top-secret-password-999") {
		t.Fatalf("QX raw preview did not retain supported SS while excluding WG/TUIC: %d %s", qxRaw.Code, qxRaw.Body.String())
	}
	assertNoSnapshotID(t, qxJSON.Body.Bytes())
	assertNoFrozenPublicationTable(t, db)
}

func TestMihomoPreviewProtocolDifferencesHTTPsocksAnyTLS(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	ctx := context.Background()
	httpID := domain.ComputeNodeLogicalID(domain.ProtocolHTTP, "http.proxy.example.com", 8080, nil)
	socksID := domain.ComputeNodeLogicalID(domain.ProtocolSocks5, "socks.proxy.example.com", 1080, nil)
	anytlsID := domain.ComputeNodeLogicalID(domain.ProtocolAnyTLS, "anytls.proxy.example.com", 443, nil)
	vmessID := domain.ComputeNodeLogicalID(domain.ProtocolVMess, "vmess.proxy.example.com", 443, nil)
	nodes := []domain.Node{
		{LogicalID: httpID, Protocol: domain.ProtocolHTTP, DisplayName: "HTTP-Node", Server: "http.proxy.example.com", Port: 8080, Credentials: domain.InboundProtocolCredential{Username: "user-http", Password: "pass-http-secret", Transport: map[string]string{"tls": "true", "sni": "http.proxy.example.com", "skip_cert_verify": "true", "headers": `{"X-Custom-Header":"custom-val"}`}}, Active: true, UpdatedAt: domain.NowUTC()},
		{LogicalID: socksID, Protocol: domain.ProtocolSocks5, DisplayName: "SOCKS5-Node", Server: "socks.proxy.example.com", Port: 1080, Credentials: domain.InboundProtocolCredential{Username: "user-socks", Password: "pass-socks-secret", Transport: map[string]string{"udp": "true", "tls": "true", "sni": "socks.proxy.example.com", "skip_cert_verify": "true"}}, Active: true, UpdatedAt: domain.NowUTC()},
		{LogicalID: anytlsID, Protocol: domain.ProtocolAnyTLS, DisplayName: "AnyTLS-Node", Server: "anytls.proxy.example.com", Port: 443, Credentials: domain.InboundProtocolCredential{Password: "pass-anytls-secret", Transport: map[string]string{"sni": "anytls.proxy.example.com", "alpn": "h2,http/1.1", "fp": "chrome", "skip_cert_verify": "true", "udp": "true", "idle-session-check-interval": "30", "idle-session-timeout": "60", "min-idle-session": "1"}}, Active: true, UpdatedAt: domain.NowUTC()},
		{LogicalID: vmessID, Protocol: domain.ProtocolVMess, DisplayName: "VMess-Node", Server: "vmess.proxy.example.com", Port: 443, Credentials: domain.InboundProtocolCredential{UUID: "11111111-1111-1111-1111-111111111111", Method: "auto", Transport: map[string]string{"network": "ws", "tls": "true", "sni": "vmess.proxy.example.com", "path": "/vmess-ws", "host": "vmess.proxy.example.com"}}, Active: true, UpdatedAt: domain.NowUTC()},
	}
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, nodes); err != nil {
		t.Fatal(err)
	}
	attachTestNodeToEnabledSub(t, db, httpID, socksID, anytlsID, vmessID)
	revID := domain.MustNewUUIDv7()
	revRepo := sqlite.NewRevisionRepository(db)
	if err := revRepo.Create(ctx, &domain.ConfigurationRevision{ID: revID, ContentDigest: "sha256:mixed-protocols-rev-digest", State: domain.RevisionStateActive, CreatedAt: domain.NowUTC()}); err != nil {
		t.Fatal(err)
	}
	policyRepo := sqlite.NewPolicyRepository(db)
	groupID := domain.MustNewUUIDv7()
	if err := policyRepo.CreateGroup(ctx, &domain.NodeGroup{ID: groupID, Name: "ALL-NODES", GroupType: domain.GroupTypeSelect}); err != nil {
		t.Fatal(err)
	}
	edges := []domain.GroupEdge{
		{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &httpID, Position: 0},
		{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &socksID, Position: 1},
		{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &anytlsID, Position: 2},
		{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &vmessID, Position: 3},
	}
	if err := policyRepo.SetEdgesForGroup(ctx, groupID, edges); err != nil {
		t.Fatal(err)
	}
	if err := policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{ID: domain.MustNewUUIDv7(), RevisionID: revID, TargetGroupID: groupID, Expression: "MATCH", Position: 0, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	mihomo, _ := previewProtocolContent(t, router, "mihomo")
	for _, want := range []string{"type: http", "username: user-http", "password: pass-http-secret", "X-Custom-Header: custom-val", "type: socks5", "username: user-socks", "password: pass-socks-secret", "type: anytls", "pass-anytls-secret", "idle-session-check-interval: 30", "idle-session-timeout: 60", "min-idle-session: 1", "type: vmess"} {
		if !strings.Contains(mihomo, want) {
			t.Errorf("Mihomo raw preview missing %q:\n%s", want, mihomo)
		}
	}
	for _, target := range []string{"singbox", "surge", "qx"} {
		jsonRec := previewRequest(router, "/api/v1/publications/preview", `{"target":"`+target+`"}`)
		if jsonRec.Code != http.StatusOK {
			t.Fatalf("%s JSON preview returned %d: %s", target, jsonRec.Code, jsonRec.Body.String())
		}
		var response struct {
			Data struct {
				Content  string                     `json:"content"`
				Manifest domain.PublicationManifest `json:"manifest"`
			} `json:"data"`
		}
		if err := json.Unmarshal(jsonRec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Data.Manifest.NodeCount != 1 || response.Data.Manifest.ExcludedCount != 3 || len(response.Data.Manifest.Included) != 1 || response.Data.Manifest.Included[0].NodeID != vmessID {
			t.Errorf("%s JSON manifest did not preserve protocol exclusions: %+v", target, response.Data.Manifest)
		}
		wantLabels := map[string]string{httpID: "HTTP-Node", socksID: "SOCKS5-Node", anytlsID: "AnyTLS-Node"}
		seenExcluded := make(map[string]bool)
		for _, excluded := range response.Data.Manifest.Excluded {
			seenExcluded[excluded.NodeID] = true
			if excluded.DisplayName != wantLabels[excluded.NodeID] || excluded.Code != "unsupported_target_capability" || excluded.Reason == "" {
				t.Errorf("%s preview reported incorrect exclusion: %+v", target, excluded)
			}
		}
		if len(seenExcluded) != 3 || !seenExcluded[httpID] || !seenExcluded[socksID] || !seenExcluded[anytlsID] {
			t.Errorf("%s preview exclusions missing protocol identities: %+v", target, response.Data.Manifest.Excluded)
		}
		if !strings.Contains(response.Data.Content, "VMess-Node") {
			t.Errorf("%s content omitted compatible VMess node", target)
		}
		for _, secret := range []string{"pass-http-secret", "pass-socks-secret", "pass-anytls-secret"} {
			if strings.Contains(response.Data.Content, secret) {
				t.Errorf("%s content leaked excluded credential %q", target, secret)
			}
		}
		raw := previewRequest(router, "/api/v1/publications/preview?format=raw", `{"target":"`+target+`"}`)
		for _, secret := range []string{"pass-http-secret", "pass-socks-secret", "pass-anytls-secret"} {
			if strings.Contains(raw.Body.String(), secret) {
				t.Errorf("%s raw preview leaked excluded credential %q", target, secret)
			}
		}
		assertNoSnapshotID(t, jsonRec.Body.Bytes())
	}
	assertNoFrozenPublicationTable(t, db)
}

func TestPreviewOptInPrunesEmptyOptionalGroupWithoutSnapshot(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db, publication.WithNodeFilterRepository(sqlite.NewNodeFilterRepository(db)))
	ctx := context.Background()
	nodeID := domain.ComputeNodeLogicalID(domain.ProtocolSS, "ss.example.com", 8388, nil)
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, Protocol: domain.ProtocolSS, DisplayName: "SS-Node-1", Server: "ss.example.com", Port: 8388, Credentials: domain.InboundProtocolCredential{Method: "aes-256-gcm", Password: "ss-password-123"}, Active: true, UpdatedAt: domain.NowUTC()}}); err != nil {
		t.Fatal(err)
	}
	attachTestNodeToEnabledSub(t, db, nodeID)
	revID := domain.MustNewUUIDv7()
	if err := sqlite.NewRevisionRepository(db).Create(ctx, &domain.ConfigurationRevision{ID: revID, ContentDigest: "sha256:warp-prune-test", State: domain.RevisionStateActive, CreatedAt: domain.NowUTC()}); err != nil {
		t.Fatal(err)
	}
	policyRepo := sqlite.NewPolicyRepository(db)
	warpGroupID := domain.MustNewUUIDv7()
	if err := policyRepo.CreateGroup(ctx, &domain.NodeGroup{ID: warpGroupID, Name: "WARP", GroupType: domain.GroupTypeURLTest}); err != nil {
		t.Fatal(err)
	}
	parentGroupID := domain.MustNewUUIDv7()
	if err := policyRepo.CreateGroup(ctx, &domain.NodeGroup{ID: parentGroupID, Name: "选择节点", GroupType: domain.GroupTypeSelect}); err != nil {
		t.Fatal(err)
	}
	if err := policyRepo.SetEdgesForGroup(ctx, parentGroupID, []domain.GroupEdge{{ID: "e1", ParentGroupID: parentGroupID, NodeLogicalID: &nodeID, Position: 0}, {ID: "e2", ParentGroupID: parentGroupID, ChildGroupID: &warpGroupID, Position: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{ID: domain.MustNewUUIDv7(), RevisionID: revID, TargetGroupID: parentGroupID, Expression: "MATCH", Position: 0, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	emptyPass := false
	if err := sqlite.NewNodeFilterRepository(db).SetGlobalFilter(ctx, &domain.GlobalNodeFilter{EmptyFallbackPass: &emptyPass}); err != nil {
		t.Fatal(err)
	}
	var initialGroupCount, initialEdgeCount, initialRuleCount int
	if err := db.QueryRow("SELECT count(*) FROM node_groups").Scan(&initialGroupCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM group_edges").Scan(&initialEdgeCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM policy_rules").Scan(&initialRuleCount); err != nil {
		t.Fatal(err)
	}

	plain := previewRequest(router, "/api/v1/publications/preview", `{"target":"mihomo"}`)
	if plain.Code != http.StatusUnprocessableEntity || !strings.Contains(plain.Body.String(), "required_nonempty") {
		t.Fatalf("preview without pruning = %d %s, want required_nonempty", plain.Code, plain.Body.String())
	}
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/v1/publications/preflight", `{"target":"mihomo","prune_unavailable_optional_groups":true}`},
		{"/api/v1/publications/preflight?target=mihomo&prune_unavailable_optional_groups=true", ""},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		if tc.body == "" {
			req = httptest.NewRequest(http.MethodGet, tc.path, nil)
		} else {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("pruned preflight returned %d: %s", rec.Code, rec.Body.String())
		}
		var response struct {
			Data struct {
				Allowed bool `json:"allowed"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || !response.Data.Allowed {
			t.Fatalf("pruned preflight not allowed: %+v err=%v", response.Data, err)
		}
	}
	jsonPreview := previewRequest(router, "/api/v1/publications/preview", `{"target":"mihomo","prune_unavailable_optional_groups":true}`)
	if jsonPreview.Code != http.StatusOK {
		t.Fatalf("opt-in JSON preview returned %d: %s", jsonPreview.Code, jsonPreview.Body.String())
	}
	var response struct {
		Data struct {
			Content     string                `json:"content"`
			Diagnostics []resolver.Diagnostic `json:"diagnostics"`
		} `json:"data"`
	}
	if err := json.Unmarshal(jsonPreview.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(response.Data.Content, "name: WARP") || strings.Contains(response.Data.Content, "- WARP") {
		t.Fatalf("pruned WARP group remains in preview:\n%s", response.Data.Content)
	}
	foundDiagnostic := false
	for _, diagnostic := range response.Data.Diagnostics {
		if diagnostic.Code == "optional_group_pruned" && diagnostic.Target == warpGroupID {
			foundDiagnostic = true
			if diagnostic.Severity != resolver.DiagnosticSeverityWarning || diagnostic.Reason != "disabled-source" || !strings.Contains(diagnostic.Message, "暂不可用，本次备选移除，用户设置保留") {
				t.Errorf("prune diagnostic lost safe guidance/severity/reason: %+v", diagnostic)
			}
			if strings.Contains(diagnostic.Message, "WARP") || strings.Contains(diagnostic.Message, "选择节点") {
				t.Error("prune diagnostic exposed private group names")
			}
		}
	}
	if !foundDiagnostic {
		t.Fatalf("missing optional_group_pruned diagnostic for %s: %+v", warpGroupID, response.Data.Diagnostics)
	}
	assertNoSnapshotID(t, jsonPreview.Body.Bytes())
	rawPreview := previewRequest(router, "/api/v1/publications/preview?format=raw", `{"target":"mihomo","prune_unavailable_optional_groups":true}`)
	if rawPreview.Code != http.StatusOK || strings.Contains(rawPreview.Body.String(), "WARP") || !strings.Contains(rawPreview.Body.String(), "ss.example.com") {
		t.Fatalf("opt-in raw preview did not prune optional group: %d %s", rawPreview.Code, rawPreview.Body.String())
	}
	assertNoFrozenPublicationTable(t, db)
	var finalGroupCount, finalEdgeCount, finalRuleCount int
	if err := db.QueryRow("SELECT count(*) FROM node_groups").Scan(&finalGroupCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM group_edges").Scan(&finalEdgeCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM policy_rules").Scan(&finalRuleCount); err != nil {
		t.Fatal(err)
	}
	if finalGroupCount != initialGroupCount || finalEdgeCount != initialEdgeCount || finalRuleCount != initialRuleCount {
		t.Fatalf("preview mutated policy rows: groups %d->%d, edges %d->%d, rules %d->%d", initialGroupCount, finalGroupCount, initialEdgeCount, finalEdgeCount, initialRuleCount, finalRuleCount)
	}
}

func findMihomoBinaryForPreview() string {
	if bin := os.Getenv("MIHOMO_BIN"); bin != "" {
		if _, err := os.Stat(bin); err == nil {
			return bin
		}
	}
	if path, err := exec.LookPath("mihomo"); err == nil {
		return path
	}
	return ""
}
