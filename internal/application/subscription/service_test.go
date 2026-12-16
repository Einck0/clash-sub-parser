package subscription_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
)

type memorySubscriptions struct {
	mu    sync.Mutex
	items map[string]domain.Subscription
}

func (r *memorySubscriptions) GetByID(_ context.Context, id string) (*domain.Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sub, ok := r.items[id]
	if !ok {
		return nil, domain.NewNotFoundError("subscription_not_found", "subscription not found")
	}
	return &sub, nil
}

func (r *memorySubscriptions) GetPrimary(_ context.Context) (*domain.Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, sub := range r.items {
		if sub.IsPrimary && sub.Enabled {
			return &sub, nil
		}
	}
	return nil, nil
}

func (r *memorySubscriptions) List(_ context.Context, filter domain.SubscriptionFilter) ([]domain.Subscription, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	items := make([]domain.Subscription, 0, len(r.items))
	for _, sub := range r.items {
		if filter.EnabledOnly && !sub.Enabled {
			continue
		}
		items = append(items, sub)
	}
	return items, len(items), nil
}

func (r *memorySubscriptions) Create(_ context.Context, sub *domain.Subscription) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[sub.ID] = *sub
	return nil
}

func (r *memorySubscriptions) Update(_ context.Context, sub *domain.Subscription) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[sub.ID]; !ok {
		return domain.NewNotFoundError("subscription_not_found", "subscription not found")
	}
	r.items[sub.ID] = *sub
	return nil
}

func (r *memorySubscriptions) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[id]; !ok {
		return domain.NewNotFoundError("subscription_not_found", "subscription not found")
	}
	delete(r.items, id)
	return nil
}

type memoryAudit struct {
	mu     sync.Mutex
	events []domain.AuditEvent
}

func (r *memoryAudit) Record(_ context.Context, event *domain.AuditEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, *event)
	return nil
}

func (r *memoryAudit) List(context.Context, domain.AuditFilter) ([]domain.AuditEvent, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.events, len(r.events), nil
}

func TestServiceCreatesRedactedSubscriptionAndAudits(t *testing.T) {
	repo := &memorySubscriptions{items: make(map[string]domain.Subscription)}
	audit := &memoryAudit{}
	service := subscription.NewService(repo, audit)

	created, err := service.Create(context.Background(), subscription.CreateSubscriptionCommand{
		Name:               "Primary source",
		SourceURLSecretRef: "secret://subscriptions/primary?token=do-not-leak",
		Enabled:            true,
		RefreshPolicy: domain.RefreshPolicy{
			IntervalSeconds: 3600,
			TimeoutSeconds:  30,
		},
		RequestID: "req-create",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if !domain.IsValidUUIDv7(created.ID) || !domain.IsValidUUIDv7(created.Revision) {
		t.Fatalf("Create() must produce UUIDv7 id/revision: %#v", created)
	}
	if created.SourceURLSecretRef != "secret://subscriptions/primary?token=do-not-leak" {
		t.Fatalf("Create() unexpected SourceURLSecretRef: %#v", created)
	}
	if len(audit.events) != 1 || audit.events[0].Action != "subscription.create" || audit.events[0].Result != domain.AuditResultSuccess {
		t.Fatalf("Create() audit events = %#v", audit.events)
	}
}

func TestServiceRejectsStaleRevisionAndAllowsDisabledRefresh(t *testing.T) {
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		"0191e4a0-0000-7000-8000-000000000001": {
			ID: "0191e4a0-0000-7000-8000-000000000001", Name: "Disabled source", SourceURLSecretRef: "secret://subscriptions/disabled", Revision: "0191e4a0-0000-7000-8000-000000000002", Enabled: false,
		},
	}}
	mock := &mockReconciler{returnResult: &inventory.ReconcileResult{Outcome: domain.FetchOutcomeSuccess}}
	service := subscription.NewService(repo, &memoryAudit{}, subscription.WithReconciler(mock))

	name := "Updated"
	_, err := service.Update(context.Background(), subscription.UpdateSubscriptionCommand{
		ID:       "0191e4a0-0000-7000-8000-000000000001",
		Revision: "0191e4a0-0000-7000-8000-000000000009",
		Name:     &name,
	})
	var conflict *domain.DomainError
	if !errors.As(err, &conflict) || conflict.Category != domain.CategoryConflict {
		t.Fatalf("Update() error = %v, want conflict", err)
	}

	summary, err := service.Refresh(context.Background(), "0191e4a0-0000-7000-8000-000000000001", "req-refresh", domain.ActorKindAdmin)
	if err != nil {
		t.Fatalf("Refresh() error = %v, want success on disabled subscription", err)
	}
	if summary == nil || summary.Outcome != "success" {
		t.Fatalf("Refresh() summary = %#v, want success", summary)
	}
}

func TestServiceRejectsOneOfTwoConcurrentSameRevisionUpdates(t *testing.T) {
	initialRevision := "0191e4a0-0000-7000-8000-000000000002"
	subID := "0191e4a0-0000-7000-8000-000000000001"
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		subID: {
			ID:                 subID,
			Name:               "Concurrent source",
			SourceURLSecretRef: "secret://subscriptions/concurrent",
			Revision:           initialRevision,
			Enabled:            true,
		},
	}}
	audit := &memoryAudit{}
	service := subscription.NewService(repo, audit)

	const n = 2
	start := make(chan struct{})
	type res struct {
		view subscription.SubscriptionView
		err  error
	}
	results := make(chan res, n)

	for i := 0; i < n; i++ {
		go func(idx int) {
			<-start
			name := "Updated Name"
			view, err := service.Update(context.Background(), subscription.UpdateSubscriptionCommand{
				ID:        subID,
				Revision:  initialRevision,
				Name:      &name,
				RequestID: "req-concurrent",
				ActorKind: domain.ActorKindAdmin,
			})
			results <- res{view: view, err: err}
		}(i)
	}

	close(start)

	var successes, conflicts int
	for i := 0; i < n; i++ {
		r := <-results
		if r.err == nil {
			successes++
		} else {
			var conflict *domain.DomainError
			if errors.As(r.err, &conflict) && conflict.Category == domain.CategoryConflict {
				conflicts++
			}
		}
	}

	if successes != 1 || conflicts != 1 {
		t.Fatalf("expected 1 success and 1 conflict, got %d successes and %d conflicts", successes, conflicts)
	}
}

type mockReconciler struct {
	mu           sync.Mutex
	lastSubID    string
	request      domain.RefreshRequest
	returnResult *inventory.ReconcileResult
	returnErr    error
}

func (m *mockReconciler) RefreshSubscription(_ context.Context, subID string, req domain.RefreshRequest) (*inventory.ReconcileResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastSubID = subID
	m.request = req
	return m.returnResult, m.returnErr
}

func TestRefreshKeyScopesAndHashesOnlyTheActorAndClientKey(t *testing.T) {
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		"source": {ID: "source"}, "other": {ID: "other"},
	}}
	mock := &mockReconciler{returnResult: &inventory.ReconcileResult{Outcome: domain.FetchOutcomeSuccess}}
	service := subscription.NewService(repo, nil, subscription.WithReconciler(mock))
	if _, err := service.RefreshKeyed(context.Background(), "source", "request-a", domain.ActorKindAdmin, ""); err == nil || mock.lastSubID != "" {
		t.Fatal("missing key reached the reconciler")
	}
	const rawKey = "synthetic-client-key"
	if _, err := service.RefreshKeyed(context.Background(), "source", "request-a", domain.ActorKindAdmin, rawKey); err != nil {
		t.Fatal(err)
	}
	first := mock.request.KeyDigest
	expected := sha256.Sum256([]byte(string(domain.ActorKindAdmin) + "\x00" + rawKey))
	if first != fmt.Sprintf("%x", expected) || strings.Contains(first, rawKey) {
		t.Fatal("raw client key was not scoped and hashed")
	}
	if _, err := service.RefreshKeyed(context.Background(), "other", "request-b", domain.ActorKindAdmin, rawKey); err != nil {
		t.Fatal(err)
	}
	if mock.request.KeyDigest != first || mock.request.RequestID != "request-b" {
		t.Fatal("target or request ID hid same-key target conflicts from persistence")
	}
	if _, err := service.RefreshKeyed(context.Background(), "source", "request-c", domain.ActorKindSystem, rawKey); err != nil {
		t.Fatal(err)
	}
	if mock.request.KeyDigest == first {
		t.Fatal("distinct management actor scopes collided")
	}
}

func TestRefreshUnconfirmedResultDoesNotAuditAdoptionFailure(t *testing.T) {
	repo := &memorySubscriptions{items: map[string]domain.Subscription{"source": {ID: "source"}}}
	audit := &memoryAudit{}
	mock := &mockReconciler{returnErr: domain.NewInternalError("synthetic_transaction_failure", "synthetic transaction failure")}
	service := subscription.NewService(repo, audit, subscription.WithReconciler(mock))
	for range 2 {
		if summary, err := service.RefreshKeyed(context.Background(), "source", "request", domain.ActorKindAdmin, "same-key"); err == nil || summary != nil {
			t.Fatalf("unconfirmed result fabricated success: %+v %v", summary, err)
		}
	}
	if len(audit.events) != 0 {
		t.Fatalf("unknown operation created terminal audit: %+v", audit.events)
	}
	// A failure before dispatch is an independently auditable request failure,
	// not a statement that a candidate was adopted or a failed slot committed.
	service.SetReconciler(nil)
	if _, err := service.Refresh(context.Background(), "source", "pre-dispatch", domain.ActorKindAdmin); err == nil {
		t.Fatal("missing reconciler succeeded")
	}
	if len(audit.events) != 1 || audit.events[0].Action != "subscription.refresh.request_failed" || audit.events[0].Result != domain.AuditResultFailure || audit.events[0].RequestID != "pre-dispatch" {
		t.Fatalf("request failure audit not distinguished: %+v", audit.events)
	}
}

func TestSubscriptionRefreshInvokesReconcilerSuccessfully(t *testing.T) {
	subID := "0191e4a0-0000-7000-8000-000000000001"
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		subID: {
			ID:                 subID,
			Name:               "Active source",
			SourceURLSecretRef: "secret://subscriptions/active",
			Revision:           "0191e4a0-0000-7000-8000-000000000002",
			Enabled:            true,
		},
	}}
	audit := &memoryAudit{}
	mock := &mockReconciler{
		returnResult: &inventory.ReconcileResult{
			FetchID:        "0191e4a0-fetch-7000-8000-000000000003",
			SubscriptionID: subID,
			Outcome:        domain.FetchOutcomeSuccess,
			NodesParsed:    42,
			NodesValid:     40,
		},
	}
	service := subscription.NewService(repo, audit, subscription.WithReconciler(mock))

	summary, err := service.Refresh(context.Background(), subID, "req-refresh-ok", domain.ActorKindAdmin)
	if err != nil {
		t.Fatalf("Refresh() unexpected error = %v", err)
	}
	if summary == nil {
		t.Fatalf("Refresh() returned nil summary")
	}
	if mock.lastSubID != subID {
		t.Fatalf("mock lastSubID = %s, want %s", mock.lastSubID, subID)
	}
	if summary.FetchID != "0191e4a0-fetch-7000-8000-000000000003" {
		t.Fatalf("summary.FetchID = %s, want 0191e4a0-fetch-7000-8000-000000000003", summary.FetchID)
	}
	if summary.Outcome != "success" {
		t.Fatalf("summary.Outcome = %s, want success", summary.Outcome)
	}
	if summary.ParsedCount != 42 || summary.ValidCount != 40 {
		t.Fatalf("summary nodes = (%d, %d), want (42, 40)", summary.ParsedCount, summary.ValidCount)
	}
	if summary.RefreshedAt == "" {
		t.Fatalf("summary.RefreshedAt is empty")
	}

	if mock.request.RequestID != "req-refresh-ok" || mock.request.Actor != domain.ActorKindAdmin || len(audit.events) != 0 {
		t.Fatal("refresh audit must be delegated once to the commit owner")
	}
}

func TestSubscriptionRefreshReconcilerFailure(t *testing.T) {
	subID := "0191e4a0-0000-7000-8000-000000000001"
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		subID: {
			ID:                 subID,
			Name:               "Active source",
			SourceURLSecretRef: "secret://subscriptions/active",
			Revision:           "0191e4a0-0000-7000-8000-000000000002",
			Enabled:            true,
		},
	}}
	audit := &memoryAudit{}
	mock := &mockReconciler{
		returnResult: &inventory.ReconcileResult{
			FetchID:        "0191e4a0-fetch-7000-8000-000000000003",
			SubscriptionID: subID,
			Outcome:        domain.FetchOutcomeFailed,
			RedactedError:  "network timeout",
		},
		returnErr: fmt.Errorf("network timeout"),
	}
	service := subscription.NewService(repo, audit, subscription.WithReconciler(mock))

	summary, err := service.Refresh(context.Background(), subID, "req-refresh-fail", domain.ActorKindAdmin)
	if err == nil {
		t.Fatalf("Refresh() expected error, got nil")
	}
	if summary == nil {
		t.Fatalf("Refresh() expected non-nil summary on failure")
	}
	if summary.Outcome != "failed" {
		t.Fatalf("summary.Outcome = %s, want failed", summary.Outcome)
	}
	if summary.RedactedError != "network timeout" {
		t.Fatalf("summary.RedactedError = %s, want network timeout", summary.RedactedError)
	}

	if mock.request.RequestID != "req-refresh-fail" || mock.request.Actor != domain.ActorKindAdmin || len(audit.events) != 0 {
		t.Fatal("failure audit must be delegated once to the commit owner")
	}
}

func TestSubscriptionRefreshWithoutReconcilerGraceful(t *testing.T) {
	subID := "0191e4a0-0000-7000-8000-000000000001"
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		subID: {
			ID:                 subID,
			Name:               "Active source",
			SourceURLSecretRef: "secret://subscriptions/active",
			Revision:           "0191e4a0-0000-7000-8000-000000000002",
			Enabled:            true,
		},
	}}
	audit := &memoryAudit{}
	service := subscription.NewService(repo, audit)

	summary, err := service.Refresh(context.Background(), subID, "req-refresh-noreconciler", domain.ActorKindAdmin)
	de, ok := domain.AsDomainError(err)
	if !ok || de.Code != "subscription_reconciler_unavailable" || summary != nil {
		t.Fatalf("missing reconciler fabricated success: summary=%+v err=%v", summary, err)
	}
	for _, event := range audit.events {
		if event.Result == domain.AuditResultSuccess {
			t.Fatal("success audit without refresh")
		}
	}
}

func TestSubscriptionRefreshWithSetReconciler(t *testing.T) {
	var _ subscription.Reconciler = (*inventory.Service)(nil)

	subID := "0191e4a0-0000-7000-8000-000000000001"
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		subID: {
			ID:                 subID,
			Name:               "Active source",
			SourceURLSecretRef: "secret://subscriptions/active",
			Revision:           "0191e4a0-0000-7000-8000-000000000002",
			Enabled:            true,
		},
	}}
	audit := &memoryAudit{}
	mock := &mockReconciler{
		returnResult: &inventory.ReconcileResult{
			FetchID:        "0191e4a0-fetch-7000-8000-000000000003",
			SubscriptionID: subID,
			Outcome:        domain.FetchOutcomeSuccess,
			NodesParsed:    15,
			NodesValid:     12,
		},
	}
	// Initialise service without reconciler, then wire via SetReconciler matching production assembly
	service := subscription.NewService(repo, audit)
	service.SetReconciler(mock)

	summary, err := service.Refresh(context.Background(), subID, "req-refresh-set-reconciler", domain.ActorKindAdmin)
	if err != nil {
		t.Fatalf("Refresh() unexpected error = %v", err)
	}
	if summary == nil {
		t.Fatalf("Refresh() returned nil summary")
	}
	if mock.lastSubID != subID {
		t.Fatalf("mock lastSubID = %s, want %s", mock.lastSubID, subID)
	}
	if summary.FetchID != "0191e4a0-fetch-7000-8000-000000000003" {
		t.Fatalf("summary.FetchID = %s, want 0191e4a0-fetch-7000-8000-000000000003", summary.FetchID)
	}
	if summary.Outcome != "success" {
		t.Fatalf("summary.Outcome = %s, want success", summary.Outcome)
	}
	if summary.ParsedCount != 15 || summary.ValidCount != 12 {
		t.Fatalf("summary nodes = (%d, %d), want (15, 12)", summary.ParsedCount, summary.ValidCount)
	}
}

func TestSubscriptionView_LastRefreshedAtJSONSerialization(t *testing.T) {
	subID := "0191e4a0-0000-7000-8000-000000000099"
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		subID: {
			ID:                 subID,
			Name:               "Never Refreshed",
			SourceURLSecretRef: "secret://unrefreshed",
			Revision:           "rev-1",
			Enabled:            true,
			CreatedAt:          time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC),
			UpdatedAt:          time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC),
			LastRefreshedAt:    nil,
			LastRefreshOutcome: nil,
		},
	}}
	service := subscription.NewService(repo, nil)
	view, err := service.Get(context.Background(), subscription.GetSubscriptionQuery{ID: subID})
	if err != nil {
		t.Fatalf("Get() failed: %v", err)
	}
	if view.LastRefreshedAt != nil {
		t.Fatalf("expected nil LastRefreshedAt, got %v", *view.LastRefreshedAt)
	}
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if !strings.Contains(string(data), `"last_refreshed_at":null`) {
		t.Fatalf("expected JSON to contain '\"last_refreshed_at\":null', got: %s", string(data))
	}

	refTime := time.Date(2026, 9, 29, 1, 23, 45, 0, time.UTC)
	failedOutcome := domain.FetchOutcomeFailed
	repo.items[subID] = domain.Subscription{
		ID:                 subID,
		Name:               "Failed Refresh",
		SourceURLSecretRef: "secret://failed",
		Revision:           "rev-2",
		Enabled:            true,
		CreatedAt:          time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC),
		UpdatedAt:          time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC),
		LastRefreshedAt:    &refTime,
		LastRefreshOutcome: &failedOutcome,
	}
	view2, err := service.Get(context.Background(), subscription.GetSubscriptionQuery{ID: subID})
	if err != nil {
		t.Fatalf("Get() failed: %v", err)
	}
	if view2.LastRefreshedAt == nil || *view2.LastRefreshedAt != "2026-09-29T01:23:45Z" {
		t.Fatalf("expected LastRefreshedAt 2026-09-29T01:23:45Z, got %v", view2.LastRefreshedAt)
	}
	if view2.LastRefreshOutcome == nil || *view2.LastRefreshOutcome != "failed" {
		t.Fatalf("expected LastRefreshOutcome failed, got %v", view2.LastRefreshOutcome)
	}
	data2, err := json.Marshal(view2)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if !strings.Contains(string(data2), `"last_refreshed_at":"2026-09-29T01:23:45Z"`) {
		t.Fatalf("expected JSON to contain formatted timestamp, got: %s", string(data2))
	}
	if !strings.Contains(string(data2), `"last_refresh_outcome":"failed"`) {
		t.Fatalf("expected JSON to contain outcome failed, got: %s", string(data2))
	}
}

func TestServiceUpdate_RejectsBlankSecretRefWithoutMutatingState(t *testing.T) {
	subID := "0191e4a0-0000-7000-8000-000000000055"
	initialRev := "0191e4a0-0000-7000-8000-000000000056"
	repo := &memorySubscriptions{items: map[string]domain.Subscription{
		subID: {
			ID:                 subID,
			Name:               "Original Name",
			SourceURLSecretRef: "https://example.com/original",
			Revision:           initialRev,
			Enabled:            true,
		},
	}}
	audit := &memoryAudit{}
	service := subscription.NewService(repo, audit)

	blank := "   \t\n  "
	newName := "Should Not Persist"
	_, err := service.Update(context.Background(), subscription.UpdateSubscriptionCommand{
		ID:                 subID,
		Revision:           initialRev,
		Name:               &newName,
		SourceURLSecretRef: &blank,
		RequestID:          "req-blank-ref",
		ActorKind:          domain.ActorKindAdmin,
	})
	var domErr *domain.DomainError
	if !errors.As(err, &domErr) || domErr.Category != domain.CategoryValidation || domErr.Code != "invalid_source_url_secret_ref" {
		t.Fatalf("Update() with blank SourceURLSecretRef error = %v, want validation error invalid_source_url_secret_ref", err)
	}

	got, err := service.Get(context.Background(), subscription.GetSubscriptionQuery{ID: subID})
	if err != nil {
		t.Fatalf("Get() failed: %v", err)
	}
	if got.Name != "Original Name" || got.SourceURLSecretRef != "https://example.com/original" || got.Revision != initialRev {
		t.Fatalf("subscription mutated on failed update: %+v", got)
	}

	// Omitting SourceURLSecretRef (nil) while updating Name must keep existing SourceURLSecretRef intact
	validName := "Updated Name Only"
	updated, err := service.Update(context.Background(), subscription.UpdateSubscriptionCommand{
		ID:        subID,
		Revision:  initialRev,
		Name:      &validName,
		RequestID: "req-name-only",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("Update() name-only error = %v", err)
	}
	if updated.Name != "Updated Name Only" || updated.SourceURLSecretRef != "https://example.com/original" {
		t.Fatalf("unexpected updated view: %+v", updated)
	}
}

func TestService_ProbePolicyCreateAndUpdate(t *testing.T) {
	subs := &memorySubscriptions{items: make(map[string]domain.Subscription)}
	audit := &memoryAudit{}
	service := subscription.NewService(subs, audit)
	ctx := context.Background()

	// 1. Create with omitted probe_policy defaults to inherit
	subDefault, err := service.Create(ctx, subscription.CreateSubscriptionCommand{
		Name:               "DefaultSub",
		SourceURLSecretRef: "https://example.com/sub1",
		Enabled:            true,
		Config: domain.SubscriptionConfig{
			RenameRules: []domain.RenameRule{{Pattern: "p1", Replace: "r1"}},
		},
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("Create() subDefault err = %v", err)
	}
	if subDefault.Config.ProbePolicy == nil || subDefault.Config.ProbePolicy.Mode != domain.ProbePolicyModeInherit {
		t.Fatalf("expected default probe_policy inherit, got %#v", subDefault.Config.ProbePolicy)
	}

	// 2. Create with custom probe_policy
	customInterval := 180
	subCustom, err := service.Create(ctx, subscription.CreateSubscriptionCommand{
		Name:               "CustomSub",
		SourceURLSecretRef: "https://example.com/sub2",
		Enabled:            true,
		Config: domain.SubscriptionConfig{
			ProbePolicy: &domain.SubscriptionProbePolicy{
				Mode:            domain.ProbePolicyModeCustom,
				IntervalSeconds: &customInterval,
			},
		},
		RequestID: "req-2",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("Create() subCustom err = %v", err)
	}
	if subCustom.Config.ProbePolicy == nil || subCustom.Config.ProbePolicy.Mode != domain.ProbePolicyModeCustom || *subCustom.Config.ProbePolicy.IntervalSeconds != 180 {
		t.Fatalf("expected custom probe_policy 180s, got %#v", subCustom.Config.ProbePolicy)
	}

	// 3. Create with invalid probe_policy (e.g. interval out of range) is rejected
	badInterval := 10
	_, err = service.Create(ctx, subscription.CreateSubscriptionCommand{
		Name:               "BadSub",
		SourceURLSecretRef: "https://example.com/sub3",
		Config: domain.SubscriptionConfig{
			ProbePolicy: &domain.SubscriptionProbePolicy{
				Mode:            domain.ProbePolicyModeCustom,
				IntervalSeconds: &badInterval,
			},
		},
		RequestID: "req-3",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected error creating subscription with out of range probe interval")
	}

	// 4. Update via ConfigPatch updates probe_policy and preserves RenameRules
	newInterval := 600
	customMode := domain.ProbePolicyModeCustom
	updated, err := service.Update(ctx, subscription.UpdateSubscriptionCommand{
		ID:       subDefault.ID,
		Revision: subDefault.Revision,
		ConfigPatch: &domain.SubscriptionConfigPatch{
			ProbePolicy: &domain.SubscriptionProbePolicyPatch{
				Mode:            &customMode,
				IntervalSeconds: &newInterval,
			},
		},
		RequestID: "req-4",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("Update() with ConfigPatch failed: %v", err)
	}
	if updated.Config.ProbePolicy.Mode != domain.ProbePolicyModeCustom || *updated.Config.ProbePolicy.IntervalSeconds != 600 {
		t.Fatalf("expected probe_policy custom(600), got %#v", updated.Config.ProbePolicy)
	}
	if len(updated.Config.RenameRules) != 1 || updated.Config.RenameRules[0].Pattern != "p1" {
		t.Fatalf("expected RenameRules preserved, got %#v", updated.Config.RenameRules)
	}

	// 5. Update via ConfigPatch with explicit empty [] clears RenameRules
	emptyRename := []domain.RenameRule{}
	updated2, err := service.Update(ctx, subscription.UpdateSubscriptionCommand{
		ID:       updated.ID,
		Revision: updated.Revision,
		ConfigPatch: &domain.SubscriptionConfigPatch{
			RenameRules: &emptyRename,
		},
		RequestID: "req-5",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("Update() with empty RenameRules failed: %v", err)
	}
	if len(updated2.Config.RenameRules) != 0 {
		t.Fatalf("expected RenameRules cleared, got %#v", updated2.Config.RenameRules)
	}
	if updated2.Config.ProbePolicy.Mode != domain.ProbePolicyModeCustom || *updated2.Config.ProbePolicy.IntervalSeconds != 600 {
		t.Fatalf("expected probe_policy still custom(600), got %#v", updated2.Config.ProbePolicy)
	}

	// 6. Update with invalid probe policy mode is rejected
	badMode := domain.ProbePolicyMode("invalid_mode")
	_, err = service.Update(ctx, subscription.UpdateSubscriptionCommand{
		ID:       updated2.ID,
		Revision: updated2.Revision,
		ConfigPatch: &domain.SubscriptionConfigPatch{
			ProbePolicy: &domain.SubscriptionProbePolicyPatch{
				Mode: &badMode,
			},
		},
		RequestID: "req-6",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected error on invalid probe policy mode update")
	}
}
