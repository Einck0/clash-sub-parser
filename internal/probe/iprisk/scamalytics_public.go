package iprisk

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/queue"
)

const PublicScamalyticsSchema = "public-v1"

// PublicScamalytics is the ordinary public lookup contract. There is no API
// credential, cookie jar, retry, browser impersonation or secondary provider.
type PublicScamalytics struct{}

func (PublicScamalytics) Name() string          { return "scamalytics" }
func (PublicScamalytics) SchemaVersion() string { return PublicScamalyticsSchema }
func (PublicScamalytics) ValidateCredentials(value []byte) error {
	if len(value) != 0 {
		return domain.NewValidationError("public_risk_credentials_not_used", "public lookup does not use credentials")
	}
	return nil
}

func NewPublicRegistry() *Registry {
	registry := NewRegistry()
	// A new registry cannot contain a duplicate of this fixed built-in adapter.
	_ = registry.Register(PublicScamalytics{})
	return registry
}

// PublicScamalyticsSettings are application request limits, not account quotas.
// The empty credential reference is intentional; no account is needed. The
// concurrency is initialized from the node scheduler and execution derives its
// effective value from that same scheduler. Request counts remain persisted.
func PublicScamalyticsSettings() domain.IPRiskProviderSettings {
	return domain.IPRiskProviderSettings{Provider: "scamalytics", SchemaVersion: PublicScamalyticsSchema, Enabled: true,
		MaxConcurrency: queue.DefaultConcurrency, RequestsPerMinute: 10000, DailyRequestBudget: 10000, PerRequestTimeout: 10 * time.Second, MaxResponseBytes: 256 * 1024}
}

func (p PublicScamalytics) Probe(ctx context.Context, client *http.Client, input ProbeInput) (*NormalizedRiskCandidate, error) {
	fail := func(verdict domain.ProbeVerdict, reason string) (*NormalizedRiskCandidate, error) {
		return nil, &platform.PublicPageError{Verdict: verdict, Reason: reason}
	}
	ip := net.ParseIP(strings.TrimSpace(input.IP))
	if ip == nil {
		return fail(domain.VerdictError, "invalid_exit_identity")
	}
	if client == nil {
		return fail(domain.VerdictError, "transport_error")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://scamalytics.com/ip/"+ip.String(), nil)
	if err != nil {
		return fail(domain.VerdictError, "request_build_failed")
	}
	req.Header.Set("User-Agent", "CSP/1.0")
	// Copy only client controls/transport. A jar, credential-bearing headers or
	// redirect policy must not turn a public lookup into an authenticated flow.
	publicClient := *client
	publicClient.Jar = nil
	publicClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := publicClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return fail(domain.VerdictRestricted, "rate_limited")
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusPaymentRequired || resp.StatusCode == http.StatusUnavailableForLegalReasons || (resp.StatusCode >= 300 && resp.StatusCode < 400):
		return fail(domain.VerdictRestricted, "access_restricted")
	case resp.StatusCode != http.StatusOK:
		return fail(domain.VerdictError, "unexpected_status")
	}
	// The runner independently enforces its configured bound and authenticates
	// this digest against actual bytes read to EOF on its session transport.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 256*1024 {
		return nil, ErrResponseTooLarge
	}
	page, err := platform.ParseScamalyticsPage(body, ip.String())
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(body)
	status := domain.IPRiskStatusUnknown
	if page.Score != nil {
		status = domain.IPRiskStatusAvailable
	}
	return &NormalizedRiskCandidate{Provider: p.Name(), ProviderSchemaVersion: p.SchemaVersion(), Status: status, Score: page.Score,
		NetworkClass: page.NetworkClass, AnonymizerTraits: page.AnonymizerTraits, EvidenceDigest: "sha256:" + hex.EncodeToString(hash[:])}, nil
}
