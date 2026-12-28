// Package publication provides configuration previews and live subscription generation.
package publication

import (
	"errors"

	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
)

var (
	// ErrUnauthorized indicates the provided subscription link token is missing or invalid.
	ErrUnauthorized = errors.New("invalid or missing subscription link token")

	// ErrUnsupportedTarget indicates the requested compiler target is unknown or invalid.
	ErrUnsupportedTarget = errors.New("unsupported compiler target")

	// ErrLinkRevoked indicates the subscription link has been explicitly revoked.
	ErrLinkRevoked = errors.New("subscription link has been revoked")

	// ErrLinkNotFound indicates the subscription link was not found.
	ErrLinkNotFound = errors.New("subscription link not found")

	// ErrTokenAmbiguous indicates both query and header Bearer tokens were provided.
	ErrTokenAmbiguous = errors.New("token query and bearer header are ambiguous")

	// ErrOverrideParamsRejected indicates forbidden configuration override parameters were provided.
	ErrOverrideParamsRejected = errors.New("override parameters rejected")

	// ErrRateLimitExceeded indicates generation concurrency limit has been reached.
	ErrRateLimitExceeded = errors.New("generation concurrency limit exceeded")
)

// PreflightDiagnostic describes a safe, actionable publication admission finding.
type PreflightDiagnostic struct {
	Severity resolver.DiagnosticSeverity `json:"severity"`
	Code     string                      `json:"code"`
	Message  string                      `json:"message"`
	Target   string                      `json:"target,omitempty"`
}

// PreflightResult contains the diagnostics evaluated before generation.
type PreflightResult struct {
	Allowed        bool                  `json:"allowed"`
	Target         domain.CompilerTarget `json:"target"`
	Diagnostics    []PreflightDiagnostic `json:"diagnostics,omitempty"`
	PolicyRevision string                `json:"policy_revision,omitempty"`
	SnapshotDigest string                `json:"snapshot_digest,omitempty"`
}

// PreflightCommand contains parameters for evaluating read-only diagnostics.
type PreflightCommand struct {
	Target                         domain.CompilerTarget            `json:"target"`
	RevisionID                     string                           `json:"revision_id,omitempty"`
	PruneUnavailableOptionalGroups bool                             `json:"prune_unavailable_optional_groups,omitempty"`
	OmitUnavailableOptionalGroups  bool                             `json:"omit_unavailable_optional_groups,omitempty"`
	Snapshot                       *resolver.ResolvedPolicySnapshot `json:"-"`
	ActorKind                      domain.ActorKind                 `json:"-"`
	RequestID                      string                           `json:"-"`
}

// PreflightError indicates that the resolved snapshot cannot be exported safely.
type PreflightError struct {
	Result PreflightResult
}

func (e *PreflightError) Error() string {
	return "publication preflight rejected"
}

func (e *PreflightError) Unwrap() error {
	return domain.NewConflictError("publication_preflight_rejected", "publication preflight rejected")
}

// CapabilityValidationError 表示自动目标投影后剩余拓扑仍不可用，附带完整诊断。
type CapabilityValidationError struct {
	Code        string                          `json:"code"`
	Message     string                          `json:"message"`
	Diagnostics []compiler.CapabilityDiagnostic `json:"diagnostics"`
}

func (e *CapabilityValidationError) Error() string {
	return e.Message
}

func (e *CapabilityValidationError) As(target any) bool {
	if de, ok := target.(**domain.DomainError); ok {
		*de = domain.NewValidationError(e.Code, e.Message)
		return true
	}
	return false
}

// PreviewQuery defines parameters for previewing compiled output from a resolved snapshot.
type PreviewQuery struct {
	Target                         domain.CompilerTarget            `json:"target"`
	RevisionID                     string                           `json:"revision_id,omitempty"`
	PruneUnavailableOptionalGroups bool                             `json:"prune_unavailable_optional_groups,omitempty"`
	OmitUnavailableOptionalGroups  bool                             `json:"omit_unavailable_optional_groups,omitempty"`
	Snapshot                       *resolver.ResolvedPolicySnapshot `json:"-"`
	ActorKind                      domain.ActorKind                 `json:"-"`
	RequestID                      string                           `json:"-"`
}

// PreviewResult contains rendered configuration content, digests, and diagnostics for preview.
type PreviewResult struct {
	Target         domain.CompilerTarget       `json:"target"`
	SnapshotDigest string                      `json:"snapshot_digest"`
	ContentDigest  string                      `json:"content_digest"`
	Content        []byte                      `json:"content"`
	ContentType    string                      `json:"content_type"`
	Filename       string                      `json:"filename"`
	Manifest       domain.PublicationManifest  `json:"manifest"`
	Diagnostics    []resolver.Diagnostic       `json:"diagnostics"`
	FilterCounts   *resolver.FilterLayerCounts `json:"filter_counts,omitempty"`
}

// artifactPipelineConfig encapsulates target-aware compilation parameters for artifact generation.
type artifactPipelineConfig struct {
	pruneUnavailableOptionalGroups bool
}

// Artifact holds compiled bytes and metadata for the current request.
type Artifact struct {
	Target         domain.CompilerTarget         `json:"target"`
	Content        []byte                        `json:"-"`
	ContentType    string                        `json:"content_type"`
	Filename       string                        `json:"filename"`
	ContentDigest  string                        `json:"content_digest"`
	SnapshotDigest string                        `json:"snapshot_digest"`
	UserInfo       string                        `json:"userinfo,omitempty"`
	ExcludedNodes  []domain.ManifestExcludedNode `json:"excluded_nodes"`
	Manifest       *domain.PublicationManifest   `json:"manifest,omitempty"`
}

// CreateSubscriptionLinkCommand defines parameters for creating or idempotently ensuring a default link.
type CreateSubscriptionLinkCommand struct {
	Label     string                `json:"label"`
	Target    domain.CompilerTarget `json:"target"`
	IsDefault bool                  `json:"is_default"`
	ActorKind domain.ActorKind      `json:"-"`
	RequestID string                `json:"-"`
}

// CheckSubscriptionLinkResult holds live generation diagnostics evaluated without side-effects.
type CheckSubscriptionLinkResult struct {
	ID            string                `json:"id"`
	Target        domain.CompilerTarget `json:"target"`
	Allowed       bool                  `json:"allowed"`
	Diagnostics   []PreflightDiagnostic `json:"diagnostics,omitempty"`
	AsOf          string                `json:"as_of"`
	ContentDigest string                `json:"content_digest,omitempty"`
	NodeCount     int                   `json:"node_count"`
	Message       string                `json:"message,omitempty"`
}
