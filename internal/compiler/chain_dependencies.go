package compiler

import (
	"strings"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
)

func chainTopologyDiagnostics(snapshot *resolver.ResolvedPolicySnapshot) []CapabilityDiagnostic {
	_, diagnostics := resolveChainDependencies(snapshot)
	return chainTopologyDiagnosticsFrom(snapshot, diagnostics)
}

func chainTopologyDiagnosticsFrom(snapshot *resolver.ResolvedPolicySnapshot, diagnostics []CapabilityDiagnostic) []CapabilityDiagnostic {
	for _, diagnostic := range snapshot.Diagnostics {
		if diagnostic.Code == "invalid_chain_topology" && diagnostic.Severity == resolver.DiagnosticSeverityError {
			diagnostics = append(diagnostics, CapabilityDiagnostic{
				Code: diagnostic.Code, Message: diagnostic.Message, Target: string(domain.TargetMihomo),
			})
		}
	}
	return diagnostics
}

// 绑定用稳定 ID 判断存活，名称只用于检查实际渲染引用是否唯一
func resolveChainDependencies(snapshot *resolver.ResolvedPolicySnapshot) (map[string][]string, []CapabilityDiagnostic) {
	type candidate struct {
		matches int
		id      string
		kind    domain.ProxyChainDialerType
		leaves  []string
	}
	candidates := make(map[string]candidate, len(snapshot.Nodes)+len(snapshot.Groups))
	for _, node := range snapshot.Nodes {
		name := strings.TrimSpace(node.DisplayName)
		entry := candidates[name]
		entry.matches++
		entry.id, entry.kind = node.LogicalID, domain.ProxyChainDialerNode
		entry.leaves = []string{node.LogicalID}
		candidates[name] = entry
	}
	for _, group := range snapshot.Groups {
		name := strings.TrimSpace(group.Name)
		entry := candidates[name]
		entry.matches++
		entry.id, entry.kind = group.ID, domain.ProxyChainDialerNodeGroup
		entry.leaves = group.AllNodeLogicalIDs
		candidates[name] = entry
	}

	dependencies := make(map[string][]string)
	var diagnostics []CapabilityDiagnostic
	for _, node := range snapshot.Nodes {
		name := strings.TrimSpace(node.DialerProxy)
		if name == "" && node.DialerID == "" && node.DialerType == "" {
			continue
		}
		candidate := candidates[name]
		id, kind := candidate.id, candidate.kind
		bound := node.DialerID != "" || node.DialerType != ""
		if name == "" || candidate.matches != 1 || isBuiltInPolicyTarget(name) || id == "" ||
			(bound && (node.DialerID != id || node.DialerType != kind)) {
			diagnostics = append(diagnostics, CapabilityDiagnostic{
				NodeID: node.LogicalID, Code: "invalid_chain_topology", Target: string(domain.TargetMihomo),
				Message: "dialer-proxy reference is missing, ambiguous or inconsistent with its resolved binding",
			})
			continue
		}
		dependencies[node.LogicalID] = candidate.leaves
	}
	return dependencies, diagnostics
}
