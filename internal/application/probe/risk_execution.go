package probe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/identity"
	"clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/platform"
)

// collectRisk uses the existing node-session client, including DNS, cancellation,
// byte accounting and response evidence. No supplier protocol lives here.
func (r *DefaultRunner) collectRisk(ctx context.Context, node domain.Node, client *http.Client, exitIP string, execution *riskExecution) (*domain.IPRiskObservation, domain.PlatformCapability, error) {
	client = cloneClient(client)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cap := domain.PlatformCapability{Verdict: domain.VerdictError}
	stage := "risk_identity"
	if exitIP != "" {
		stage = "risk_score"
	}
	var budgetErr error
	fail := func(reason string) (*domain.IPRiskObservation, domain.PlatformCapability, error) {
		cap.Reason = reason
		cap.FailureStage = stage
		return nil, cap, budgetErr
	}
	if execution == nil || execution.provider == nil {
		return fail("risk_provider_adapter_unavailable")
	}
	if exitIP == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, identity.DefaultCloudflareTraceURL, nil)
		if err != nil {
			return fail("identity_request_invalid")
		}
		resp, err := client.Do(req)
		if err != nil {
			return fail(platform.ResponseReason(err))
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			cap.Verdict = domain.VerdictRestricted
			return fail("rate_limited")
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusPaymentRequired ||
			(resp.StatusCode >= 300 && resp.StatusCode < 400) {
			cap.Verdict = domain.VerdictRestricted
			return fail("access_restricted")
		}
		if resp.StatusCode != http.StatusOK {
			return fail("identity_http_error")
		}
		body, err := readBoundedResponse(resp.Body, 16*1024)
		if err != nil {
			return fail("identity_response_invalid")
		}
		for _, line := range strings.Split(string(body), "\n") {
			key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
			if ok && key == "ip" {
				exitIP = strings.TrimSpace(value)
				break
			}
		}
	}
	ip := net.ParseIP(strings.TrimSpace(exitIP))
	if ip == nil {
		return fail("invalid_exit_identity")
	}
	exitIP = ip.String()
	digest := identity.ComputeIdentityDigest(exitIP, "", nil)
	input := iprisk.ProbeInput{IP: exitIP, Credential: execution.credential, Identity: domain.ExitIdentity{
		NodeLogicalID: node.LogicalID, ObservedAt: r.clock().UTC(), IdentityDigest: digest,
	}}
	stage = "risk_score"
	queryCtx, cancel := context.WithTimeout(ctx, execution.settings.PerRequestTimeout)
	defer cancel()
	bounded := iprisk.BoundedClient(client, execution.settings.MaxResponseBytes)
	operation := newRiskBudgetClient(queryCtx, bounded.Transport, r.riskBudget, execution.settings, r.clock)
	bounded.Transport = operation
	bounded.Timeout = execution.settings.PerRequestTimeout
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	candidate, providerErr := execution.provider.Probe(queryCtx, bounded, input)
	state := operation.Finish()
	budgetErr = state.storageError()
	if state.reserveFailed {
		return fail("risk_budget_storage_failed")
	}
	if state.exhausted {
		cap.Verdict = domain.VerdictSkipped
		return fail("risk_request_budget_exhausted")
	}
	if queryCtx.Err() != nil {
		return fail(platform.ResponseReason(queryCtx.Err()))
	}
	if state.incomplete {
		return fail("risk_candidate_unverified")
	}
	if errors.Is(providerErr, iprisk.ErrResponseTooLarge) {
		return fail("risk_response_too_large")
	}
	if providerErr != nil {
		if verdict, reason, ok := platform.PublicPageFailure(providerErr); ok {
			cap.Verdict = verdict
			return fail(reason)
		}
		return fail(platform.ResponseReason(providerErr))
	}
	if state.responseFailure != "" {
		return fail(state.responseFailure)
	}
	if state.responses == 0 || state.completed == 0 {
		return fail("risk_candidate_unverified")
	}
	if candidate == nil || candidate.Provider != execution.settings.Provider || candidate.ProviderSchemaVersion != execution.settings.SchemaVersion || strings.EqualFold(candidate.EvidenceDigest, digest) {
		return fail("risk_candidate_invalid")
	}
	scored := candidate.Status == domain.IPRiskStatusAvailable && candidate.Score != nil
	typeOnly := candidate.Status == domain.IPRiskStatusUnknown && candidate.Score == nil &&
		(candidate.NetworkClass != domain.NetworkClassUnknown || len(candidate.AnonymizerTraits) > 0 &&
			!(len(candidate.AnonymizerTraits) == 1 && candidate.AnonymizerTraits[0] == domain.TraitUnknown))
	if !scored && !typeOnly {
		return fail("risk_candidate_invalid")
	}
	// Opaque files may contain several secret fields. Do not persist adapter
	// free text: only typed score/traits and safe, fixed runner reasons survive.
	if candidate.RawSummary != "" {
		return fail("risk_candidate_invalid")
	}
	if _, ok := state.bodyDigests[strings.ToLower(candidate.EvidenceDigest)]; !ok {
		return fail("risk_candidate_invalid")
	}
	// Validate the actual projection before making the score visible to any
	// consumer. Only a subsequent repository failure is a result-save error.
	projection := *candidate
	projection.ObservedAt = r.clock().UTC()
	projection.ExpiresAt = projection.ObservedAt.Add(24 * time.Hour)
	risk, err := projection.ToObservation(node.LogicalID, digest, projection.EvidenceDigest)
	if err != nil {
		return fail("risk_candidate_invalid")
	}
	if risk.Score == nil {
		cap.Verdict, cap.Reason = domain.VerdictUnknown, "risk_score_unavailable"
	} else {
		cap.Verdict, cap.Reason = domain.VerdictAvailable, "risk_provider_scored"
		cap.RiskScore = strconv.Itoa(*risk.Score)
	}
	return risk, cap, budgetErr
}
