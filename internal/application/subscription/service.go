// Package subscription provides subscription management use cases.
package subscription

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
)

const (
	defaultRefreshIntervalSeconds = 86400
	defaultTimeoutSeconds         = 30
	defaultMaxResponseBytes       = 10 * 1024 * 1024
)

// CreateSubscriptionCommand defines the mutable configuration accepted when creating a subscription.
type CreateSubscriptionCommand struct {
	Name               string
	SourceURLSecretRef string
	Enabled            bool
	Prefix             string
	RefreshPolicy      domain.RefreshPolicy
	Config             domain.SubscriptionConfig
	RequestID          string
	ActorKind          domain.ActorKind
}

// UpdateSubscriptionCommand defines a partial update of mutable subscription configuration.
type UpdateSubscriptionCommand struct {
	ID                 string
	Revision           string
	Name               *string
	SourceURLSecretRef *string
	Enabled            *bool
	IsPrimary          *bool
	UserInfo           *string
	Prefix             *string
	RefreshPolicy      *domain.RefreshPolicyPatch
	Config             *domain.SubscriptionConfig
	ConfigPatch        *domain.SubscriptionConfigPatch
	RequestID          string
	ActorKind          domain.ActorKind
}

// DeleteSubscriptionCommand identifies a subscription for deletion.
type DeleteSubscriptionCommand struct {
	ID        string
	RequestID string
	ActorKind domain.ActorKind
}

// ToggleSubscriptionCommand changes a subscription enabled state with optimistic concurrency.
type ToggleSubscriptionCommand struct {
	ID        string
	Revision  string
	Enabled   bool
	RequestID string
	ActorKind domain.ActorKind
}

// GetSubscriptionQuery identifies one subscription.
type GetSubscriptionQuery struct {
	ID string
}

// ListSubscriptionsQuery supplies the supported subscription filters.
type ListSubscriptionsQuery struct {
	Page        int
	PageSize    int
	EnabledOnly bool
	SearchText  string
}

// SubscriptionView is the API-safe representation of a subscription.
type SubscriptionView struct {
	SourceKind         domain.SubscriptionSourceKind      `json:"source_kind"`
	LastAttempt        *domain.SubscriptionFetchSummary   `json:"last_attempt"`
	AppliedSnapshot    *domain.SubscriptionFetchSummary   `json:"applied_snapshot"`
	RefreshActivity    domain.SubscriptionRefreshActivity `json:"refresh_activity"`
	ID                 string                             `json:"id"`
	Name               string                             `json:"name"`
	SourceURLSecretRef string                             `json:"source_url_secret_ref"`
	Enabled            bool                               `json:"enabled"`
	IsPrimary          bool                               `json:"is_primary"`
	UserInfo           string                             `json:"userinfo,omitempty"`
	Prefix             string                             `json:"prefix,omitempty"`
	RefreshPolicy      domain.RefreshPolicy               `json:"refresh_policy"`
	Config             domain.SubscriptionConfig          `json:"config"`
	Revision           string                             `json:"revision"`
	CreatedAt          string                             `json:"created_at"`
	UpdatedAt          string                             `json:"updated_at"`
	LastRefreshedAt    *string                            `json:"last_refreshed_at"`
	LastRefreshOutcome *string                            `json:"last_refresh_outcome,omitempty"`
	NodeCount          int                                `json:"node_count"`
	SourceNodeCount    int                                `json:"source_node_count"`
	CountsScope        string                             `json:"counts_scope"`
}

// ListResult is a page of API-safe subscriptions.
type ListResult struct {
	Items    []SubscriptionView
	Page     int
	PageSize int
	Total    int
}

// Reconciler 定义将远程订阅内容对齐至节点台账的执行契约
type Reconciler interface {
	RefreshSubscription(ctx context.Context, subID string, req domain.RefreshRequest) (*inventory.ReconcileResult, error)
}

// ReconcileSummary 描述刷新完成后的数据摘要
type ReconcileSummary struct {
	FetchID        string `json:"fetch_id"`
	SubscriptionID string `json:"subscription_id"`
	Outcome        string `json:"outcome"`
	ParsedCount    int    `json:"parsed_count"`
	ValidCount     int    `json:"valid_count"`
	ErrorCount     *int   `json:"error_count"`
	FilteredCount  *int   `json:"filtered_count"`
	NoticesCount   *int   `json:"notices_count"`
	ConflictsCount *int   `json:"conflicts_count"`
	RedactedError  string `json:"redacted_error,omitempty"`
	RefreshedAt    string `json:"refreshed_at,omitempty"`
}

// Option 支持可选配置订阅服务
type Option func(*Service)

// WithReconciler 注入对齐执行器契约实现
func WithReconciler(r Reconciler) Option {
	return func(s *Service) {
		s.reconciler = r
	}
}

// Service orchestrates subscription commands and append-only audit events.
type Service struct {
	subscriptions     domain.SubscriptionRepository
	audit             domain.AuditRepository
	reconciler        Reconciler
	mu                sync.Mutex
	refreshMu         sync.Mutex
	refreshing        map[string]bool
	refreshActivities map[string]domain.SubscriptionRefreshActivity
}

// NewService constructs a subscription service from its domain ports.
func NewService(subscriptions domain.SubscriptionRepository, audit domain.AuditRepository, opts ...Option) *Service {
	s := &Service{subscriptions: subscriptions, audit: audit, refreshing: map[string]bool{}, refreshActivities: map[string]domain.SubscriptionRefreshActivity{}}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// SetReconciler 动态设置或更新对齐执行器
func (s *Service) SetReconciler(r Reconciler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reconciler = r
}

// Create validates and persists a new subscription with UUIDv7 identity and revision.
func (s *Service) Create(ctx context.Context, command CreateSubscriptionCommand) (SubscriptionView, error) {
	if err := validateConfig(command.Config); err != nil {
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.create")
		return SubscriptionView{}, err
	}
	if command.RefreshPolicy.FetchRoute == "" {
		command.RefreshPolicy.FetchRoute = domain.FetchRouteInherit
	}
	if err := validateCreate(command); err != nil {
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.create")
		return SubscriptionView{}, err
	}

	sub := domain.Subscription{
		SourceKind:         domain.SubscriptionSourceRemote,
		ID:                 domain.MustNewUUIDv7(),
		Name:               strings.TrimSpace(command.Name),
		SourceURLSecretRef: strings.TrimSpace(command.SourceURLSecretRef),
		Enabled:            command.Enabled,
		Prefix:             command.Prefix,
		RefreshPolicy:      normalizedPolicy(command.RefreshPolicy),
		Config:             normalizedConfig(command.Config),
		Revision:           domain.MustNewUUIDv7(),
		CreatedAt:          domain.NowUTC(),
		UpdatedAt:          domain.NowUTC(),
	}
	if err := s.subscriptions.Create(ctx, &sub); err != nil {
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.create")
		return SubscriptionView{}, err
	}
	if err := s.record(ctx, command.ActorKind, command.RequestID, "subscription.create", domain.AuditResultSuccess); err != nil {
		return SubscriptionView{}, err
	}
	return redact(sub), nil
}

// Update applies a version-checked subscription update and issues a new revision.
func (s *Service) Update(ctx context.Context, command UpdateSubscriptionCommand) (SubscriptionView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sub, err := s.subscriptions.GetByID(ctx, command.ID)
	if err != nil {
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
		return SubscriptionView{}, err
	}
	if sub.SourceKind == domain.SubscriptionSourceManual {
		if command.SourceURLSecretRef != nil || command.RefreshPolicy != nil || command.UserInfo != nil || (command.IsPrimary != nil && *command.IsPrimary) || (command.Config != nil && (command.Config.CronSchedule != "" || command.Config.AutoTest)) || (command.ConfigPatch != nil && (command.ConfigPatch.CronSchedule != nil || command.ConfigPatch.AutoTest != nil)) {
			return SubscriptionView{}, domain.NewValidationError("manual_source_remote_operation", "Manual subscriptions do not support remote source settings")
		}
	}
	if strings.TrimSpace(command.Revision) == "" || command.Revision != sub.Revision {
		err = domain.NewConflictError("revision_conflict", "subscription revision does not match")
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
		return SubscriptionView{}, err
	}
	if command.Name != nil && strings.TrimSpace(*command.Name) == "" {
		err = domain.NewValidationError("invalid_subscription_name", "subscription name is required")
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
		return SubscriptionView{}, err
	}
	if command.SourceURLSecretRef != nil && strings.TrimSpace(*command.SourceURLSecretRef) == "" {
		err = domain.NewValidationError("invalid_source_url_secret_ref", "source URL secret reference is required")
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
		return SubscriptionView{}, err
	}
	if command.Name != nil {
		sub.Name = strings.TrimSpace(*command.Name)
	}
	if command.SourceURLSecretRef != nil {
		sub.SourceURLSecretRef = strings.TrimSpace(*command.SourceURLSecretRef)
	}
	if command.Enabled != nil {
		sub.Enabled = *command.Enabled
	}
	if command.IsPrimary != nil {
		sub.IsPrimary = *command.IsPrimary
	}
	if command.UserInfo != nil {
		sub.UserInfo = *command.UserInfo
	}
	if command.RefreshPolicy != nil {
		policy := command.RefreshPolicy.ApplyTo(sub.RefreshPolicy)
		if err := policy.Validate(); err != nil {
			s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
			return SubscriptionView{}, err
		}
		sub.RefreshPolicy = normalizedPolicy(policy)
	}
	if command.ConfigPatch != nil {
		if err := sub.Config.ApplyPatch(command.ConfigPatch); err != nil {
			s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
			return SubscriptionView{}, err
		}
		if err := validateConfig(sub.Config); err != nil {
			s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
			return SubscriptionView{}, err
		}
		sub.Config = normalizedConfig(sub.Config)
	} else if command.Config != nil {
		if err := validateConfig(*command.Config); err != nil {
			s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
			return SubscriptionView{}, err
		}
		sub.Config = normalizedConfig(*command.Config)
	}

	if command.Prefix != nil {
		sub.Prefix = *command.Prefix
	}
	sub.Revision = domain.MustNewUUIDv7()
	sub.UpdatedAt = domain.NowUTC()
	if err := s.subscriptions.Update(ctx, sub); err != nil {
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.update")
		return SubscriptionView{}, err
	}
	if err := s.record(ctx, command.ActorKind, command.RequestID, "subscription.update", domain.AuditResultSuccess); err != nil {
		return SubscriptionView{}, err
	}
	return redact(*sub), nil
}

// Delete removes a subscription, cascades its node source associations, and deactivates orphan nodes.
func (s *Service) Delete(ctx context.Context, command DeleteSubscriptionCommand) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.subscriptions.Delete(ctx, command.ID); err != nil {
		s.recordFailure(ctx, command.ActorKind, command.RequestID, "subscription.delete")
		return err
	}
	return s.record(ctx, command.ActorKind, command.RequestID, "subscription.delete", domain.AuditResultSuccess)
}

// Toggle changes enabled state through the versioned update path.
func (s *Service) Toggle(ctx context.Context, command ToggleSubscriptionCommand) (SubscriptionView, error) {
	return s.Update(ctx, UpdateSubscriptionCommand{
		ID: command.ID, Revision: command.Revision, Enabled: &command.Enabled,
		RequestID: command.RequestID, ActorKind: command.ActorKind,
	})
}

// Get returns one API-safe subscription.
func (s *Service) Get(ctx context.Context, query GetSubscriptionQuery) (SubscriptionView, error) {
	sub, err := s.subscriptions.GetByID(ctx, query.ID)
	if err != nil {
		return SubscriptionView{}, err
	}
	view := redact(*sub)
	s.attachActivity(&view)
	return view, nil
}

// List returns a filtered, server-paginated page of API-safe subscriptions.
func (s *Service) List(ctx context.Context, query ListSubscriptionsQuery) (ListResult, error) {
	page := query.Page
	if page < 1 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	items, total, err := s.subscriptions.List(ctx, domain.SubscriptionFilter{
		Pagination: domain.Pagination{Page: page, PageSize: pageSize}, EnabledOnly: query.EnabledOnly, SearchText: strings.TrimSpace(query.SearchText),
	})
	if err != nil {
		return ListResult{}, err
	}
	views := make([]SubscriptionView, 0, len(items))
	for _, item := range items {
		view := redact(item)
		s.attachActivity(&view)
		views = append(views, view)
	}
	return ListResult{Items: views, Page: page, PageSize: pageSize, Total: total}, nil
}

// Refresh 执行真正的刷新并返回数据摘要
func (s *Service) Refresh(ctx context.Context, id, requestID string, actorKind domain.ActorKind) (*ReconcileSummary, error) {
	return s.refresh(ctx, id, requestID, actorKind, "", nil, time.Time{})
}

// RefreshKeyed scopes manual replay to the management actor. Target identity
// is checked at reservation, not folded into the key (different target = conflict).
func (s *Service) RefreshKeyed(ctx context.Context, id, requestID string, actorKind domain.ActorKind, key string) (*ReconcileSummary, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, domain.NewValidationError("missing_idempotency_key", "Idempotency-Key header is required")
	}
	digest := sha256.Sum256([]byte(string(actorKind) + "\x00" + key))
	return s.refresh(ctx, id, requestID, actorKind, fmt.Sprintf("%x", digest), nil, time.Time{})
}

func (s *Service) refresh(ctx context.Context, id, requestID string, actorKind domain.ActorKind, keyDigest string, scheduledAt *time.Time, lastAttempt time.Time) (*ReconcileSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.refreshMu.Lock()
	if s.refreshing[id] {
		s.refreshMu.Unlock()
		return nil, domain.NewConflictError("subscription_refresh_in_progress", "subscription is already refreshing")
	}
	if len(s.refreshing) >= 2 {
		s.refreshMu.Unlock()
		return nil, domain.NewConflictError("subscription_refresh_busy", "subscription refresh capacity reached")
	}
	s.refreshing[id] = true
	now, origin := domain.NowUTC(), "manual"
	if scheduledAt != nil {
		origin = "scheduled"
	}
	s.refreshActivities[id] = domain.SubscriptionRefreshActivity{State: "running", StartedAt: &now, Origin: &origin}
	s.refreshMu.Unlock()
	defer func() {
		s.refreshMu.Lock()
		delete(s.refreshing, id)
		delete(s.refreshActivities, id)
		s.refreshMu.Unlock()
	}()
	sub, err := s.subscriptions.GetByID(ctx, id)
	if err != nil {
		s.recordFailure(ctx, actorKind, requestID, "subscription.refresh.request_failed")
		return nil, err
	}
	if sub.SourceKind == domain.SubscriptionSourceManual {
		return nil, domain.NewValidationError("manual_source_remote_operation", "Manual subscriptions cannot be refreshed")
	}

	// Re-read due state after admission so a manual completion or configuration
	// edit between the scheduler scan and worker cannot cause a duplicate fetch.
	if scheduledAt != nil && !refreshDue(*sub, *scheduledAt, lastAttempt) {
		return nil, nil
	}
	s.mu.Lock()
	reconciler := s.reconciler
	s.mu.Unlock()
	if reconciler == nil {
		s.recordFailure(ctx, actorKind, requestID, "subscription.refresh.request_failed")
		return nil, domain.NewInternalError("subscription_reconciler_unavailable", "subscription refresh reconciler is unavailable")
	}

	result, err := reconciler.RefreshSubscription(ctx, id, domain.RefreshRequest{Actor: actorKind, RequestID: requestID, KeyDigest: keyDigest})
	if result == nil {
		if err == nil {
			err = domain.NewInternalError("refresh_outcome_unconfirmed", "refresh outcome unconfirmed")
		}
		// No terminal result was committed. A reservation may already exist;
		// do not label an unknown/rolled-back operation as an adopted failure.
		// Pre-dispatch request failures above have a distinct audit action.
		return nil, err
	}
	// Terminal attempts and their management audit have already committed.
	summary := &ReconcileSummary{
		FetchID:        result.FetchID,
		SubscriptionID: result.SubscriptionID,
		Outcome:        string(result.Outcome),
		ParsedCount:    result.NodesParsed,
		ValidCount:     result.NodesValid,
		ErrorCount:     result.NodesRejected,
		FilteredCount:  result.NodesFiltered,
		NoticesCount:   result.NodesNotices,
		ConflictsCount: result.NodesConflicts,
		RedactedError:  result.RedactedError,
		RefreshedAt:    result.FinishedAt.Format(time.RFC3339),
	}
	return summary, err
}

func validateConfig(config domain.SubscriptionConfig) error {
	if err := validateSchedule(config); err != nil {
		return err
	}
	if config.ProbePolicy != nil && config.ProbePolicy.Mode != "" {
		if err := config.ProbePolicy.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func normalizedConfig(cfg domain.SubscriptionConfig) domain.SubscriptionConfig {
	if cfg.ProbePolicy == nil || cfg.ProbePolicy.Mode == "" {
		cfg.ProbePolicy = &domain.SubscriptionProbePolicy{
			Mode: domain.ProbePolicyModeInherit,
		}
	} else if cfg.ProbePolicy.Mode != domain.ProbePolicyModeCustom {
		cfg.ProbePolicy.IntervalSeconds = nil
	}
	return cfg
}

func validateCreate(command CreateSubscriptionCommand) error {
	if strings.TrimSpace(command.Name) == "" {
		return domain.NewValidationError("invalid_subscription_name", "subscription name is required")
	}
	if strings.TrimSpace(command.SourceURLSecretRef) == "" {
		return domain.NewValidationError("invalid_source_url_secret_ref", "source URL secret reference is required")
	}
	return command.RefreshPolicy.Validate()
}

func normalizedPolicy(policy domain.RefreshPolicy) domain.RefreshPolicy {
	policy.UserAgentPolicy = domain.NormalizeSubscriptionUserAgent(policy.UserAgentPolicy)
	if policy.IntervalSeconds <= 0 {
		policy.IntervalSeconds = defaultRefreshIntervalSeconds
	}
	if policy.TimeoutSeconds <= 0 {
		policy.TimeoutSeconds = defaultTimeoutSeconds
	}
	if policy.MaxResponseBytes <= 0 {
		policy.MaxResponseBytes = defaultMaxResponseBytes
	}
	return policy
}

func redact(sub domain.Subscription) SubscriptionView {
	// Never echo malformed legacy identifiers, even on an unrelated edit.
	if domain.ValidateSubscriptionUserAgent(sub.RefreshPolicy.UserAgentPolicy) != nil {
		sub.RefreshPolicy.UserAgentPolicy = ""
	}
	sub.RefreshPolicy.UserAgentPolicy = domain.NormalizeSubscriptionUserAgent(sub.RefreshPolicy.UserAgentPolicy)
	scope := sub.CountsScope
	if scope == "" {
		scope = "enabled_subscriptions"
	}
	view := SubscriptionView{
		LastAttempt: sub.LastAttempt, AppliedSnapshot: sub.AppliedSnapshot, RefreshActivity: domain.SubscriptionRefreshActivity{State: "idle"},
		SourceKind: sub.SourceKind, ID: sub.ID, Name: sub.Name, SourceURLSecretRef: sub.SourceURLSecretRef, Enabled: sub.Enabled, IsPrimary: sub.IsPrimary, UserInfo: sub.UserInfo, Prefix: sub.Prefix, RefreshPolicy: sub.RefreshPolicy,
		Config: normalizedConfig(sub.Config), Revision: sub.Revision,
		CreatedAt: sub.CreatedAt.Format("2006-01-02T15:04:05Z07:00"), UpdatedAt: sub.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
		NodeCount:       sub.NodeCount,
		SourceNodeCount: sub.SourceNodeCount,
		CountsScope:     scope,
	}
	if sub.LastRefreshedAt != nil && !sub.LastRefreshedAt.IsZero() {
		refreshedStr := sub.LastRefreshedAt.Format("2006-01-02T15:04:05Z07:00")
		view.LastRefreshedAt = &refreshedStr
	}
	if sub.LastRefreshOutcome != nil && string(*sub.LastRefreshOutcome) != "" {
		outcomeStr := string(*sub.LastRefreshOutcome)
		view.LastRefreshOutcome = &outcomeStr
	}
	return view
}

func (s *Service) attachActivity(view *SubscriptionView) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if activity, ok := s.refreshActivities[view.ID]; ok {
		view.RefreshActivity = activity
	}
}

func (s *Service) record(ctx context.Context, actor domain.ActorKind, requestID, action string, result domain.AuditResult) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Record(ctx, &domain.AuditEvent{ID: domain.MustNewUUIDv7(), ActorKind: actor, RequestID: requestID, Action: action, Result: result, CreatedAt: domain.NowUTC()})
}

func (s *Service) recordFailure(ctx context.Context, actor domain.ActorKind, requestID, action string) {
	_ = s.record(ctx, actor, requestID, action, domain.AuditResultFailure)
}
