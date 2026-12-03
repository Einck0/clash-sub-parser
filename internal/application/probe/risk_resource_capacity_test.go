package probe

import (
	"context"
	"reflect"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/queue"
)

type publicCapacitySettings struct {
	domain.IPRiskProviderSettingsRepository
	row   *domain.IPRiskProviderSettings
	seeds int
}

func (f *publicCapacitySettings) Get(context.Context, string, string) (*domain.IPRiskProviderSettings, error) {
	if f.row == nil {
		return nil, domain.NewNotFoundError("ip_risk_provider_settings_not_found", "missing")
	}
	return f.row, nil
}
func (f *publicCapacitySettings) Upsert(_ context.Context, s *domain.IPRiskProviderSettings) error {
	f.seeds++
	copy := *s
	f.row = &copy
	return nil
}

func TestPublicRiskExecutionUsesNodeCapacityPreservingBudgetsAndLeases(t *testing.T) {
	for _, c := range []int{2, 50, 65} {
		scheduler, err := queue.NewScheduler(queue.Config{Concurrency: c})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { scheduler.Close() })
		stored := iprisk.PublicScamalyticsSettings()
		stored.MaxConcurrency = 1 // Deliberately stale application limit, not a quota.
		stored.RequestsPerMinute, stored.DailyRequestBudget = 73, 149
		stored.PerRequestTimeout = 3 * time.Second
		stored.MaxResponseBytes = 12345
		repo := &publicCapacitySettings{row: &stored}
		budget := &requestBudgetFixture{used: 2, active: map[string]bool{"old-a": true, "old-b": true}}
		runner := &DefaultRunner{scheduler: scheduler, riskProviders: repo, riskObs: &taskRiskRows{}, riskBudget: budget}
		execution, reason, err := runner.preparePublicRiskProvider(context.Background(), iprisk.PublicScamalytics{})
		if err != nil || reason != "" || execution == nil {
			t.Fatalf("C%d: reason=%s err=%v", c, reason, err)
		}
		want := stored
		want.MaxConcurrency = c
		if !reflect.DeepEqual(execution.settings, want) || *repo.row != stored || repo.seeds != 0 {
			t.Fatalf("effective C%d settings drift: %+v", c, execution.settings)
		}
		if budget.used != 2 || len(budget.active) != 2 || budget.releases != 0 {
			t.Fatal("capacity alignment cleared existing counters or leases")
		}
		// The existing lease contract admits the actual C (including 65),
		// not an adapter-local 50. Releasing bodies leaves counted usage intact.
		fresh := &requestBudgetFixture{}
		leases := make([]string, 0, c)
		for i := 0; i < c; i++ {
			id, err := fresh.Reserve(context.Background(), execution.settings, time.Now())
			if err != nil {
				t.Fatalf("C%d lease%d: %v", c, i, err)
			}
			leases = append(leases, id)
		}
		if _, err := fresh.Reserve(context.Background(), execution.settings, time.Now()); err == nil {
			t.Fatal("capacity guard absent")
		}
		for _, id := range leases {
			if err := fresh.Release(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		}
		if used, _, released, active := fresh.counts(); used != c || released != c || active != 0 {
			t.Fatal("lease release reset counters or retained active work")
		}
	}
}

func TestPublicRiskFirstSeedUsesNodeCapacity(t *testing.T) {
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 65})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	repo := &publicCapacitySettings{}
	runner := &DefaultRunner{scheduler: scheduler, riskProviders: repo, riskObs: &taskRiskRows{}, riskBudget: &requestBudgetFixture{}}
	execution, reason, err := runner.preparePublicRiskProvider(context.Background(), iprisk.PublicScamalytics{})
	if err != nil || reason != "" || execution == nil || execution.settings.MaxConcurrency != 65 || repo.seeds != 1 || repo.row.MaxConcurrency != 65 {
		t.Fatalf("seed mismatch reason=%s err=%v row=%+v", reason, err, repo.row)
	}
}
