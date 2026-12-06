package publication_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
	"gopkg.in/yaml.v3"
)

// mockPublicationRepo implements domain.PublicationRepository in-memory for testing.
type mockPublicationRepo struct {
	mu           sync.RWMutex
	publications map[string]*domain.Publication
	tokenMap     map[string]*domain.Publication
}

func newMockPublicationRepo() *mockPublicationRepo {
	return &mockPublicationRepo{
		publications: make(map[string]*domain.Publication),
		tokenMap:     make(map[string]*domain.Publication),
	}
}

func (m *mockPublicationRepo) GetByID(ctx context.Context, id string) (*domain.Publication, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	pub, ok := m.publications[id]
	if !ok {
		return nil, domain.NewNotFoundError("publication_not_found", "publication not found")
	}
	cp := *pub
	cp.Content = append([]byte(nil), pub.Content...)
	return &cp, nil
}

func (m *mockPublicationRepo) GetByTokenHash(ctx context.Context, tokenHash string) (*domain.Publication, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	pub, ok := m.tokenMap[tokenHash]
	if !ok {
		return nil, domain.NewNotFoundError("publication_not_found", "publication for token hash not found")
	}
	cp := *pub
	cp.Content = append([]byte(nil), pub.Content...)
	return &cp, nil
}

func (m *mockPublicationRepo) Create(ctx context.Context, pub *domain.Publication) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.tokenMap[pub.TokenHash]; exists {
		return domain.NewConflictError("duplicate_token_hash", "token hash already exists")
	}
	cp := *pub
	cp.Content = append([]byte(nil), pub.Content...)
	m.publications[pub.ID] = &cp
	m.tokenMap[pub.TokenHash] = &cp
	return nil
}

func (m *mockPublicationRepo) Revoke(ctx context.Context, id string, revokedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	pub, ok := m.publications[id]
	if !ok {
		return domain.NewNotFoundError("publication_not_found", "publication not found")
	}
	pub.State = domain.PublicationStateRevoked
	pub.RevokedAt = &revokedAt
	return nil
}

func (m *mockPublicationRepo) Activate(ctx context.Context, id, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	pub, ok := m.publications[id]
	if !ok {
		return domain.NewNotFoundError("publication_not_found", "publication not found")
	}
	pub.State = domain.PublicationStateActive
	pub.TokenHash = tokenHash
	m.tokenMap[tokenHash] = pub
	return nil
}

// mockAuditRepo implements domain.AuditRepository in-memory for testing.
type mockAuditRepo struct {
	mu     sync.Mutex
	events []domain.AuditEvent
}

func (m *mockAuditRepo) Record(ctx context.Context, event *domain.AuditEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, *event)
	return nil
}

func (m *mockAuditRepo) List(ctx context.Context, filter domain.AuditFilter) ([]domain.AuditEvent, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.AuditEvent(nil), m.events...), len(m.events), nil
}

// buildSampleSnapshot returns a standard valid snapshot supported across all four compilers.
func buildSampleSnapshot() *resolver.ResolvedPolicySnapshot {
	nodes := []resolver.ResolvedNode{
		{
			LogicalID:   "node-hk-01",
			DisplayName: "Hong Kong 01",
			Protocol:    domain.ProtocolTrojan,
			Server:      "hk.example.com",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{Password: "hk-trojan-secret-password"},
			Active:      true,
			Position:    0,
		},
		{
			LogicalID:   "node-us-01",
			DisplayName: "United States 01",
			Protocol:    domain.ProtocolSS,
			Server:      "us.example.com",
			Port:        8388,
			Credentials: domain.InboundProtocolCredential{Method: "aes-256-gcm", Password: "us-ss-secret-password"},
			Active:      true,
			Position:    1,
		},
	}
	groups := []resolver.ResolvedGroup{
		{
			ID:        "group-select",
			Name:      "ProxySelect",
			GroupType: domain.GroupTypeSelect,
			Members: []resolver.ResolvedGroupMember{
				{Kind: resolver.MemberKindNode, TargetID: "node-hk-01", DisplayName: "Hong Kong 01", Position: 0},
				{Kind: resolver.MemberKindNode, TargetID: "node-us-01", DisplayName: "United States 01", Position: 1},
			},
			NodeLogicalIDs:    []string{"node-hk-01", "node-us-01"},
			AllNodeLogicalIDs: []string{"node-hk-01", "node-us-01"},
			Position:          0,
		},
	}
	rules := []resolver.ResolvedRule{
		{ID: "rule-1", TargetGroupID: "group-select", TargetGroupName: "ProxySelect", Expression: "DOMAIN-SUFFIX,google.com", Position: 0},
		{ID: "rule-match", TargetGroupID: "group-select", TargetGroupName: "ProxySelect", Expression: "MATCH", Position: 1, IsTerminal: true},
	}

	raw := "Hong Kong 01|node-hk-01|trojan|United States 01|node-us-01|ss|ProxySelect|select|DOMAIN-SUFFIX,google.com|MATCH"
	sum := sha256.Sum256([]byte(raw))
	snapDigest := hex.EncodeToString(sum[:])

	return &resolver.ResolvedPolicySnapshot{
		InputDigest:    "sha256:input-sample",
		SnapshotDigest: snapDigest,
		Nodes:          nodes,
		NodeLogicalIDs: []string{"node-hk-01", "node-us-01"},
		Groups:         groups,
		Rules:          rules,
		DNS:            resolver.DNSConfig{Enabled: true, Nameservers: []string{"1.1.1.1", "8.8.8.8"}},
		ResolvedAt:     time.Now().UTC(),
	}
}

// buildIncompatibleSnapshot returns a snapshot containing protocols (VLESS) unsupported by Surge/QX.
func buildIncompatibleSnapshot() *resolver.ResolvedPolicySnapshot {
	snap := buildSampleSnapshot()
	snap.Nodes = append(snap.Nodes, resolver.ResolvedNode{
		LogicalID:   "node-vless-01",
		DisplayName: "VLESS 01",
		Protocol:    domain.ProtocolVLESS,
		Server:      "vless.example.com",
		Port:        443,
		Credentials: domain.InboundProtocolCredential{
			UUID:      "b831381d-6324-4d53-ad4f-8cda48b30812",
			Transport: map[string]string{"pbk": "secret-reality-pbk", "sid": "01ab"},
		},
		Active:   true,
		Position: 2,
	})
	snap.NodeLogicalIDs = append(snap.NodeLogicalIDs, "node-vless-01")
	return snap
}

func setupSampleNodeSource() *mockNodeRepo {
	nodeRepo := newMockNodeRepo()
	now := time.Now().UTC()

	nodes := []domain.Node{
		{
			LogicalID:   "node-hk-01",
			Protocol:    domain.ProtocolTrojan,
			DisplayName: "Hong Kong 01",
			Server:      "hk.example.com",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{Password: "hk-trojan-secret-password"},
			Active:      true,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			LogicalID:   "node-us-01",
			Protocol:    domain.ProtocolSS,
			DisplayName: "United States 01",
			Server:      "us.example.com",
			Port:        8388,
			Credentials: domain.InboundProtocolCredential{Method: "aes-256-gcm", Password: "us-ss-secret-password"},
			Active:      true,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			LogicalID:   "node-hy2-01",
			Protocol:    domain.ProtocolHysteria2,
			DisplayName: "Hysteria 01",
			Server:      "hy2.example.com",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{Password: "hy2-secret-password"},
			Active:      true,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
	_ = nodeRepo.UpsertBatch(context.Background(), nodes)
	return nodeRepo
}

func setupService() (*publication.Service, *mockPublicationRepo, *mockAuditRepo) {
	pubRepo := newMockPublicationRepo()
	auditRepo := &mockAuditRepo{}
	nodeRepo := setupSampleNodeSource()
	svc := publication.NewService(
		pubRepo,
		auditRepo,
		publication.WithResolver(resolver.New()),
		publication.WithNodeRepository(nodeRepo),
	)
	return svc, pubRepo, auditRepo
}

func TestPublishSuccess(t *testing.T) {
	svc, _, auditRepo := setupService()
	ctx := context.Background()
	snap := buildSampleSnapshot()

	cmd := publication.PublishCommand{
		Target:    domain.TargetSingBox,
		Snapshot:  snap,
		ActorKind: domain.ActorKindAdmin,
		RequestID: "req-publish-001",
	}

	result, err := svc.Publish(ctx, cmd)
	if err != nil {
		t.Fatalf("unexpected publish error: %v", err)
	}

	if result.Publication.ID == "" {
		t.Fatal("expected non-empty publication ID")
	}
	if result.Publication.Target != domain.TargetSingBox {
		t.Fatalf("expected target singbox, got %s", result.Publication.Target)
	}
	if result.Publication.State != domain.PublicationStateActive {
		t.Fatalf("expected state active, got %s", result.Publication.State)
	}
	projected, _ := compiler.FilterCompatibleSnapshot(snap, domain.TargetSingBox)
	if result.Publication.SnapshotDigest != projected.SnapshotDigest {
		t.Fatalf("expected target projection digest %s, got %s", projected.SnapshotDigest, result.Publication.SnapshotDigest)
	}
	if !strings.HasPrefix(result.RawToken, "pub_") {
		t.Fatalf("expected raw token to start with pub_, got %s", result.RawToken)
	}
	if result.ExportURL != "/publish/v1/"+result.Publication.ID+"?token="+result.RawToken {
		t.Fatalf("unexpected export URL: %s", result.ExportURL)
	}
	if result.ContentType != "application/json" {
		t.Fatalf("expected content type application/json, got %s", result.ContentType)
	}
	if result.Filename != "sing-box.json" {
		t.Fatalf("expected filename sing-box.json, got %s", result.Filename)
	}
	if result.ContentDigest == "" {
		t.Fatal("expected non-empty content digest")
	}
	if len(result.Publication.Content) == 0 {
		t.Fatal("expected plaintext Content persisted in Publication")
	}

	// Verify audit log recorded
	auditRepo.mu.Lock()
	if len(auditRepo.events) != 1 {
		t.Fatalf("expected 1 audit event, got %d", len(auditRepo.events))
	}
	ev := auditRepo.events[0]
	auditRepo.mu.Unlock()

	if ev.Action != "publication.create" {
		t.Fatalf("expected audit action publication.create, got %s", ev.Action)
	}
	if ev.Result != domain.AuditResultSuccess {
		t.Fatalf("expected audit result success, got %s", ev.Result)
	}
	if strings.Contains(ev.RedactedSummary, result.RawToken) {
		t.Fatalf("raw token leaked in audit summary: %s", ev.RedactedSummary)
	}
}

func TestPublishIncompatibleTargetFiltersNodes(t *testing.T) {
	svc, _, _ := setupService()
	ctx := context.Background()

	t.Run("MixedSnapshotPublishesCompatibleNodes", func(t *testing.T) {
		incompatibleSnap := buildIncompatibleSnapshot()

		prevRes, err := svc.Preview(ctx, publication.PreviewQuery{
			Target:   domain.TargetSurge,
			Snapshot: incompatibleSnap,
		})
		if err != nil {
			t.Fatalf("expected mixed snapshot preview to succeed after target filtering, got: %v", err)
		}
		if prevRes.Manifest.NodeCount != 2 {
			t.Fatalf("expected 2 admitted nodes in manifest, got %d", prevRes.Manifest.NodeCount)
		}
		if prevRes.Manifest.ExcludedCount != 1 {
			t.Fatalf("expected 1 excluded node in manifest, got %d", prevRes.Manifest.ExcludedCount)
		}
		if len(prevRes.Manifest.Excluded) != 1 || prevRes.Manifest.Excluded[0].NodeID != "node-vless-01" {
			t.Fatalf("expected node-vless-01 excluded, got %+v", prevRes.Manifest.Excluded)
		}

		cmd := publication.PublishCommand{
			Target:    domain.TargetSurge,
			Snapshot:  incompatibleSnap,
			ActorKind: domain.ActorKindAdmin,
			RequestID: "req-mixed-001",
		}

		pubRes, err := svc.Publish(ctx, cmd)
		if err != nil {
			t.Fatalf("expected mixed snapshot to publish successfully after target filtering, got: %v", err)
		}
		if pubRes.Publication.State != domain.PublicationStateActive {
			t.Fatalf("expected active publication, got %s", pubRes.Publication.State)
		}
		if pubRes.ContentDigest == "" || pubRes.SnapshotDigest == "" {
			t.Fatalf("expected non-empty content and snapshot digests, got content=%q snapshot=%q", pubRes.ContentDigest, pubRes.SnapshotDigest)
		}
		if pubRes.ContentDigest != prevRes.ContentDigest {
			t.Fatalf("expected publication content digest %s to match preview %s", pubRes.ContentDigest, prevRes.ContentDigest)
		}
		contentStr := string(pubRes.Publication.Content)
		if !strings.Contains(contentStr, "hk.example.com") || !strings.Contains(contentStr, "us.example.com") {
			t.Fatalf("expected Surge content to contain compatible nodes, got: %s", contentStr)
		}
		if strings.Contains(contentStr, "vless.example.com") {
			t.Fatalf("expected Surge content to omit incompatible VLESS node, got: %s", contentStr)
		}
	})

	t.Run("AllIncompatibleNodesHardFails", func(t *testing.T) {
		allIncompatSnap := &resolver.ResolvedPolicySnapshot{
			RevisionID:     "rev-all-incompat",
			SnapshotDigest: "sha256:snap-all-incompat",
			Nodes: []resolver.ResolvedNode{
				{
					LogicalID:   "node-vless-only",
					DisplayName: "VLESS Only",
					Protocol:    domain.ProtocolVLESS,
					Server:      "vless.example.com",
					Port:        443,
					Credentials: domain.InboundProtocolCredential{
						UUID: "b831381d-6324-4d53-ad4f-8cda48b30812",
					},
					Active:   true,
					Position: 0,
				},
			},
			NodeLogicalIDs: []string{"node-vless-only"},
			ResolvedAt:     time.Now().UTC(),
		}

		cmd := publication.PublishCommand{
			Target:    domain.TargetSurge,
			Snapshot:  allIncompatSnap,
			ActorKind: domain.ActorKindAdmin,
			RequestID: "req-fail-001",
		}

		_, err := svc.Publish(ctx, cmd)
		if err == nil {
			t.Fatal("expected error for all-incompatible target, got nil")
		}
		var domErr *domain.DomainError
		if !errors.As(err, &domErr) {
			t.Fatalf("expected domain error, got %T: %v", err, err)
		}
		if domErr.Code != "no_compatible_nodes" {
			t.Fatalf("expected code no_compatible_nodes, got %s", domErr.Code)
		}
		if domErr.Category != domain.CategoryValidation {
			t.Fatalf("expected category validation, got %s", domErr.Category)
		}
	})
}

func TestPreviewIncompatibleTargetFiltersNodes(t *testing.T) {
	svc, _, _ := setupService()
	ctx := context.Background()
	incompatibleSnap := buildIncompatibleSnapshot()

	t.Run("RendersCompatibleNodesAndExcludesIncompatible", func(t *testing.T) {
		query := publication.PreviewQuery{
			Target:   domain.TargetSurge,
			Snapshot: incompatibleSnap,
		}

		res, err := svc.Preview(ctx, query)
		if err != nil {
			t.Fatalf("expected automatically filtered preview to succeed, got: %v", err)
		}
		if res.Manifest.NodeCount != 2 {
			t.Fatalf("expected 2 admitted nodes in manifest, got %d", res.Manifest.NodeCount)
		}
		if res.Manifest.ExcludedCount != 1 {
			t.Fatalf("expected 1 excluded node in manifest, got %d", res.Manifest.ExcludedCount)
		}
		if len(res.Manifest.Excluded) != 1 || res.Manifest.Excluded[0].NodeID != "node-vless-01" {
			t.Fatalf("expected node-vless-01 excluded, got %+v", res.Manifest.Excluded)
		}
		contentStr := string(res.Content)
		if !strings.Contains(contentStr, "hk.example.com") || !strings.Contains(contentStr, "us.example.com") {
			t.Fatalf("expected Surge content to contain compatible nodes, got: %s", contentStr)
		}
		if strings.Contains(contentStr, "vless.example.com") {
			t.Fatalf("expected Surge content to omit incompatible VLESS node, got: %s", contentStr)
		}
	})
}

func TestPreviewMihomo_TargetFilteringPreservesGroupFallback(t *testing.T) {
	for _, allowPass := range []bool{false, true} {
		t.Run(fmt.Sprintf("empty_fallback_pass_%t", allowPass), func(t *testing.T) {
			svc, _, _ := setupService()
			snapshot := buildSampleSnapshot()
			badNode := &snapshot.Nodes[1]
			badNode.Credentials.Transport = map[string]string{"skip_cert_verify": "true"}
			snapshot.Groups = append(snapshot.Groups, resolver.ResolvedGroup{
				ID: "group-filtered", Name: "FilteredGroup", GroupType: domain.GroupTypeSelect,
				EmptyFallbackPass: allowPass,
				Members: []resolver.ResolvedGroupMember{{
					Kind: resolver.MemberKindNode, TargetID: badNode.LogicalID, DisplayName: badNode.DisplayName,
				}},
				NodeLogicalIDs: []string{badNode.LogicalID}, AllNodeLogicalIDs: []string{badNode.LogicalID},
			})
			ctx := context.Background()
			preflight, err := svc.Preflight(ctx, publication.PreflightCommand{Target: domain.TargetMihomo, Snapshot: snapshot})
			if err != nil || preflight == nil || preflight.Allowed != allowPass {
				t.Fatalf("unexpected preflight for PASS=%t: result=%+v err=%v", allowPass, preflight, err)
			}
			preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetMihomo, Snapshot: snapshot})
			if !allowPass {
				var topologyErr *publication.CapabilityValidationError
				if !errors.As(err, &topologyErr) || topologyErr.Code != "required_nonempty" {
					t.Fatalf("expected required_nonempty after filtering without PASS, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected PASS fallback to survive target filtering: %v", err)
			}
			if preview.Manifest.NodeCount != 1 || preview.Manifest.ExcludedCount != 1 || len(preview.Manifest.Excluded) != 1 || preview.Manifest.Excluded[0].NodeID != badNode.LogicalID {
				t.Fatalf("unexpected target-filtered manifest: %+v", preview.Manifest)
			}
			var config struct {
				Proxies []struct {
					Name string `yaml:"name"`
				} `yaml:"proxies"`
				Groups []struct {
					Name    string   `yaml:"name"`
					Proxies []string `yaml:"proxies"`
				} `yaml:"proxy-groups"`
			}
			if err := yaml.Unmarshal(preview.Content, &config); err != nil {
				t.Fatalf("decode Mihomo preview: %v", err)
			}
			if len(config.Proxies) != 1 || config.Proxies[0].Name != snapshot.Nodes[0].DisplayName || len(config.Groups) != 2 {
				t.Fatalf("unexpected remaining nodes or groups: %+v", config)
			}
			if len(config.Groups[0].Proxies) != 1 || config.Groups[0].Proxies[0] != snapshot.Nodes[0].DisplayName {
				t.Fatalf("expected original group to retain its compatible member, got %+v", config.Groups[0])
			}
			if config.Groups[1].Name != "FilteredGroup" || len(config.Groups[1].Proxies) != 1 || config.Groups[1].Proxies[0] != "PASS" {
				t.Fatalf("expected filtered group to retain PASS fallback, got %+v", config.Groups[1])
			}
			if len(snapshot.Nodes) != 2 || len(snapshot.Groups[0].Members) != 2 || len(snapshot.Groups[1].Members) != 1 {
				t.Fatal("target projection mutated source nodes or group membership")
			}
		})
	}
}

func TestPublishPreflightBlocksRiskAndDoesNotCreatePublication(t *testing.T) {
	svc, repo, audit := setupService()
	snapshot := buildSampleSnapshot()
	snapshot.RiskPolicyRevision = "0191e4a0-0000-7000-8000-000000000001"
	snapshot.ExcludedNodeIDs = []string{"node-hk-01"}
	snapshot.Diagnostics = []resolver.Diagnostic{{
		Severity: resolver.DiagnosticSeverityWarning,
		Code:     "risk_blocked",
		Message:  "node node-hk-01 was excluded by risk policy",
		Target:   "node-hk-01",
	}}

	_, err := svc.Publish(context.Background(), publication.PublishCommand{
		Target:    domain.TargetSingBox,
		Snapshot:  snapshot,
		ActorKind: domain.ActorKindAdmin,
		RequestID: "req-risk-blocked",
	})
	if err == nil {
		t.Fatal("expected risk preflight to reject publication")
	}
	de, ok := domain.AsDomainError(err)
	if !ok || de.Category != domain.CategoryConflict || de.Code != "publication_preflight_rejected" {
		t.Fatalf("expected publication preflight conflict, got %v", err)
	}
	if len(repo.publications) != 0 {
		t.Fatalf("expected no publication after preflight rejection, got %d", len(repo.publications))
	}
	if len(audit.events) != 1 || audit.events[0].Result != domain.AuditResultFailure {
		t.Fatalf("expected one failed audit event, got %+v", audit.events)
	}
}

func TestPublishPreflightRejectsUnpublishableReview(t *testing.T) {
	svc, repo, _ := setupService()
	snapshot := buildSampleSnapshot()
	snapshot.RiskPolicyRevision = "0191e4a0-0000-7000-8000-000000000001"
	snapshot.ExcludedNodeIDs = []string{"node-us-01"}
	snapshot.Diagnostics = []resolver.Diagnostic{{
		Severity: resolver.DiagnosticSeverityWarning,
		Code:     "risk_review",
		Message:  "node node-us-01 was excluded pending risk review",
		Target:   "node-us-01",
	}}

	_, err := svc.Publish(context.Background(), publication.PublishCommand{
		Target:    domain.TargetSingBox,
		Snapshot:  snapshot,
		ActorKind: domain.ActorKindAdmin,
		RequestID: "req-risk-review",
	})
	if err == nil {
		t.Fatal("expected unpublishable review to reject publication")
	}
	de, ok := domain.AsDomainError(err)
	if !ok || de.Category != domain.CategoryConflict || de.Code != "publication_preflight_rejected" {
		t.Fatalf("expected publication preflight conflict, got %v", err)
	}
	if len(repo.publications) != 0 {
		t.Fatalf("expected no publication after review rejection, got %d", len(repo.publications))
	}
}

func TestServiceRejectsLegacyTargetClashAndUnknownTargets(t *testing.T) {
	svc, _, _ := setupService()
	ctx := context.Background()
	snap := buildSampleSnapshot()

	for _, illegalTarget := range []domain.CompilerTarget{"clash", "unknown", "v2ray"} {
		t.Run("publish_"+string(illegalTarget), func(t *testing.T) {
			_, err := svc.Publish(ctx, publication.PublishCommand{
				Target:    illegalTarget,
				Snapshot:  snap,
				ActorKind: domain.ActorKindAdmin,
				RequestID: "req-illegal-target",
			})
			if err == nil {
				t.Fatalf("expected error for illegal target %s, got nil", illegalTarget)
			}
			de, ok := domain.AsDomainError(err)
			if !ok || de.Code != "unsupported_target" || de.Category != domain.CategoryValidation {
				t.Fatalf("expected unsupported_target validation error for %s, got %#v", illegalTarget, err)
			}
		})

		t.Run("preview_"+string(illegalTarget), func(t *testing.T) {
			_, err := svc.Preview(ctx, publication.PreviewQuery{
				Target:   illegalTarget,
				Snapshot: snap,
			})
			if err == nil {
				t.Fatalf("expected error for illegal target %s, got nil", illegalTarget)
			}
			de, ok := domain.AsDomainError(err)
			if !ok || de.Code != "unsupported_target" || de.Category != domain.CategoryValidation {
				t.Fatalf("expected unsupported_target validation error for %s, got %#v", illegalTarget, err)
			}
		})
	}
}

// mockNodeRepo implements domain.NodeRepository in memory.
type mockNodeRepo struct {
	mu    sync.RWMutex
	nodes map[string]*domain.Node
}

func newMockNodeRepo() *mockNodeRepo {
	return &mockNodeRepo{nodes: make(map[string]*domain.Node)}
}

func (m *mockNodeRepo) GetByLogicalID(ctx context.Context, logicalID string) (*domain.Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.nodes[logicalID]
	if !ok {
		return nil, domain.NewNotFoundError("node_not_found", "node not found")
	}
	cp := *n
	return &cp, nil
}

func (m *mockNodeRepo) List(ctx context.Context, filter domain.NodeFilter) ([]domain.Node, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]domain.Node, 0, len(m.nodes))
	for _, n := range m.nodes {
		if filter.ActiveOnly && !n.Active {
			continue
		}
		res = append(res, *n)
	}
	return res, len(res), nil
}

func (m *mockNodeRepo) ListAll(ctx context.Context, filter domain.NodeFilter) ([]domain.Node, error) {
	nodes, _, err := m.List(ctx, filter)
	return nodes, err
}

func (m *mockNodeRepo) ListReadModel(ctx context.Context, filter domain.NodeFilter) ([]domain.NodeReadModel, int, error) {
	return nil, 0, nil
}

func (m *mockNodeRepo) GetReadModel(ctx context.Context, logicalID string, policyRevisionID string) (*domain.NodeReadModel, error) {
	return nil, nil
}

func (m *mockNodeRepo) UpsertBatch(ctx context.Context, nodes []domain.Node) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range nodes {
		cp := n
		m.nodes[n.LogicalID] = &cp
	}
	return nil
}

func (m *mockNodeRepo) DeactivateNodesNotIn(ctx context.Context, activeLogicalIDs []string) error {
	return nil
}

// mockRevisionRepo implements domain.RevisionRepository in memory.
type mockRevisionRepo struct {
	mu        sync.RWMutex
	revisions map[string]*domain.ConfigurationRevision
	activeID  string
}

func newMockRevisionRepo() *mockRevisionRepo {
	return &mockRevisionRepo{revisions: make(map[string]*domain.ConfigurationRevision)}
}

func (m *mockRevisionRepo) GetByID(ctx context.Context, id string) (*domain.ConfigurationRevision, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.revisions[id]
	if !ok {
		return nil, domain.NewNotFoundError("revision_not_found", "revision not found")
	}
	cp := *r
	return &cp, nil
}

func (m *mockRevisionRepo) GetActive(ctx context.Context) (*domain.ConfigurationRevision, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activeID == "" {
		return nil, domain.NewNotFoundError("active_revision_not_found", "no active revision")
	}
	r, ok := m.revisions[m.activeID]
	if !ok {
		return nil, domain.NewNotFoundError("active_revision_not_found", "no active revision")
	}
	cp := *r
	return &cp, nil
}

func (m *mockRevisionRepo) List(ctx context.Context, filter domain.RevisionFilter) ([]domain.ConfigurationRevision, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]domain.ConfigurationRevision, 0, len(m.revisions))
	for _, r := range m.revisions {
		res = append(res, *r)
	}
	return res, len(res), nil
}

func (m *mockRevisionRepo) Create(ctx context.Context, rev *domain.ConfigurationRevision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *rev
	m.revisions[rev.ID] = &cp
	if rev.State == domain.RevisionStateActive {
		m.activeID = rev.ID
	}
	return nil
}

func (m *mockRevisionRepo) CreateActive(ctx context.Context, rev *domain.ConfigurationRevision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, other := range m.revisions {
		if other.State == domain.RevisionStateActive {
			other.State = domain.RevisionStateArchived
		}
	}
	cp := *rev
	cp.State = domain.RevisionStateActive
	m.revisions[rev.ID] = &cp
	m.activeID = rev.ID
	return nil
}

func (m *mockRevisionRepo) SetActive(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.revisions[id]
	if !ok {
		return domain.NewNotFoundError("revision_not_found", "revision not found")
	}
	for _, other := range m.revisions {
		if other.State == domain.RevisionStateActive {
			other.State = domain.RevisionStateArchived
		}
	}
	r.State = domain.RevisionStateActive
	m.activeID = id
	return nil
}

// mockPolicyRepo implements domain.PolicyRepository in memory.
type mockPolicyRepo struct {
	listErr            error
	mu                 sync.RWMutex
	groups             map[string]*domain.NodeGroup
	edges              map[string][]domain.GroupEdge
	policyRules        map[string][]domain.PolicyRule
	policyRuleVersions map[string]int64
	admissionRules     map[string][]domain.AdmissionRule
	categories         map[string]domain.RuleCategory
	categoryVersion    int64
}

func newMockPolicyRepo() *mockPolicyRepo {
	return &mockPolicyRepo{
		groups:             make(map[string]*domain.NodeGroup),
		edges:              make(map[string][]domain.GroupEdge),
		policyRules:        make(map[string][]domain.PolicyRule),
		policyRuleVersions: make(map[string]int64),
		admissionRules:     make(map[string][]domain.AdmissionRule),
		categories:         make(map[string]domain.RuleCategory),
		categoryVersion:    1,
	}
}

func (m *mockPolicyRepo) GetGroupByID(ctx context.Context, id string) (*domain.NodeGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	g, ok := m.groups[id]
	if !ok {
		return nil, domain.NewNotFoundError("group_not_found", "group not found")
	}
	cp := *g
	return &cp, nil
}

func (m *mockPolicyRepo) ListGroups(ctx context.Context) ([]domain.NodeGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.listErr != nil {
		return nil, m.listErr
	}
	res := make([]domain.NodeGroup, 0, len(m.groups))
	for _, g := range m.groups {
		res = append(res, *g)
	}
	return res, nil
}

func (m *mockPolicyRepo) CreateGroup(ctx context.Context, group *domain.NodeGroup) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *group
	m.groups[group.ID] = &cp
	return nil
}

func (m *mockPolicyRepo) UpdateGroup(ctx context.Context, group *domain.NodeGroup) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *group
	m.groups[group.ID] = &cp
	return nil
}

func (m *mockPolicyRepo) SaveGroupWithSources(ctx context.Context, group *domain.NodeGroup, expectedRevision int64, sources []domain.MemberSource) (*domain.NodeGroup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *group
	if cp.Revision == 0 {
		cp.Revision = 1
	} else {
		cp.Revision++
	}
	cp.Sources = append([]domain.MemberSource(nil), sources...)
	m.groups[group.ID] = &cp
	return &cp, nil
}

func (m *mockPolicyRepo) GetSourcesByGroup(ctx context.Context, groupID string) ([]domain.MemberSource, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if g, ok := m.groups[groupID]; ok {
		return append([]domain.MemberSource(nil), g.Sources...), nil
	}
	return nil, nil
}

func (m *mockPolicyRepo) ListAllSources(ctx context.Context) (map[string][]domain.MemberSource, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make(map[string][]domain.MemberSource, len(m.groups))
	for id, g := range m.groups {
		res[id] = append([]domain.MemberSource(nil), g.Sources...)
	}
	return res, nil
}

func (m *mockPolicyRepo) DeleteGroup(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.groups, id)
	return nil
}

func (m *mockPolicyRepo) ListEdgesByGroup(ctx context.Context, parentGroupID string) ([]domain.GroupEdge, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	edges := m.edges[parentGroupID]
	return append([]domain.GroupEdge(nil), edges...), nil
}

func (m *mockPolicyRepo) SetEdgesForGroup(ctx context.Context, parentGroupID string, edges []domain.GroupEdge) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	group, ok := m.groups[parentGroupID]
	if !ok {
		return domain.NewNotFoundError("group_not_found", "group not found")
	}
	sources, err := domain.EditLegacySources(parentGroupID, group.Sources, &edges, false, nil)
	if err != nil {
		return err
	}
	group.Sources = sources
	m.edges[parentGroupID] = edges
	return nil
}

func (m *mockPolicyRepo) ListAdmissionRules(ctx context.Context, revisionID string) ([]domain.AdmissionRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]domain.AdmissionRule(nil), m.admissionRules[revisionID]...), nil
}

func (m *mockPolicyRepo) CreateAdmissionRule(ctx context.Context, rule *domain.AdmissionRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.admissionRules[rule.RevisionID] = append(m.admissionRules[rule.RevisionID], *rule)
	return nil
}

func (m *mockPolicyRepo) DeleteAdmissionRule(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for revID, rules := range m.admissionRules {
		for i, r := range rules {
			if r.ID == id {
				m.admissionRules[revID] = append(rules[:i], rules[i+1:]...)
				return nil
			}
		}
	}
	return domain.NewNotFoundError("rule_not_found", "admission rule not found")
}

func (m *mockPolicyRepo) ListPolicyRules(ctx context.Context, revisionID string) ([]domain.PolicyRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]domain.PolicyRule(nil), m.policyRules[revisionID]...), nil
}

func (m *mockPolicyRepo) CreatePolicyRuleCAS(ctx context.Context, rule *domain.PolicyRule, expectedVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.policyRuleVersions[rule.RevisionID]
	if current == 0 {
		current = 1
		m.policyRuleVersions[rule.RevisionID] = current
	}
	if expectedVersion != current {
		return domain.NewConflictError("policy_cas_conflict", "policy rule set version mismatch")
	}
	m.policyRules[rule.RevisionID] = append(m.policyRules[rule.RevisionID], *rule)
	m.policyRuleVersions[rule.RevisionID] = current + 1
	return nil
}

func (m *mockPolicyRepo) DeletePolicyRuleCAS(ctx context.Context, id string, expectedVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for revID, rules := range m.policyRules {
		for i, r := range rules {
			if r.ID == id {
				current := m.policyRuleVersions[revID]
				if current == 0 {
					current = 1
				}
				if expectedVersion != current {
					return domain.NewConflictError("policy_cas_conflict", "policy rule set version mismatch")
				}
				m.policyRules[revID] = append(rules[:i], rules[i+1:]...)
				m.policyRuleVersions[revID] = current + 1
				return nil
			}
		}
	}
	return domain.NewNotFoundError("rule_not_found", "policy rule not found")
}

func (m *mockPolicyRepo) ListRuleCategories(ctx context.Context) ([]domain.RuleCategory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	categories := make([]domain.RuleCategory, 0, len(m.categories))
	for _, category := range m.categories {
		categories = append(categories, category)
	}
	return categories, nil
}

func (m *mockPolicyRepo) GetRuleCategory(ctx context.Context, id string) (*domain.RuleCategory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	category, ok := m.categories[id]
	if !ok {
		return nil, domain.NewNotFoundError("category_not_found", "category not found")
	}
	return &category, nil
}

func (m *mockPolicyRepo) CreateRuleCategoryCAS(ctx context.Context, cat *domain.RuleCategory, expectedVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if expectedVersion != m.categoryVersion {
		return domain.NewConflictError("policy_cas_conflict", "rule category set version mismatch")
	}
	m.categories[cat.ID] = *cat
	m.categoryVersion++
	return nil
}

func (m *mockPolicyRepo) ListPolicyRulesByCategory(ctx context.Context, revisionID string, categoryID string) ([]domain.PolicyRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []domain.PolicyRule
	for _, r := range m.policyRules[revisionID] {
		if r.CategoryID == categoryID {
			res = append(res, r)
		}
	}
	return res, nil
}

func (m *mockPolicyRepo) GetPolicyRule(ctx context.Context, id string) (*domain.PolicyRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, rules := range m.policyRules {
		for _, r := range rules {
			if r.ID == id {
				cp := r
				return &cp, nil
			}
		}
	}
	return nil, domain.NewNotFoundError("rule_not_found", "policy rule not found")
}

func (m *mockPolicyRepo) UpdatePolicyRuleCAS(ctx context.Context, rule *domain.PolicyRule, expectedVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for revID, rules := range m.policyRules {
		for i, r := range rules {
			if r.ID == rule.ID {
				current := m.policyRuleVersions[revID]
				if current == 0 {
					current = 1
				}
				if expectedVersion != current {
					return domain.NewConflictError("policy_cas_conflict", "policy rule set version mismatch")
				}
				m.policyRules[revID][i] = *rule
				m.policyRuleVersions[revID] = current + 1
				return nil
			}
		}
	}
	return domain.NewNotFoundError("rule_not_found", "policy rule not found")
}

func (m *mockPolicyRepo) ReorderPolicyRulesCAS(ctx context.Context, revisionID string, categoryID string, orderedIDs []string, expectedVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.policyRuleVersions[revisionID]
	if current == 0 {
		current = 1
	}
	if expectedVersion != current {
		return domain.NewConflictError("policy_cas_conflict", "policy rule set version mismatch")
	}
	for position, id := range orderedIDs {
		for i := range m.policyRules[revisionID] {
			if m.policyRules[revisionID][i].ID == id {
				m.policyRules[revisionID][i].Position = position
			}
		}
	}
	m.policyRuleVersions[revisionID] = current + 1
	return nil
}

func (m *mockPolicyRepo) BackfillRulesCAS(ctx context.Context, revisionID string, fallbackDBPath string, expectedVersion int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.policyRuleVersions[revisionID]
	if current == 0 {
		current = 1
	}
	if expectedVersion != current {
		return 0, domain.NewConflictError("policy_cas_conflict", "policy rule set version mismatch")
	}
	m.policyRuleVersions[revisionID] = current + 1
	return 470, nil
}

func (m *mockPolicyRepo) GetPolicyRuleSetVersion(ctx context.Context, revisionID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.policyRuleVersions[revisionID] == 0 {
		m.policyRuleVersions[revisionID] = 1
	}
	return m.policyRuleVersions[revisionID], nil
}

func (m *mockPolicyRepo) GetRuleCategorySetVersion(ctx context.Context) (int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.categoryVersion, nil
}

func (m *mockPolicyRepo) ListRuleCategoriesWithVersion(ctx context.Context) ([]domain.RuleCategory, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	categories := make([]domain.RuleCategory, 0, len(m.categories))
	for _, category := range m.categories {
		categories = append(categories, category)
	}
	return categories, m.categoryVersion, nil
}

func (m *mockPolicyRepo) UpdateRuleCategoryCAS(ctx context.Context, cat *domain.RuleCategory, expectedVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if expectedVersion != m.categoryVersion {
		return domain.NewConflictError("policy_cas_conflict", "rule category set version mismatch")
	}
	if _, ok := m.categories[cat.ID]; !ok {
		return domain.NewNotFoundError("category_not_found", "category not found")
	}
	m.categories[cat.ID] = *cat
	m.categoryVersion++
	return nil
}

func (m *mockPolicyRepo) DeleteRuleCategoryCAS(ctx context.Context, id string, expectedVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if expectedVersion != m.categoryVersion {
		return domain.NewConflictError("policy_cas_conflict", "rule category set version mismatch")
	}
	if _, ok := m.categories[id]; !ok {
		return domain.NewNotFoundError("category_not_found", "category not found")
	}
	delete(m.categories, id)
	m.categoryVersion++
	return nil
}

func (m *mockPolicyRepo) ReorderRuleCategoriesCAS(ctx context.Context, orderedIDs []string, expectedVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if expectedVersion != m.categoryVersion {
		return domain.NewConflictError("policy_cas_conflict", "rule category set version mismatch")
	}
	m.categoryVersion++
	return nil
}

func createPolicyRuleFixture(ctx context.Context, repo domain.PolicyRepository, rule *domain.PolicyRule) error {
	version, err := repo.GetPolicyRuleSetVersion(ctx, rule.RevisionID)
	if err != nil {
		return err
	}
	return repo.CreatePolicyRuleCAS(ctx, rule, version)
}

func TestMihomoPublishAndPreview_PlaintextPersistenceAndRestartRecovery(t *testing.T) {
	ctx := context.Background()
	nodeRepo := newMockNodeRepo()
	pubRepo := newMockPublicationRepo()
	auditRepo := &mockAuditRepo{}
	revRepo := newMockRevisionRepo()
	policyRepo := newMockPolicyRepo()

	now := time.Now().UTC()
	hy2Transport := map[string]string{
		"sni":              "hy2.sample.com",
		"skip_cert_verify": "true",
	}
	hy2ID := domain.ComputeNodeLogicalID(domain.ProtocolHysteria2, "198.51.100.25", 443, hy2Transport)
	ssID := domain.ComputeNodeLogicalID(domain.ProtocolSS, "198.51.100.26", 8388, nil)

	_ = nodeRepo.UpsertBatch(ctx, []domain.Node{
		{
			LogicalID:   hy2ID,
			Protocol:    domain.ProtocolHysteria2,
			DisplayName: "Hy2-Edge",
			Server:      "198.51.100.25",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{
				Password:  "hy2-super-secret-password",
				Transport: hy2Transport,
			},
			Active:    true,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			LogicalID:   ssID,
			Protocol:    domain.ProtocolSS,
			DisplayName: "SS-Edge",
			Server:      "198.51.100.26",
			Port:        8388,
			Credentials: domain.InboundProtocolCredential{
				Method:   "aes-256-gcm",
				Password: "ss-super-secret-password",
			},
			Active:    true,
			CreatedAt: now,
			UpdatedAt: now,
		},
	})

	revID := domain.MustNewUUIDv7()
	groupID := domain.MustNewUUIDv7()
	ruleID := domain.MustNewUUIDv7()
	edge1ID := domain.MustNewUUIDv7()
	edge2ID := domain.MustNewUUIDv7()

	_ = revRepo.Create(ctx, &domain.ConfigurationRevision{
		ID:            revID,
		ContentDigest: "sha256:rev-digest-1",
		State:         domain.RevisionStateActive,
	})
	_ = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
		ID:        groupID,
		Name:      "PROXY",
		GroupType: domain.GroupTypeSelect,
	})
	_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
		{ID: edge1ID, ParentGroupID: groupID, NodeLogicalID: &hy2ID, Position: 0},
		{ID: edge2ID, ParentGroupID: groupID, NodeLogicalID: &ssID, Position: 1},
	})
	if err := createPolicyRuleFixture(ctx, policyRepo, &domain.PolicyRule{
		ID:            ruleID,
		RevisionID:    revID,
		TargetGroupID: groupID,
		Expression:    "MATCH",
		Position:      0,
		Enabled:       true,
	}); err != nil {
		t.Fatalf("create policy rule fixture: %v", err)
	}

	svc := publication.NewService(
		pubRepo,
		auditRepo,
		publication.WithNodeRepository(nodeRepo),
		publication.WithRevisionRepository(revRepo),
		publication.WithPolicyRepository(policyRepo),
	)

	// 1. Preview Mihomo -> 200 OK
	previewRes, err := svc.Preview(ctx, publication.PreviewQuery{
		Target:     domain.TargetMihomo,
		RevisionID: revID,
	})
	if err != nil {
		t.Fatalf("Preview Mihomo failed: %v", err)
	}

	previewContent := string(previewRes.Content)
	if !strings.Contains(previewContent, "server: 198.51.100.25") || !strings.Contains(previewContent, "password: hy2-super-secret-password") || !strings.Contains(previewContent, "sni: hy2.sample.com") {
		t.Fatalf("Preview Mihomo missing expected Hysteria2 credentials:\n%s", previewContent)
	}
	if !strings.Contains(previewContent, "server: 198.51.100.26") || !strings.Contains(previewContent, "password: ss-super-secret-password") || !strings.Contains(previewContent, "cipher: aes-256-gcm") {
		t.Fatalf("Preview Mihomo missing expected Shadowsocks credentials:\n%s", previewContent)
	}

	// 2. Publish Mihomo -> creates publication with persisted plaintext Content
	pubRes, err := svc.Publish(ctx, publication.PublishCommand{
		Target:     domain.TargetMihomo,
		RevisionID: revID,
		ActorKind:  domain.ActorKindAdmin,
		RequestID:  "req-publish-mihomo",
	})
	if err != nil {
		t.Fatalf("Publish Mihomo failed: %v", err)
	}

	if pubRes.Publication.Target != domain.TargetMihomo {
		t.Fatalf("expected target mihomo, got %s", pubRes.Publication.Target)
	}
	if pubRes.ContentType != "application/yaml" {
		t.Fatalf("expected content type application/yaml, got %s", pubRes.ContentType)
	}
	if pubRes.Filename != "mihomo.yaml" {
		t.Fatalf("expected filename mihomo.yaml, got %s", pubRes.Filename)
	}
	if pubRes.ContentDigest != previewRes.ContentDigest {
		t.Fatalf("publish ContentDigest %s does not match preview ContentDigest %s", pubRes.ContentDigest, previewRes.ContentDigest)
	}

	// 3. Serve via ResolveAndServe with valid token -> returns exact artifact
	art, err := svc.ResolveAndServe(ctx, pubRes.Publication.ID, pubRes.RawToken)
	if err != nil {
		t.Fatalf("ResolveAndServe failed: %v", err)
	}
	if art.ContentDigest != pubRes.ContentDigest {
		t.Fatalf("served ContentDigest %s does not match published %s", art.ContentDigest, pubRes.ContentDigest)
	}
	if string(art.Content) != previewContent {
		t.Fatal("served artifact content does not match preview content")
	}

	// 4. Simulated process restart: fresh service instance serves directly from persisted Content
	restartedSvc := publication.NewService(pubRepo, auditRepo)
	recoveredArt, err := restartedSvc.ResolveAndServe(ctx, pubRes.Publication.ID, pubRes.RawToken)
	if err != nil {
		t.Fatalf("restart recovery ResolveAndServe failed: %v", err)
	}
	if recoveredArt.ContentDigest != pubRes.ContentDigest || string(recoveredArt.Content) != previewContent {
		t.Fatalf("recovered content does not match original preview content")
	}
}

func TestResolveAndServe_PreservesStoredSnapshotIdentityAndAuthorization(t *testing.T) {
	ctx := context.Background()
	repo := newMockPublicationRepo()
	rawToken := "synthetic-frozen-publication-token"
	tokenHash := sha256.Sum256([]byte(rawToken))
	content := []byte("frozen artifact from an earlier compiler\n")
	contentHash := sha256.Sum256(content)
	frozen := &domain.Publication{
		ID: "frozen-publication", Target: domain.TargetMihomo,
		SnapshotDigest: "snapshot-recorded-before-cleanup", ContentDigest: hex.EncodeToString(contentHash[:]),
		Content: content, ContentType: "application/yaml", Filename: "mihomo.yaml",
		TokenHash: hex.EncodeToString(tokenHash[:]), State: domain.PublicationStateActive,
		Manifest: &domain.PublicationManifest{Target: domain.TargetMihomo, PayloadIDs: []string{"frozen-origin"}},
	}
	if err := repo.Create(ctx, frozen); err != nil {
		t.Fatal(err)
	}
	// No live repositories or compiler inputs are available to rebuild the frozen object.
	svc := publication.NewService(repo, &mockAuditRepo{})
	for i := 0; i < 2; i++ {
		artifact, err := svc.ResolveAndServe(ctx, frozen.ID, rawToken)
		if err != nil {
			t.Fatal(err)
		}
		if string(artifact.Content) != string(content) || artifact.SnapshotDigest != frozen.SnapshotDigest || artifact.ContentDigest != frozen.ContentDigest || artifact.Manifest == nil || len(artifact.Manifest.PayloadIDs) != 1 || artifact.Manifest.PayloadIDs[0] != "frozen-origin" {
			t.Fatal("read changed frozen content, digests or manifest")
		}
		artifact.Content[0] = 'X'
	}
	detail, err := svc.Get(ctx, frozen.ID)
	if err != nil || detail.SnapshotDigest != frozen.SnapshotDigest || detail.ContentDigest != frozen.ContentDigest {
		t.Fatalf("detail replaced stored digests: %v", err)
	}
	for _, token := range []string{"", "synthetic-invalid"} {
		artifact, err := svc.ResolveAndServe(ctx, frozen.ID, token)
		if !errors.Is(err, publication.ErrUnauthorized) || artifact != nil {
			t.Fatal("invalid authorization exposed a frozen artifact")
		}
	}
	if _, err := svc.Revoke(ctx, publication.RevokeCommand{ID: frozen.ID}); err != nil {
		t.Fatal(err)
	}
	if artifact, err := svc.ResolveAndServe(ctx, frozen.ID, rawToken); !errors.Is(err, publication.ErrRevoked) || artifact != nil {
		t.Fatal("revoked publication remained readable with its former token")
	}
	stored, err := repo.GetByID(ctx, frozen.ID)
	if err != nil || stored.SnapshotDigest != frozen.SnapshotDigest || stored.ContentDigest != frozen.ContentDigest || stored.TokenHash != frozen.TokenHash || string(stored.Content) != string(content) {
		t.Fatalf("read or revoke mutated frozen identity: %v", err)
	}
}

func TestResolveAndServe_LegacyClashRetiredContract(t *testing.T) {
	ctx := context.Background()
	pubRepo := newMockPublicationRepo()
	auditRepo := &mockAuditRepo{}

	svc := publication.NewService(pubRepo, auditRepo)

	rawToken := "pub_test_valid_token_123"
	tokenHash := sha256.Sum256([]byte(rawToken))
	pubID := "pub-clash-legacy"

	legacyPub := domain.Publication{
		ID:             pubID,
		Target:         domain.CompilerTarget("clash"),
		SnapshotDigest: "snap-legacy-digest",
		TokenHash:      hex.EncodeToString(tokenHash[:]),
		State:          domain.PublicationStateActive,
		CreatedAt:      time.Now().UTC(),
	}
	_ = pubRepo.Create(ctx, &legacyPub)

	_, err := svc.ResolveAndServe(ctx, pubID, "")
	if !errors.Is(err, publication.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for missing token, got %v", err)
	}

	_, err = svc.ResolveAndServe(ctx, pubID, "pub_invalid_token")
	if !errors.Is(err, publication.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for invalid token, got %v", err)
	}

	now := time.Now().UTC()
	_ = pubRepo.Revoke(ctx, pubID, now)
	_, err = svc.ResolveAndServe(ctx, pubID, rawToken)
	if !errors.Is(err, publication.ErrRevoked) {
		t.Fatalf("expected ErrRevoked for revoked clash publication, got %v", err)
	}

	revivedPub := legacyPub
	revivedPub.State = domain.PublicationStateActive
	pubRepo.mu.Lock()
	pubRepo.publications[pubID] = &revivedPub
	pubRepo.tokenMap[revivedPub.TokenHash] = &revivedPub
	pubRepo.mu.Unlock()

	_, err = svc.ResolveAndServe(ctx, pubID, rawToken)
	if !errors.Is(err, publication.ErrUnsupportedTarget) {
		t.Fatalf("expected ErrUnsupportedTarget for valid token on legacy clash, got %v", err)
	}

	detail, err := svc.Get(ctx, pubID)
	if err != nil {
		t.Fatalf("Get publication detail failed: %v", err)
	}
	if detail.Publication.Target != "clash" {
		t.Fatalf("expected Target clash in detail, got %s", detail.Publication.Target)
	}
	if detail.Publication.Target.IsValid() {
		t.Fatal("expected legacy target clash IsValid() to be false")
	}
}

func TestAllFourTargets_PlaintextLifecycle(t *testing.T) {
	ctx := context.Background()
	targets := []domain.CompilerTarget{
		domain.TargetMihomo,
		domain.TargetSingBox,
		domain.TargetSurge,
		domain.TargetQuantumultX,
	}

	for _, target := range targets {
		t.Run("FullLifecycle_"+string(target), func(t *testing.T) {
			nodeRepo := newMockNodeRepo()
			pubRepo := newMockPublicationRepo()
			auditRepo := &mockAuditRepo{}
			revRepo := newMockRevisionRepo()
			policyRepo := newMockPolicyRepo()

			revID := domain.MustNewUUIDv7()
			groupID := domain.MustNewUUIDv7()
			hkID := domain.ComputeNodeLogicalID(domain.ProtocolTrojan, "hk.example.com", 443, nil)
			usID := domain.ComputeNodeLogicalID(domain.ProtocolSS, "us.example.com", 8388, nil)
			now := time.Now().UTC()
			_ = nodeRepo.UpsertBatch(ctx, []domain.Node{
				{
					LogicalID:   hkID,
					Protocol:    domain.ProtocolTrojan,
					DisplayName: "Hong Kong 01",
					Server:      "hk.example.com",
					Port:        443,
					Credentials: domain.InboundProtocolCredential{Password: "hk-trojan-secret-password"},
					Active:      true,
					CreatedAt:   now,
					UpdatedAt:   now,
				},
				{
					LogicalID:   usID,
					Protocol:    domain.ProtocolSS,
					DisplayName: "United States 01",
					Server:      "us.example.com",
					Port:        8388,
					Credentials: domain.InboundProtocolCredential{Method: "aes-256-gcm", Password: "us-ss-secret-password"},
					Active:      true,
					CreatedAt:   now,
					UpdatedAt:   now,
				},
			})

			_ = revRepo.Create(ctx, &domain.ConfigurationRevision{
				ID:            revID,
				ContentDigest: "sha256:rev-4target",
				State:         domain.RevisionStateActive,
			})
			_ = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
				ID:        groupID,
				Name:      "ProxySelect",
				GroupType: domain.GroupTypeSelect,
			})
			_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
				{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &hkID, Position: 0},
				{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &usID, Position: 1},
			})
			if err := createPolicyRuleFixture(ctx, policyRepo, &domain.PolicyRule{
				ID:            domain.MustNewUUIDv7(),
				RevisionID:    revID,
				TargetGroupID: groupID,
				Expression:    "MATCH",
				Position:      0,
				Enabled:       true,
			}); err != nil {
				t.Fatalf("create policy rule fixture: %v", err)
			}

			svc := publication.NewService(
				pubRepo,
				auditRepo,
				publication.WithNodeRepository(nodeRepo),
				publication.WithRevisionRepository(revRepo),
				publication.WithPolicyRepository(policyRepo),
			)

			preRes, err := svc.Preflight(ctx, publication.PreflightCommand{
				Target:     target,
				RevisionID: revID,
			})
			if err != nil || !preRes.Allowed {
				t.Fatalf("preflight failed for %s: allowed=%v err=%v", target, preRes != nil && preRes.Allowed, err)
			}

			prevRes, err := svc.Preview(ctx, publication.PreviewQuery{
				Target:     target,
				RevisionID: revID,
			})
			if err != nil {
				t.Fatalf("preview failed for %s: %v", target, err)
			}
			if !strings.Contains(string(prevRes.Content), "hk-trojan-secret-password") || !strings.Contains(string(prevRes.Content), "us-ss-secret-password") {
				t.Fatalf("preview for %s missing plaintext credentials:\n%s", target, string(prevRes.Content))
			}

			pubRes, err := svc.Publish(ctx, publication.PublishCommand{
				Target:     target,
				RevisionID: revID,
				ActorKind:  domain.ActorKindAdmin,
				RequestID:  "req-pub-" + string(target),
			})
			if err != nil {
				t.Fatalf("publish failed for %s: %v", target, err)
			}
			if pubRes.ContentDigest != prevRes.ContentDigest {
				t.Fatalf("content digest mismatch on %s: publish=%s preview=%s", target, pubRes.ContentDigest, prevRes.ContentDigest)
			}

			art, err := svc.ResolveAndServe(ctx, pubRes.Publication.ID, pubRes.RawToken)
			if err != nil {
				t.Fatalf("ResolveAndServe failed for %s: %v", target, err)
			}
			if art.ContentDigest != pubRes.ContentDigest || string(art.Content) != string(prevRes.Content) {
				t.Fatalf("served content mismatch for %s", target)
			}
		})
	}
}

func TestZeroNodeEmptySnapshotWithoutRoutedPassRejectedAcrossAllFourTargets(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupService()
	emptySnap := &resolver.ResolvedPolicySnapshot{
		SnapshotDigest: "sha256:empty-zero-node-snapshot",
		Nodes:          []resolver.ResolvedNode{},
		Groups:         []resolver.ResolvedGroup{},
		Rules:          []resolver.ResolvedRule{},
	}

	for _, target := range []domain.CompilerTarget{
		domain.TargetMihomo,
		domain.TargetSingBox,
		domain.TargetSurge,
		domain.TargetQuantumultX,
	} {
		preRes, err := svc.Preflight(ctx, publication.PreflightCommand{Target: target, Snapshot: emptySnap})
		if err != nil || preRes == nil || preRes.Allowed || len(preRes.Diagnostics) == 0 || preRes.Diagnostics[0].Code != "filtered_nodes_empty" {
			t.Fatalf("expected empty snapshot preflight rejection for %s, got result=%+v err=%v", target, preRes, err)
		}
		_, err = svc.Preview(ctx, publication.PreviewQuery{Target: target, Snapshot: emptySnap})
		if de, ok := domain.AsDomainError(err); !ok || de.Code != "filtered_nodes_empty" {
			t.Fatalf("expected empty snapshot preview rejection for %s, got err=%v", target, err)
		}
		_, err = svc.Publish(ctx, publication.PublishCommand{
			Target:    target,
			Snapshot:  emptySnap,
			ActorKind: domain.ActorKindAdmin,
			RequestID: "req-empty-" + string(target),
		})
		if de, ok := domain.AsDomainError(err); !ok || de.Code != "filtered_nodes_empty" {
			t.Fatalf("expected empty snapshot publish rejection for %s, got err=%v", target, err)
		}
	}
}

// TASK-FIX-02 Requirement 4: Pure node targets ignore empty groups across Validate/Preflight, Preview, Publish, Serve
func TestPublication_PureNodeTargets_IgnoreEmptyGroups_AcrossAllActions(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupService()

	validNode := resolver.ResolvedNode{
		LogicalID:   "node-valid-ss-1",
		Protocol:    domain.ProtocolSS,
		DisplayName: "Pure-Node-SS-1",
		Server:      "198.51.100.99",
		Port:        8388,
		Credentials: domain.InboundProtocolCredential{
			Method:   "aes-128-gcm",
			Password: "pass-pure-node",
		},
		Active: true,
	}

	// Snapshot with valid nodes AND an empty policy group (0 members, no PASS)
	snap := &resolver.ResolvedPolicySnapshot{
		SnapshotDigest: "sha256:snap-pure-node-empty-group",
		Nodes:          []resolver.ResolvedNode{validNode},
		Groups: []resolver.ResolvedGroup{
			{
				ID:        "grp-empty",
				Name:      "UnrelatedEmptyGroup",
				GroupType: domain.GroupTypeSelect,
				Members:   []resolver.ResolvedGroupMember{}, // 0 members!
			},
		},
		Rules: []resolver.ResolvedRule{},
	}

	pureNodeTargets := []domain.CompilerTarget{
		domain.TargetSingBox,
		domain.TargetSurge,
		domain.TargetQuantumultX,
	}

	for _, target := range pureNodeTargets {
		t.Run(string(target), func(t *testing.T) {
			// 1. Preflight (validate)
			preRes, err := svc.Preflight(ctx, publication.PreflightCommand{
				Target:   target,
				Snapshot: snap,
			})
			if err != nil || preRes == nil || !preRes.Allowed {
				t.Fatalf("expected preflight Allowed=true for %s, got allowed=%v err=%v", target, preRes != nil && preRes.Allowed, err)
			}

			// 2. Preview
			preview, err := svc.Preview(ctx, publication.PreviewQuery{
				Target:   target,
				Snapshot: snap,
			})
			if err != nil {
				t.Fatalf("expected preview to succeed for %s, got: %v", target, err)
			}
			if len(preview.Content) == 0 || preview.Manifest.NodeCount != 1 {
				t.Fatalf("expected preview with one node for %s, got manifest=%+v content=%s", target, preview.Manifest, preview.Content)
			}

			// 3. Publish
			pubRes, err := svc.Publish(ctx, publication.PublishCommand{
				Target:    target,
				Snapshot:  snap,
				ActorKind: domain.ActorKindAdmin,
				RequestID: fmt.Sprintf("req-publish-%s", target),
			})
			if err != nil {
				t.Fatalf("expected publish to succeed for %s, got: %v", target, err)
			}
			if pubRes.Publication.Target != target {
				t.Fatalf("expected target %s, got %s", target, pubRes.Publication.Target)
			}

			// 4. Serve (ResolveAndServe)
			art, err := svc.ResolveAndServe(ctx, pubRes.Publication.ID, pubRes.RawToken)
			if err != nil {
				t.Fatalf("expected serve to succeed for %s, got: %v", target, err)
			}

			// Content parsing verification: verify actual node count, NOT just 200 / non-empty
			switch target {
			case domain.TargetSingBox:
				var sbConfig map[string]any
				if err := json.Unmarshal(art.Content, &sbConfig); err != nil {
					t.Fatalf("failed to parse SingBox JSON: %v", err)
				}
				outbounds, _ := sbConfig["outbounds"].([]any)
				endpoints, _ := sbConfig["endpoints"].([]any)
				if len(outbounds)+len(endpoints) != 1 {
					t.Fatalf("expected exactly 1 node in SingBox content, got %d", len(outbounds)+len(endpoints))
				}
			case domain.TargetSurge:
				lines := strings.Split(strings.TrimSpace(string(art.Content)), "\n")
				var proxyLines []string
				for _, l := range lines {
					if strings.Contains(l, "Pure-Node-SS-1") {
						proxyLines = append(proxyLines, l)
					}
				}
				if len(proxyLines) != 1 {
					t.Fatalf("expected exactly 1 proxy line in Surge content, got %d:\n%s", len(proxyLines), string(art.Content))
				}
			case domain.TargetQuantumultX:
				lines := strings.Split(strings.TrimSpace(string(art.Content)), "\n")
				var serverLines []string
				for _, l := range lines {
					if strings.Contains(l, "Pure-Node-SS-1") {
						serverLines = append(serverLines, l)
					}
				}
				if len(serverLines) != 1 {
					t.Fatalf("expected exactly 1 server line in QuantumultX content, got %d:\n%s", len(serverLines), string(art.Content))
				}
			}
		})
	}
}

// TASK-FIX-02 Requirement 5: Retain node filter fail-closed across all targets
func TestPublication_PureNodeTargets_RetainNodeFilterFailClosed(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupService()

	// Snapshot where filter excluded all nodes -> filtered_nodes_empty diagnostic
	filteredSnap := &resolver.ResolvedPolicySnapshot{
		SnapshotDigest: "sha256:snap-filtered-empty",
		Nodes:          []resolver.ResolvedNode{},
		Groups: []resolver.ResolvedGroup{
			{
				ID:        "grp-select",
				Name:      "Selector",
				GroupType: domain.GroupTypeSelect,
				Members:   []resolver.ResolvedGroupMember{},
			},
		},
		Diagnostics: []resolver.Diagnostic{
			{
				Severity: resolver.DiagnosticSeverityError,
				Code:     "filtered_nodes_empty",
				Message:  "configured node filters left no exportable nodes",
			},
		},
	}

	allTargets := []domain.CompilerTarget{
		domain.TargetMihomo,
		domain.TargetSingBox,
		domain.TargetSurge,
		domain.TargetQuantumultX,
	}

	for _, target := range allTargets {
		t.Run(string(target), func(t *testing.T) {
			// 1. Preflight must fail closed
			preRes, err := svc.Preflight(ctx, publication.PreflightCommand{
				Target:   target,
				Snapshot: filteredSnap,
			})
			if err == nil && (preRes != nil && preRes.Allowed) {
				t.Fatalf("expected preflight to fail closed for %s, got allowed=%v err=%v", target, preRes != nil && preRes.Allowed, err)
			}

			// 2. Preview must fail closed with filtered_nodes_empty diagnostic
			_, errPrev := svc.Preview(ctx, publication.PreviewQuery{
				Target:   target,
				Snapshot: filteredSnap,
			})
			if errPrev == nil {
				t.Fatalf("expected preview to fail closed with filtered_nodes_empty for %s", target)
			}
			var prevPFE *publication.PreflightError
			if !errors.As(errPrev, &prevPFE) {
				t.Fatalf("expected PreflightError for %s, got: %v", target, errPrev)
			}
			foundPrevDiag := false
			for _, d := range prevPFE.Result.Diagnostics {
				if d.Code == "filtered_nodes_empty" {
					foundPrevDiag = true
					break
				}
			}
			if !foundPrevDiag {
				t.Fatalf("expected filtered_nodes_empty diagnostic in preview for %s, got: %+v", target, prevPFE.Result.Diagnostics)
			}

			// 3. Publish must fail closed with filtered_nodes_empty diagnostic
			_, errPub := svc.Publish(ctx, publication.PublishCommand{
				Target:    target,
				Snapshot:  filteredSnap,
				ActorKind: domain.ActorKindAdmin,
				RequestID: fmt.Sprintf("req-fail-closed-%s", target),
			})
			if errPub == nil {
				t.Fatalf("expected publish to fail closed with filtered_nodes_empty for %s", target)
			}
			var pubPFE *publication.PreflightError
			if !errors.As(errPub, &pubPFE) {
				t.Fatalf("expected PreflightError for %s, got: %v", target, errPub)
			}
			foundPubDiag := false
			for _, d := range pubPFE.Result.Diagnostics {
				if d.Code == "filtered_nodes_empty" {
					foundPubDiag = true
					break
				}
			}
			if !foundPubDiag {
				t.Fatalf("expected filtered_nodes_empty diagnostic in publish for %s, got: %+v", target, pubPFE.Result.Diagnostics)
			}
		})
	}
}

// TASK-FIX-02 Requirement 6: Mihomo retains strict empty group validation
func TestPublication_Mihomo_RetainsEmptyGroupValidation(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupService()

	validNode := resolver.ResolvedNode{
		LogicalID:   "node-valid-ss-mihomo",
		Protocol:    domain.ProtocolSS,
		DisplayName: "SS-Node-Mihomo",
		Server:      "198.51.100.100",
		Port:        8388,
		Credentials: domain.InboundProtocolCredential{
			Method:   "aes-128-gcm",
			Password: "pass-mihomo",
		},
		Active: true,
	}

	// Snapshot with 0-member group without PASS fallback
	snapEmptyGroup := &resolver.ResolvedPolicySnapshot{
		SnapshotDigest: "sha256:snap-mihomo-empty-group",
		Nodes:          []resolver.ResolvedNode{validNode},
		Groups: []resolver.ResolvedGroup{
			{
				ID:                "grp-empty-no-pass",
				Name:              "StrictEmptyGroup",
				GroupType:         domain.GroupTypeSelect,
				EmptyFallbackPass: false,
				Members:           []resolver.ResolvedGroupMember{}, // 0 members!
			},
		},
		Rules: []resolver.ResolvedRule{},
	}

	// 1. Mihomo Preflight must fail (Allowed == false, diagnostics contain required_nonempty)
	preRes, preErr := svc.Preflight(ctx, publication.PreflightCommand{
		Target:   domain.TargetMihomo,
		Snapshot: snapEmptyGroup,
	})
	if preErr == nil && (preRes != nil && preRes.Allowed) {
		t.Fatalf("expected Mihomo preflight to be rejected for empty group, got allowed=%v err=%v", preRes != nil && preRes.Allowed, preErr)
	}

	// 2. Automatic node filtering must not allow a required group without PASS to remain empty
	_, errPreview := svc.Preview(ctx, publication.PreviewQuery{
		Target:   domain.TargetMihomo,
		Snapshot: snapEmptyGroup,
	})
	var emptyGroupErr *publication.CapabilityValidationError
	if !errors.As(errPreview, &emptyGroupErr) || emptyGroupErr.Code != "required_nonempty" {
		t.Fatalf("expected required_nonempty error, got: %v", errPreview)
	}

	// 3. Mihomo Publish must fail
	_, errPub := svc.Publish(ctx, publication.PublishCommand{
		Target:    domain.TargetMihomo,
		Snapshot:  snapEmptyGroup,
		ActorKind: domain.ActorKindAdmin,
		RequestID: "req-publish-mihomo-empty",
	})
	if errPub == nil {
		t.Fatal("expected Mihomo publish to fail for empty group, but succeeded")
	}

	// 4. ValidatePublicationContent must reject empty group in Mihomo YAML
	const badMihomoYAML = `
proxies:
  - name: "Node-1"
    type: ss
    server: 198.51.100.1
    port: 8388
    cipher: aes-128-gcm
    password: pass
proxy-groups:
  - name: "EmptyGroup"
    type: select
    proxies: []
rules:
  - MATCH,DIRECT
`
	errContent := publication.ValidatePublicationContent([]byte(badMihomoYAML), domain.TargetMihomo)
	if errContent == nil {
		t.Fatal("expected ValidatePublicationContent to reject Mihomo YAML with empty group, but succeeded")
	}
	if !strings.Contains(errContent.Error(), "required_nonempty") {
		t.Fatalf("expected required_nonempty error, got: %v", errContent)
	}
}
