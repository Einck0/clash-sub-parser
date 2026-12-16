package inventory

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

// Only project known codes, never a wrapped transport error, URL, response,
// request header or arbitrary domain details into the audit or API.
func subscriptionFailure(err error, resp *fetch.Response) *domain.SubscriptionFailure {
	code, reason, stage, status := "fetch_failed", "network_error", "connect", 0
	category := domain.CategoryInternal
	if de, ok := domain.AsDomainError(err); ok {
		code, category = de.Code, de.Category
		reason = code
		switch code {
		case "fetch_failed":
			reason = de.Details["reason_code"]
			switch reason {
			case "tls_handshake_timeout", "tls_handshake_failed", "tls_certificate_failed":
				stage = "tls"
			case "dns_resolution_failed":
				stage = "dns"
			case "network_timeout", "connection_refused", "network_error":
			default:
				reason = "network_error"
			}
			if de.Details["stage"] == "proxy_connect" {
				stage = "proxy_connect"
			}
		case "fetch_timeout":
			stage = "connect"
		case "http_error":
			stage = "http"
			status, _ = strconv.Atoi(de.Details["http_status"])
		case "invalid_fetch_status":
			stage, reason = "http", "http_error"
			if resp != nil {
				status = resp.StatusCode
			}
		case "dns_resolution_failed", "proxy_dns_resolution_failed":
			stage = "dns"
		case "no_supported_nodes":
			stage, reason = "parse", "parse_failed"
		case "empty_subscription", "parse_failed", "filtered_all", "no_valid_nodes":
			stage = "parse"
		case "subscription_content_too_large", "decompression_limit_exceeded":
			stage, reason = "body", "response_too_large"
		case "invalid_gzip":
			stage, reason = "body", "decompression_failed"
		case "empty_subscription_content", "read_error", "response_too_large", "decompression_failed":
			stage = "body"
		case "invalid_request", "invalid_ip", "missing_scheme":
			stage, reason = "policy", "invalid_url"
		case "nil_fetch_response", "fetch_settings_failed", "invalid_subscription_fetch":
			stage, reason = "fetch", "fetch_failed"
		default:
			stage = "policy"
			if safe, _ := domain.SafeFetchReason(code, 0); safe == "" {
				code, reason, category = "fetch_failed", "fetch_failed", domain.CategoryInternal
			}
		}
	} else if errors.Is(err, context.DeadlineExceeded) {
		code, reason = "fetch_timeout", "fetch_timeout"
	}
	reason, status = domain.SafeFetchReason(reason, status)
	message := "Subscription refresh failed"
	if status != 0 {
		message = fmt.Sprintf("Subscription provider returned HTTP %d", status)
	}
	if reason == "empty_subscription_content" {
		message = "subscription content is empty"
	}
	cause := domain.NewDomainError(code, message, category)
	cause.Details = map[string]string{"stage": stage, "reason_code": reason}
	return &domain.SubscriptionFailure{Cause: cause, ReasonCode: reason, HTTPStatus: status}
}

// Failed candidates never enter retention or publish a generation. The same
// revision and admission fence applies even if the transport timed out.
func (s *Service) failAttempt(ctx context.Context, sub *domain.Subscription, admission sqlite.RefreshAdmission, started time.Time, failure *domain.SubscriptionFailure, action, diagnostic, digest string, counts reconcileCounts) (*ReconcileResult, error) {
	finished := domain.NowUTC()
	if diagnostic == "" {
		diagnostic = fetch.RedactError(failure)
	}
	record := domain.SubscriptionFetch{
		ID:             domain.MustNewUUIDv7(),
		SubscriptionID: sub.ID,
		StartedAt:      started,
		FinishedAt:     &finished,
		Outcome:        domain.FetchOutcomeFailed,
		ContentDigest:  digest,
		RedactedError:  diagnostic,
		NodesParsed:    counts.parsed,
		NodesValid:     counts.valid,
		NodesRejected:  &counts.rejected,
		NodesFiltered:  &counts.filtered,
		NodesNotices:   &counts.notices,
		NodesConflicts: &counts.conflicts,
		ReasonCode:     failure.ReasonCode,
		HTTPStatus:     failure.HTTPStatus,
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
	}
	receipt := domain.RefreshReceipt{ContentDigest: digest, Attempt: domain.SubscriptionFetchSummary{FetchID: record.ID, FinishedAt: &finished, StartedAt: started, Outcome: record.Outcome, ParsedCount: counts.parsed, ValidCount: counts.valid, ErrorCount: record.NodesRejected, FilteredCount: record.NodesFiltered, NoticesCount: record.NodesNotices, ConflictsCount: record.NodesConflicts, SourceRevision: &sub.Revision, ReasonCode: failure.ReasonCode, HTTPStatus: failure.HTTPStatus}, Diagnostic: diagnostic, Failure: failure}
	if err := sqlite.RecordFailedSubscriptionAttempt(ctx, s.db, &record, sub.Revision, admission, receipt); err != nil {
		if action == "subscription.fetch.failed" {
			return nil, fmt.Errorf("persist failed fetch: %w", err)
		}
		return nil, fmt.Errorf("persist failed parse: %w", err)
	}
	if s.auditRepo != nil {
		_ = s.auditRepo.Record(ctx, &domain.AuditEvent{ID: domain.MustNewUUIDv7(), ActorKind: domain.ActorKindSystem, Action: action, RedactedSummary: diagnostic, Result: domain.AuditResultFailure, CreatedAt: finished})
	}
	return resultFromReceipt(sub.ID, receipt)
}
