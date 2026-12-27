package resolver_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
)

func TestResolveSetFiltersUseSourceAndNetworkEvidence(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	rev := int64(3)
	subA := "0191e4a0-0000-7000-8000-000000000010"
	subB := "0191e4a0-0000-7000-8000-000000000020"
	groupID := domain.MustNewUUIDv7()
	nodes := []domain.Node{
		{LogicalID: testNodeLogicalID("set-one"), DisplayName: "one", Protocol: domain.ProtocolSS, Active: true, ConnectionRevision: rev},
		{LogicalID: testNodeLogicalID("set-two"), DisplayName: "two", Protocol: domain.ProtocolSS, Active: true, ConnectionRevision: rev},
		{LogicalID: testNodeLogicalID("set-three"), DisplayName: "three", Protocol: domain.ProtocolSS, Active: true, ConnectionRevision: rev},
	}
	global := &domain.NodeFilterSpec{Conditions: []domain.FilterCondition{{Field: domain.FilterFieldSourceSubscriptions, Op: domain.FilterOpIn, Values: []string{subA}}}}
	groupSource := &domain.NodeFilterSpec{Conditions: []domain.FilterCondition{{Field: domain.FilterFieldNetworkClass, Op: domain.FilterOpNotIn, Values: []string{"datacenter", "unknown"}}}}
	input := resolver.ResolveInput{
		RevisionID: "rev-set", Nodes: nodes, AsOf: now,
		GlobalFilter: global,
		Groups:       []domain.NodeGroup{{ID: groupID, Name: "PROXY", GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true, Sources: []domain.MemberSource{{ID: "source-set", GroupID: groupID, Kind: domain.SourceKindFilter, Operation: domain.OperationAdd, FilterSpec: groupSource}}}},
		NodeSources: map[string][]domain.NodeSource{
			nodes[0].LogicalID: {{SubscriptionID: subA}},
			nodes[1].LogicalID: {{SubscriptionID: subA}},
			nodes[2].LogicalID: {{SubscriptionID: subB}},
		},
		LatestObservations: map[string]map[domain.ProbeKind]domain.ProbeObservation{
			nodes[0].LogicalID: {domain.ProbeKindIPRisk: {Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, NetworkClass: "residential", ConnectionRevision: &rev, ObservedAt: now}},
			nodes[1].LogicalID: {domain.ProbeKindIPRisk: {Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, NetworkClass: "datacenter", ConnectionRevision: &rev, ObservedAt: now}},
			nodes[2].LogicalID: {domain.ProbeKindIPRisk: {Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, NetworkClass: "residential", ConnectionRevision: &rev, ObservedAt: now}},
		},
		PolicyRules: []domain.PolicyRule{{ID: "rule-set", TargetGroupID: groupID, Expression: "MATCH", Enabled: true}},
		DNS:         resolver.DNSConfig{Enabled: true, Nameservers: []string{"1.1.1.1"}},
	}
	snapshot, err := resolver.New().Resolve(context.Background(), input)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(snapshot.Groups) != 1 || len(snapshot.Groups[0].Members) != 1 || snapshot.Groups[0].Members[0].TargetID != nodes[0].LogicalID {
		t.Fatalf("expected only the globally admitted residential node: %+v", snapshot.Groups)
	}
}
