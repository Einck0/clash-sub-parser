package subscription_test

import (
	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"context"
	"testing"
	"time"
)

func TestRefreshActivityAndPartialSummary(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	repo := &memorySubscriptions{items: map[string]domain.Subscription{"source": {ID: "source", Enabled: true}}}
	entered, release := make(chan struct{}), make(chan struct{})
	service := subscription.NewService(repo, nil, subscription.WithReconciler(scheduledReconciler{run: func(ctx context.Context, id string) (*inventory.ReconcileResult, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &inventory.ReconcileResult{FetchID: "attempt", SubscriptionID: id, Outcome: domain.FetchOutcome("partial"), NodesParsed: 5, NodesValid: 3, NodesRejected: func() *int { value := 2; return &value }()}, nil
	}}))
	done := make(chan *subscription.ReconcileSummary, 1)
	errs := make(chan error, 1)
	go func() {
		result, err := service.Refresh(ctx, "source", "synthetic", domain.ActorKindAdmin)
		done <- result
		errs <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	view, err := service.Get(ctx, subscription.GetSubscriptionQuery{ID: "source"})
	if err != nil {
		t.Fatal(err)
	}
	if view.RefreshActivity.State != "running" || view.RefreshActivity.StartedAt == nil || view.RefreshActivity.Origin == nil || *view.RefreshActivity.Origin != "manual" {
		t.Fatalf("activity %+v", view.RefreshActivity)
	}
	if _, err := service.Refresh(ctx, "source", "other", domain.ActorKindAdmin); err == nil {
		t.Fatal("overlapping fetch accepted")
	}
	close(release)
	var summary *subscription.ReconcileSummary
	select {
	case summary = <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if summary.Outcome != "partial" || summary.ParsedCount != 5 || summary.ValidCount != 3 || summary.ErrorCount == nil || *summary.ErrorCount != 2 {
		t.Fatalf("lost partial result %+v", summary)
	}
	view, err = service.Get(ctx, subscription.GetSubscriptionQuery{ID: "source"})
	if err != nil {
		t.Fatal(err)
	}
	if view.RefreshActivity.State != "idle" || view.RefreshActivity.StartedAt != nil || view.RefreshActivity.Origin != nil {
		t.Fatalf("stale active state %+v", view.RefreshActivity)
	}
}
