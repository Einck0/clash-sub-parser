package resolver

import (
	"time"

	"clash-sub-parser/internal/domain"
	"gopkg.in/yaml.v3"
)

// MemberKind denotes whether a group member is another group or a node.
type MemberKind string

const (
	MemberKindGroup   MemberKind = "group"
	MemberKindNode    MemberKind = "node"
	MemberKindBuiltin MemberKind = "builtin"
)

// DiagnosticSeverity denotes the level of a diagnostic entry.
type DiagnosticSeverity string

const (
	DiagnosticSeverityInfo    DiagnosticSeverity = "info"
	DiagnosticSeverityWarning DiagnosticSeverity = "warning"
	DiagnosticSeverityError   DiagnosticSeverity = "error"
)

// Diagnostic records a condition or filtered entity detected during resolution.
type Diagnostic struct {
	Severity      DiagnosticSeverity `json:"severity"`
	Code          string             `json:"code"`
	Message       string             `json:"message"`
	Target        string             `json:"target,omitempty"`
	Reason        string             `json:"reason,omitempty"`
	ExcludedCount *int               `json:"excluded_count,omitempty"`
}

// GroupFilterCount tracks candidate, kept, and excluded node counts for a single policy group.
type GroupFilterCount struct {
	Candidate        int            `json:"candidate"`
	Kept             int            `json:"kept"`
	Excluded         int            `json:"excluded"`
	ExclusionSummary map[string]int `json:"exclusion_summary,omitempty"`
}

// FilterLayerCounts tracks aggregate counts at each stage of the multi-layer node filtering pipeline.
type FilterLayerCounts struct {
	RawTotal            int                         `json:"raw_total"`
	AdmittedTotal       int                         `json:"admitted_total"`
	GlobalFilteredTotal int                         `json:"global_filtered_total"`
	GroupFilteredTotal  int                         `json:"group_filtered_total"`
	GroupCounts         map[string]GroupFilterCount `json:"group_counts,omitempty"`
}

// DNSConfig specifies DNS settings included in the resolved snapshot.
type DNSConfig struct {
	Enabled     bool     `json:"enabled"`
	Nameservers []string `json:"nameservers"`
	Fallback    []string `json:"fallback,omitempty"`
	// RawYAML is the ordered DNS document, not a map-derived reconstruction.
	// Its order participates in snapshot identity because policy order is semantic.
	RawYAML string `json:"raw_yaml,omitempty"`
}

// YAML returns the validated ordered document used by the resolver and compiler.
// Simple programmatic configurations can supply only the server lists.
func (c DNSConfig) YAML() (*yaml.Node, error) {
	if c.RawYAML != "" {
		return domain.ParseDNSSettingsNode(c.Enabled, c.RawYAML)
	}
	var node yaml.Node
	err := node.Encode(struct {
		Enable bool     `yaml:"enable"`
		Main   []string `yaml:"nameserver,omitempty"`
		Fall   []string `yaml:"fallback,omitempty"`
	}{c.Enabled, c.Nameservers, c.Fallback})
	return &node, err
}

// ResolvedNode represents an active, admitted node in the resolved policy snapshot.
type ResolvedNode struct {
	LogicalID          string                           `json:"logical_id"`
	DisplayName        string                           `json:"display_name"`
	Protocol           domain.Protocol                  `json:"protocol"`
	Server             string                           `json:"server,omitempty"`
	Port               int                              `json:"port,omitempty"`
	Credentials        domain.InboundProtocolCredential `json:"credentials,omitempty"`
	Active             bool                             `json:"active"`
	ConnectionRevision int64                            `json:"connection_revision,omitempty"`
	Position           int                              `json:"position"`
	DialerProxy        string                           `json:"dialer_proxy,omitempty"`
	DialerType         domain.ProxyChainDialerType      `json:"dialer_type,omitempty"`
	DialerID           string                           `json:"dialer_id,omitempty"`
	ChainBindingID     string                           `json:"chain_binding_id,omitempty"`
	ChainSource        string                           `json:"chain_source,omitempty"`
	PayloadEvidence    []domain.PayloadEvidence         `json:"-"`
}

// ResolvedGroupMember represents an ordered reference inside a policy group.
type ResolvedGroupMember struct {
	Kind        MemberKind `json:"kind"` // "group" or "node"
	TargetID    string     `json:"target_id"`
	DisplayName string     `json:"display_name"`
	Position    int        `json:"position"`
}

// ResolvedGroup represents a fully resolved policy group in the routing tree.
type ResolvedGroup struct {
	EmptyFallbackPass   bool                  `json:"empty_fallback_pass"`
	EffectiveEmptyPass  bool                  `json:"effective_empty_pass"`
	InheritGlobalFilter bool                  `json:"inherit_global_filter"`
	ID                  string                `json:"id"`
	Name                string                `json:"name"`
	GroupType           domain.GroupType      `json:"group_type"`
	URLTestInterval     *int                  `json:"urltest_interval,omitempty"`
	URLTestTolerance    *int                  `json:"urltest_tolerance,omitempty"`
	Members             []ResolvedGroupMember `json:"members"`
	ChildGroupIDs       []string              `json:"child_group_ids"`
	NodeLogicalIDs      []string              `json:"node_logical_ids"`
	AllNodeLogicalIDs   []string              `json:"all_node_logical_ids"`
	ExpandedNodeIDs     []string              `json:"expanded_node_ids,omitempty"`
	Sources             []domain.MemberSource `json:"sources,omitempty"`
	Position            int                   `json:"position"`
}

// UsesEmptyPass never treats PASS as a node or inherits permission from children.
func (g ResolvedGroup) UsesEmptyPass() bool {
	return g.EmptyFallbackPass && g.EffectiveEmptyPass && len(g.AllNodeLogicalIDs) == 0
}

// ResolvedRule represents a routing policy rule in validated effective order.
type ResolvedRule struct {
	ID              string `json:"id"`
	TargetGroupID   string `json:"target_group_id"`
	TargetGroupName string `json:"target_group_name"`
	Expression      string `json:"expression"`
	Position        int    `json:"position"`
	IsTerminal      bool   `json:"is_terminal"`
}

// ResolvedPolicySnapshot is the single, canonical, immutable resolved snapshot
// consumed by preview, diagnostics, 5 client compilers, and publication services.
type ResolvedPolicySnapshot struct {
	InputDigest        string          `json:"input_digest"`
	SnapshotDigest     string          `json:"snapshot_digest"`
	RevisionID         string          `json:"revision_id,omitempty"`
	InventoryWatermark string          `json:"inventory_watermark,omitempty"`
	CompilerVersion    string          `json:"compiler_version,omitempty"`
	Nodes              []ResolvedNode  `json:"nodes"`
	NodeLogicalIDs     []string        `json:"node_logical_ids"`
	Groups             []ResolvedGroup `json:"groups"`
	Rules              []ResolvedRule  `json:"rules"`
	DNS                DNSConfig       `json:"dns"`
	Diagnostics        []Diagnostic    `json:"diagnostics"`

	// IP Risk integration extensions (conform to csp-ip-risk-v1 contract)
	RiskPolicyRevision string     `json:"risk_policy_revision,omitempty"`
	RiskDecisionDigest string     `json:"risk_decision_digest,omitempty"`
	RiskEvaluatedAt    *time.Time `json:"risk_evaluated_at,omitempty"`
	AdmittedNodeIDs    []string   `json:"admitted_node_ids,omitempty"`
	ExcludedNodeIDs    []string   `json:"excluded_node_ids,omitempty"`

	FilterCounts *FilterLayerCounts `json:"filter_counts,omitempty"`

	// Chain effects for resolved policy snapshot
	ChainEffects []ChainEffect `json:"chain_effects,omitempty"`

	ResolvedAt time.Time `json:"resolved_at"`
}

// ChainEffect records the resolved outcome of an active chain binding on nodes in the snapshot.
type ChainEffect struct {
	BindingID       string       `json:"binding_id"`
	TargetCount     int          `json:"target_count"`
	ChainCount      int          `json:"chain_count"`
	SkipCount       int          `json:"skip_count"`
	OverriddenCount int          `json:"overridden_count"`
	ChainSamples    []string     `json:"chain_samples,omitempty"`
	SkipSamples     []string     `json:"skip_samples,omitempty"`
	Diagnostics     []Diagnostic `json:"diagnostics,omitempty"`
}

// ResolveInput encapsulates all raw inputs to be resolved into a ResolvedPolicySnapshot.
type ResolveInput struct {
	GlobalEmptyFallbackPass *bool
	RevisionID              string
	InventoryWatermark      string
	CompilerVersion         string
	Nodes                   []domain.Node
	NodePayloadEvidence     map[string][]domain.PayloadEvidence
	Groups                  []domain.NodeGroup
	GroupSources            map[string][]domain.MemberSource
	Edges                   map[string][]domain.GroupEdge
	// PolicyRules must already be in the authoritative persistence order.
	PolicyRules    []domain.PolicyRule
	AdmissionRules []domain.AdmissionRule
	DNS            DNSConfig

	// Optional risk inputs
	RiskPolicyRevision string
	RiskDecisionDigest string
	RiskEvaluatedAt    *time.Time
	RiskReviewAction   domain.RiskAction
	RiskDecisions      []domain.RiskDecision
	ExcludedNodeIDs    []string

	// Proxy chain inputs
	ChainBindings []domain.ProxyChainBinding

	// Node filter inputs (two-level filtering)
	GlobalFilter       *domain.NodeFilterSpec
	GroupFilters       map[string]domain.NodeFilterSpec
	NodeSources        map[string][]domain.NodeSource
	LatestObservations map[string]map[domain.ProbeKind]domain.ProbeObservation
	AsOf               time.Time
}
