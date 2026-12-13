package domain

import "math"

// ProbeDNSAttempt binds an attempt to its actual immutable run lease. It is
// configuration provenance, not a claim that a DNS query or ECH lookup ran.
type ProbeDNSAttempt struct {
	Source           string `json:"source"`
	SettingsRevision int64  `json:"settings_revision"`
	Generation       string `json:"generation,omitempty"`
	NodeSource       string `json:"node_source,omitempty"`
	BootstrapSource  string `json:"bootstrap_source,omitempty"`
	State            string `json:"state"`
}

func safeDetailNumber(value any) int {
	var n int64
	switch v := value.(type) {
	case int:
		n = int64(v)
	case int64:
		n = v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 2147483647 {
			return 0
		}
		n = int64(v)
	}
	if n < 0 || n > 2147483647 {
		return 0
	}
	return int(n)
}
func safeDNSRevision(value any) int64 {
	var n int64
	switch v := value.(type) {
	case int64:
		n = v
	case int:
		n = int64(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 9007199254740991 || math.Trunc(v) != v {
			return 0
		}
		n = int64(v)
	}
	if n < 0 {
		return 0
	}
	return n
}

func sanitizeDNSDetail(raw map[string]any) *ProbeDNSAttempt {
	source, _ := raw["dns_source"].(string)
	switch source {
	case "default", "saved", "unknown":
	default:
		return nil
	}
	d := &ProbeDNSAttempt{Source: source, SettingsRevision: safeDNSRevision(raw["dns_revision"])}
	if state, ok := raw["dns_state"].(string); ok {
		switch state {
		case "ready", "not_started", "pending", "invalid", "unsupported", "unavailable":
			d.State = state
		}
	}
	if node, ok := raw["dns_node_source"].(string); ok {
		switch node {
		case "proxy-server-nameserver", "nameserver", "auto":
			d.NodeSource = node
		}
	}
	if bootstrap, ok := raw["dns_bootstrap_source"].(string); ok && (bootstrap == "default-nameserver" || bootstrap == "auto") {
		d.BootstrapSource = bootstrap
	}
	if generation, ok := raw["dns_generation"].(string); ok && len(generation) == 36 {
		valid := true
		for i, c := range generation {
			if i == 8 || i == 13 || i == 18 || i == 23 {
				if c != '-' {
					valid = false
				}
				continue
			}
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				valid = false
			}
		}
		if valid {
			d.Generation = generation
		}
	}
	return d
}
