package domain

import (
	"regexp"
	"strings"
)

const DefaultSubscriptionUserAgent = "clash-verge/v2.5.6"

// User-Agent is a public client identifier, not a second place to store
// request URLs, authorization headers, cookies or proxy credentials.
var clientIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ./_+();,-]*$`)

func NormalizeSubscriptionUserAgent(raw string) string {
	ua := strings.Trim(raw, " ")
	if strings.EqualFold(ua, "default") {
		return ""
	}
	return ua
}

func ValidateSubscriptionUserAgent(raw string) error {
	ua := NormalizeSubscriptionUserAgent(raw)
	if ua == "" {
		return nil
	}
	lower := strings.ToLower(ua)
	if len(ua) > 256 || !clientIdentifier.MatchString(ua) || strings.Contains(lower, "//") || strings.HasPrefix(lower, "bearer ") || strings.HasPrefix(lower, "basic ") {
		return NewValidationError("invalid_user_agent", "Use a client identifier of up to 256 characters without URLs or credentials")
	}
	return nil
}

func (s Settings) SubscriptionUserAgent(override string) string {
	if ua := NormalizeSubscriptionUserAgent(override); ua != "" {
		return ua
	}
	if ua := NormalizeSubscriptionUserAgent(s.SubscriptionFetchUserAgent); ua != "" {
		return ua
	}
	return DefaultSubscriptionUserAgent
}

func ValidateSubscriptionFetchSettings(mode, proxyURL string) error {
	switch mode {
	case "environment", "direct":
	case "proxy":
		if strings.TrimSpace(proxyURL) == "" {
			return NewValidationError("invalid_subscription_fetch", "proxy mode requires a proxy URL")
		}
	default:
		return NewValidationError("invalid_subscription_fetch", "mode must be environment, direct or proxy")
	}
	if len(proxyURL) > 4096 {
		return NewValidationError("invalid_proxy_url", "proxy URL exceeds 4096 bytes")
	}
	return nil
}

type FetchRoute string

const (
	FetchRouteInherit FetchRoute = "inherit"
	FetchRouteDirect  FetchRoute = "direct"
	FetchRouteProxy   FetchRoute = "proxy"
)

func (r FetchRoute) Validate() error {
	switch r {
	case FetchRouteInherit, FetchRouteDirect, FetchRouteProxy:
		return nil
	default:
		return NewValidationError("invalid_fetch_route", "fetch_route must be inherit, direct or proxy")
	}
}

// ResolveSubscriptionFetchProxy selects one trusted source per attempt. Only a
// system direct mode leaves the source unspecified for a forced proxy request.
func (s Settings) ResolveSubscriptionFetchProxy(route FetchRoute, environmentProxy string) (string, error) {
	if err := route.Validate(); err != nil {
		return "", err
	}
	if route == FetchRouteDirect {
		return "", nil
	}

	var selected string
	switch s.SubscriptionFetchMode {
	case "direct":
		if route == FetchRouteInherit {
			return "", nil
		}
		selected = s.SubscriptionFetchProxyURL
		if selected == "" {
			selected = environmentProxy
		}
	case "proxy":
		selected = s.SubscriptionFetchProxyURL
	case "environment":
		if route == FetchRouteInherit && environmentProxy == "" {
			return "", nil
		}
		selected = environmentProxy
	default:
		return "", NewValidationError("invalid_subscription_fetch", "unknown system fetch mode")
	}
	if selected == "" {
		return "", NewValidationError("fetch_proxy_required", "the selected fetch route requires a configured system proxy")
	}
	return selected, nil
}
