package probe

import "clash-sub-parser/internal/domain"

// Failure stages are fixed, public labels, never derived from error strings or
// response bodies. Executed remains a separate fact: a dial failure is not an
// invented HTTP request.
func probeFailureStage(kind domain.ProbeKind, verdict domain.ProbeVerdict, reason string, dialErr error) string {
	if verdict != domain.VerdictError && verdict != domain.VerdictRestricted {
		return ""
	}
	if dialErr != nil {
		return "dial"
	}
	switch reason {
	case "dns_error", "dns_resolution_failed", "target_unresolvable":
		return "dns"
	case "timeout", "dial_timeout", "deadline_exceeded":
		return "timeout"
	case "transport_error", "connection_refused", "connection_reset", "tls_certificate_error", "tls_handshake_failed":
		return "transport"
	case "unexpected_status", "access_restricted", "rate_limited", "identity_http_error":
		return "response"
	case "contract_drift", "risk_candidate_invalid", "identity_response_invalid", "risk_response_too_large":
		return "parse"
	case "client_build_failed", "probe_dialing_not_configured", "request_build_failed":
		return "initialization"
	}
	if kind == domain.ProbeKindGeo || kind == domain.ProbeKindIPRisk {
		return "query"
	}
	return ""
}
