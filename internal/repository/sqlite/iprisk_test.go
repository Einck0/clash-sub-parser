package sqlite_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestRiskPolicyFilterPagination(t *testing.T) {
	for _, tc := range []struct{ page, size, wantPage, wantSize int }{
		{0, 0, 1, 50},
		{3, 0, 3, 50},
		{3, 100, 3, 100},
		{3, 101, 3, 100},
	} {
		in := domain.RiskPolicyFilter{Page: tc.page, PageSize: tc.size}
		if got := in.Normalize(); got.Page != tc.wantPage || got.PageSize != tc.wantSize {
			t.Errorf("Normalize(%+v) = %+v, want page %d size %d", in, got, tc.wantPage, tc.wantSize)
		}
	}
}

func TestIPRiskRepositoriesRoundTripNormalizedData(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	providerRepo := sqlite.NewIPRiskProviderSettingsRepository(db)
	observationRepo := sqlite.NewIPRiskObservationRepository(db)
	policyRepo := sqlite.NewRiskPolicyRevisionRepository(db)

	settings := &domain.IPRiskProviderSettings{
		Provider: "fixture", SchemaVersion: "v1", Enabled: true,
		SecretReference: "secret://fixture", MaxConcurrency: 1,
		RequestsPerMinute: 10, DailyRequestBudget: 100,
		PerRequestTimeout: 1500 * time.Millisecond, MaxResponseBytes: 1024,
	}
	if err := providerRepo.Upsert(ctx, settings); err != nil {
		t.Fatalf("upsert provider settings: %v", err)
	}
	gotSettings, err := providerRepo.Get(ctx, "fixture", "v1")
	if err != nil {
		t.Fatalf("get provider settings: %v", err)
	}
	if gotSettings.SecretReference != settings.SecretReference || !gotSettings.Enabled ||
		gotSettings.PerRequestTimeout != settings.PerRequestTimeout {
		t.Fatalf("provider settings round trip mismatch: %+v", gotSettings)
	}

	_, err = db.ExecContext(ctx, `
		INSERT INTO nodes (logical_id, protocol, display_name, server, port, config_json, created_at, updated_at)
		VALUES ('node_0123456789abcdef', 'ss', 'fixture', '203.0.113.1', 8388, '{}', '2026-09-16T00:00:00Z', '2026-09-16T00:00:00Z');`)
	if err != nil {
		t.Fatalf("insert node: %v", err)
	}
	score, confidence := 20, 90
	observation := &domain.IPRiskObservation{
		ID: domain.MustNewUUIDv7(), NodeLogicalID: "node_0123456789abcdef",
		ExitIdentityDigest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Provider: "fixture", ProviderSchemaVersion: "v1",
		ObservedAt: time.Date(2026, 9, 16, 0, 0, 0, 0, time.UTC),
		ExpiresAt:  time.Date(2026, 9, 16, 1, 0, 0, 0, time.UTC),
		Status:     domain.IPRiskStatusAvailable, Score: &score, Confidence: &confidence,
		NetworkClass: domain.NetworkClassDatacenter, AnonymizerTraits: []domain.AnonymizerTrait{domain.TraitHosting},
		EvidenceDigest: "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", RedactedSummary: "safe summary",
	}
	if err := observationRepo.Create(ctx, observation); err != nil {
		t.Fatalf("create observation: %v", err)
	}
	observations, total, err := observationRepo.List(ctx, domain.IPRiskObservationFilter{Page: 1, PageSize: 10})
	if err != nil || total != 1 || len(observations) != 1 {
		t.Fatalf("list observations = %d, %d, %v", len(observations), total, err)
	}
	if observations[0].Score == nil || *observations[0].Score != score || len(observations[0].AnonymizerTraits) != 1 {
		t.Fatalf("observation round trip mismatch: %+v", observations[0])
	}

	policy := &domain.RiskPolicyRevision{RiskPolicy: validPolicyForRepositoryTest(), CreatedAt: time.Date(2026, 9, 16, 0, 0, 0, 0, time.UTC)}
	policy.TraitRules = []domain.TraitRule{{Trait: domain.TraitHosting, Action: domain.RiskActionBlock}}
	if err := policyRepo.Create(ctx, policy); err != nil {
		t.Fatalf("create policy: %v", err)
	}
	if err := policyRepo.SetActive(ctx, policy.RevisionID, true); err != nil {
		t.Fatalf("activate policy: %v", err)
	}
	active, err := policyRepo.GetActive(ctx)
	if err != nil || active.RevisionID != policy.RevisionID || !active.Active {
		t.Fatalf("active policy mismatch: %+v, %v", active, err)
	}
	listed, total, err := policyRepo.List(ctx, domain.RiskPolicyFilter{})
	if err != nil || total != 1 || len(listed) != 1 {
		t.Fatalf("list policies = %d/%d, %v", len(listed), total, err)
	}
	listedPolicy := listed[0]
	if listedPolicy.RevisionID != policy.RevisionID || !listedPolicy.Active ||
		len(listedPolicy.ProviderSelection.Providers) != 1 || listedPolicy.ProviderSelection.Providers[0] != policy.ProviderSelection.Providers[0] ||
		len(listedPolicy.ScoreBands) != len(policy.ScoreBands) || listedPolicy.ScoreBands[1] != policy.ScoreBands[1] ||
		len(listedPolicy.TraitRules) != 1 || listedPolicy.TraitRules[0] != policy.TraitRules[0] {
		t.Fatalf("listed policy rules differ from saved policy: got %+v want %+v", listedPolicy, policy)
	}
	activeOnly := true
	filtered, filteredTotal, err := policyRepo.List(ctx, domain.RiskPolicyFilter{Active: &activeOnly, Page: 1, PageSize: 10})
	if err != nil || filteredTotal != 1 || len(filtered) != 1 || filtered[0].RevisionID != policy.RevisionID {
		t.Fatalf("active policy filter = %d/%d, %v", len(filtered), filteredTotal, err)
	}
	policy2 := &domain.RiskPolicyRevision{RiskPolicy: validPolicyForRepositoryTest(), CreatedAt: policy.CreatedAt}
	high, low := policy.RevisionID, policy2.RevisionID
	if high < low {
		high, low = low, high
	}
	if err := policyRepo.Create(ctx, policy2); err != nil {
		t.Fatalf("create second policy: %v", err)
	}
	firstPage, total, err := policyRepo.List(ctx, domain.RiskPolicyFilter{Page: 1, PageSize: 1})
	if err != nil || total != 2 || len(firstPage) != 1 || firstPage[0].RevisionID != high {
		t.Fatalf("first page ordering = %d/%d, %v", len(firstPage), total, err)
	}
	secondPage, total, err := policyRepo.List(ctx, domain.RiskPolicyFilter{Page: 2, PageSize: 1})
	if err != nil || total != 2 || len(secondPage) != 1 || secondPage[0].RevisionID != low {
		t.Fatalf("second page ordering = %d/%d, %v", len(secondPage), total, err)
	}
}

func validPolicyForRepositoryTest() domain.RiskPolicy {
	return domain.RiskPolicy{
		RevisionID: domain.MustNewUUIDv7(),
		ProviderSelection: domain.RiskProviderSelection{
			Mode:      domain.RiskFusionSingleProvider,
			Providers: []domain.ProviderRef{{Provider: "fixture", SchemaVersion: "v1"}},
		},
		MaxObservationAge: time.Hour, MinimumConfidence: 50,
		ScoreBands: []domain.ScoreBand{
			{Min: 0, Max: 49, Band: domain.RiskBandLow, Action: domain.RiskActionAllow},
			{Min: 50, Max: 79, Band: domain.RiskBandHigh, Action: domain.RiskActionReview},
			{Min: 80, Max: 100, Band: domain.RiskBandCritical, Action: domain.RiskActionBlock},
		},
	}
}
