package domain

// SafeFetchReason is the allow-list shared by the refresh response and the
// persisted last-attempt projection. Historical free text is never parsed.
func SafeFetchReason(reason string, status int) (string, int) {
	switch reason {
	case "http_error":
		if status >= 100 && status <= 599 {
			return reason, status
		}
	case "network_error", "connection_refused", "network_timeout", "fetch_timeout", "dns_resolution_failed", "proxy_dns_resolution_failed", "tls_handshake_timeout", "tls_handshake_failed", "tls_certificate_failed", "fetch_proxy_required", "invalid_proxy_url", "invalid_user_agent", "invalid_url", "unsupported_scheme", "invalid_redirect", "too_many_redirects", "ssrf_blocked", "proxy_ssrf_blocked", "response_too_large", "read_error", "decompression_failed", "empty_subscription_content", "empty_subscription", "parse_failed", "no_valid_nodes", "filtered_all", "fetch_failed":
	default:
		return "", 0
	}
	return reason, 0
}

// SubscriptionFailure is emitted only after successfully recording a rejected
// refresh. It preserves the domain category and code, not upstream diagnostics.
type SubscriptionFailure struct {
	Cause      *DomainError
	ReasonCode string
	HTTPStatus int
}

func (f *SubscriptionFailure) Error() string { return f.Cause.Error() }
func (f *SubscriptionFailure) Unwrap() error { return f.Cause }
