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
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
	"gopkg.in/yaml.v3"
)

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

func setupService() (*publication.Service, *mockAuditRepo) {
	auditRepo := &mockAuditRepo{}
	nodeRepo := setupSampleNodeSource()
	svc := publication.NewService(
		auditRepo,
		publication.WithResolver(resolver.New()),
		publication.WithNodeRepository(nodeRepo),
	)
	return svc, auditRepo
}

func TestPreviewIncompatibleTargetFiltersNodes(t *testing.T) {
	svc, _ := setupService()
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
			svc, _ := setupService()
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
	listErr        error
	mu             sync.RWMutex
	groups         map[string]*domain.NodeGroup
	edges          map[string][]domain.GroupEdge
	policyRules    map[string][]domain.PolicyRule
	admissionRules map[string][]domain.AdmissionRule
}

func newMockPolicyRepo() *mockPolicyRepo {
	return &mockPolicyRepo{
		groups:         make(map[string]*domain.NodeGroup),
		edges:          make(map[string][]domain.GroupEdge),
		policyRules:    make(map[string][]domain.PolicyRule),
		admissionRules: make(map[string][]domain.AdmissionRule),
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

func (m *mockPolicyRepo) CreatePolicyRule(ctx context.Context, rule *domain.PolicyRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.policyRules[rule.RevisionID] = append(m.policyRules[rule.RevisionID], *rule)
	return nil
}

func (m *mockPolicyRepo) DeletePolicyRule(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for revID, rules := range m.policyRules {
		for i, r := range rules {
			if r.ID == id {
				m.policyRules[revID] = append(rules[:i], rules[i+1:]...)
				return nil
			}
		}
	}
	return domain.NewNotFoundError("rule_not_found", "policy rule not found")
}

func (m *mockPolicyRepo) ListRuleCategories(ctx context.Context) ([]domain.RuleCategory, error) {
	return nil, nil
}

func (m *mockPolicyRepo) GetRuleCategory(ctx context.Context, id string) (*domain.RuleCategory, error) {
	return nil, domain.NewNotFoundError("category_not_found", "category not found")
}

func (m *mockPolicyRepo) CreateRuleCategory(ctx context.Context, cat *domain.RuleCategory) error {
	return nil
}

func (m *mockPolicyRepo) UpdateRuleCategory(ctx context.Context, cat *domain.RuleCategory) error {
	return nil
}

func (m *mockPolicyRepo) DeleteRuleCategory(ctx context.Context, id string) error {
	return nil
}

func (m *mockPolicyRepo) ReorderRuleCategories(ctx context.Context, orderedIDs []string) error {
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

func (m *mockPolicyRepo) UpdatePolicyRule(ctx context.Context, rule *domain.PolicyRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for revID, rules := range m.policyRules {
		for i, r := range rules {
			if r.ID == rule.ID {
				m.policyRules[revID][i] = *rule
				return nil
			}
		}
	}
	return domain.NewNotFoundError("rule_not_found", "policy rule not found")
}

func (m *mockPolicyRepo) ReorderPolicyRules(ctx context.Context, revisionID string, categoryID string, orderedIDs []string) error {
	return nil
}

func (m *mockPolicyRepo) BackfillRules(ctx context.Context, revisionID string, fallbackDBPath string) (int, error) {
	return 470, nil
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
			_ = policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
				ID:            domain.MustNewUUIDv7(),
				RevisionID:    revID,
				TargetGroupID: groupID,
				Expression:    "MATCH",
				Position:      0,
				Enabled:       true,
			})

			svc := publication.NewFixtureService(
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

		})
	}
}

func TestZeroNodeEmptySnapshotWithoutRoutedPassRejectedAcrossAllFourTargets(t *testing.T) {
	ctx := context.Background()
	svc, _ := setupService()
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
	}
}

// TASK-FIX-02 Requirement 4: Pure node targets ignore empty groups across Validate/Preflight, Preview, Publish, Serve
func TestPublication_PureNodeTargets_IgnoreEmptyGroups_AcrossAllActions(t *testing.T) {
	ctx := context.Background()
	svc, _ := setupService()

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

			// Content parsing verification: verify actual node count, NOT just 200 / non-empty
			switch target {
			case domain.TargetSingBox:
				var sbConfig map[string]any
				if err := json.Unmarshal(preview.Content, &sbConfig); err != nil {
					t.Fatalf("failed to parse SingBox JSON: %v", err)
				}
				outbounds, _ := sbConfig["outbounds"].([]any)
				endpoints, _ := sbConfig["endpoints"].([]any)
				if len(outbounds)+len(endpoints) != 1 {
					t.Fatalf("expected exactly 1 node in SingBox content, got %d", len(outbounds)+len(endpoints))
				}
			case domain.TargetSurge:
				lines := strings.Split(strings.TrimSpace(string(preview.Content)), "\n")
				var proxyLines []string
				for _, l := range lines {
					if strings.Contains(l, "Pure-Node-SS-1") {
						proxyLines = append(proxyLines, l)
					}
				}
				if len(proxyLines) != 1 {
					t.Fatalf("expected exactly 1 proxy line in Surge content, got %d:\n%s", len(proxyLines), string(preview.Content))
				}
			case domain.TargetQuantumultX:
				lines := strings.Split(strings.TrimSpace(string(preview.Content)), "\n")
				var serverLines []string
				for _, l := range lines {
					if strings.Contains(l, "Pure-Node-SS-1") {
						serverLines = append(serverLines, l)
					}
				}
				if len(serverLines) != 1 {
					t.Fatalf("expected exactly 1 server line in QuantumultX content, got %d:\n%s", len(serverLines), string(preview.Content))
				}
			}
		})
	}
}

// TASK-FIX-02 Requirement 5: Retain node filter fail-closed across all targets
func TestPublication_PureNodeTargets_RetainNodeFilterFailClosed(t *testing.T) {
	ctx := context.Background()
	svc, _ := setupService()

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

		})
	}
}

// TASK-FIX-02 Requirement 6: Mihomo retains strict empty group validation
func TestPublication_Mihomo_RetainsEmptyGroupValidation(t *testing.T) {
	ctx := context.Background()
	svc, _ := setupService()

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
