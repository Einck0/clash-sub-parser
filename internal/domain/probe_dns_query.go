package domain

import "sort"

// ProbeDNSLookup records an outer resolver method return, not a wire query, cache
// miss, accepted ECH config or successful node connection. Counts saturate at 255.
type ProbeDNSLookup struct {
	Stage  string `json:"stage"`
	Method string `json:"method"`
	Code   string `json:"code"`
	Count  uint8  `json:"count"`
}

// ProbeDNSQueryEvidence is separate from lease provenance. An empty Observed set
// means not_observed (IP/hosts/static ECH/cache/connection reuse may bypass hooks).
// Terminal fields require a causal error chain; observations alone cannot set them.
type ProbeDNSQueryEvidence struct {
	Stage       string           `json:"stage,omitempty"`
	Code        string           `json:"code,omitempty"`
	Environment bool             `json:"environment,omitempty"`
	Observed    []ProbeDNSLookup `json:"observed,omitempty"`
}

// DNSStageCode is the shared fixed-token contract. Environment is derived here,
// never trusted from IPC or a caller-supplied boolean.
func DNSStageCode(stage, code string) (valid, environment bool) {
	switch stage {
	case "node_address", "ech", "bootstrap":
		switch code {
		case "dns_lookup_timeout", "dns_egress_denied":
			return true, true
		case "dns_lookup_cancelled":
			return true, false
		case "node_dns_no_address", "node_dns_lookup_failed", "address_returned":
			return stage != "ech", false
		case "ech_lookup_failed", "ech_material_returned":
			return stage == "ech", false
		case "bootstrap_lookup_failed":
			return stage == "bootstrap", false
		}
	case "target_address":
		return code == "dns_role_unavailable", code == "dns_role_unavailable"
	case "initialization":
		return code == "dns_initialization_failed" || code == "dns_egress_denied", code == "dns_egress_denied"
	case "dns_runtime": // aggregate only, never a worker lookup event
		return code == "dns_environment_failed", code == "dns_environment_failed"
	case "outbound_unknown":
		return code == "outbound_dial_failed", false
	case "control":
		switch code {
		case "dns_initialization_failed", "ipc_listen_failed", "session_admission_failed", "node_build_failed", "ipc_invalid_operation", "session_closed", "worker_dial_failed", "worker_reply_invalid":
			return true, false
		}
	}
	return false, false
}

func SanitizeProbeDNSQueryEvidence(in *ProbeDNSQueryEvidence) *ProbeDNSQueryEvidence {
	if in == nil {
		return nil
	}
	out := &ProbeDNSQueryEvidence{}
	if valid, env := DNSStageCode(in.Stage, in.Code); valid && in.Code != "address_returned" && in.Code != "ech_material_returned" {
		out.Stage, out.Code, out.Environment = in.Stage, in.Code, env
	}
	// A fixed set bounds both retained memory and serialized cardinality. Reject
	// excess input rather than spending unbounded work on an untrusted summary.
	if len(in.Observed) > 64 {
		return out
	}
	counts := map[ProbeDNSLookup]uint16{}
	for _, event := range in.Observed {
		addressMethod := event.Method == "lookup_ip" || event.Method == "lookup_ipv4" || event.Method == "lookup_ipv6"
		validMethod := event.Stage == "ech" && event.Method == "resolve_ech" || (event.Stage == "node_address" || event.Stage == "bootstrap") && addressMethod || event.Stage == "target_address" && (addressMethod || event.Method == "resolve_ech" || event.Method == "exchange")
		valid, _ := DNSStageCode(event.Stage, event.Code)
		if !validMethod || !valid || event.Count == 0 {
			continue
		}
		n := uint16(event.Count)
		event.Count = 0
		n += counts[event]
		if n > 255 {
			n = 255
		}
		counts[event] = n
	}
	for event, n := range counts {
		event.Count = uint8(n)
		out.Observed = append(out.Observed, event)
	}
	sort.Slice(out.Observed, func(i, j int) bool {
		a, b := out.Observed[i], out.Observed[j]
		return a.Stage+"/"+a.Method+"/"+a.Code < b.Stage+"/"+b.Method+"/"+b.Code
	})
	return out
}

// MergeDNSObservations merges bounded facts only, never terminal attribution.
func MergeDNSObservations(a, b *ProbeDNSQueryEvidence) *ProbeDNSQueryEvidence {
	out := &ProbeDNSQueryEvidence{}
	for _, v := range []*ProbeDNSQueryEvidence{a, b} {
		if v = SanitizeProbeDNSQueryEvidence(v); v != nil {
			out.Observed = append(out.Observed, v.Observed...)
		}
	}
	// The allowed method/code combinations remain bounded. Merging
	// by individual event avoids rejecting two valid bounded sets at the wire cap.
	merged := &ProbeDNSQueryEvidence{}
	for _, event := range out.Observed {
		found := false
		for i := range merged.Observed {
			p := &merged.Observed[i]
			if p.Stage == event.Stage && p.Method == event.Method && p.Code == event.Code {
				n := int(p.Count) + int(event.Count)
				if n > 255 {
					n = 255
				}
				p.Count = uint8(n)
				found = true
				break
			}
		}
		if !found {
			merged.Observed = append(merged.Observed, event)
		}
	}
	return SanitizeProbeDNSQueryEvidence(merged)
}
