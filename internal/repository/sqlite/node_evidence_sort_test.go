package sqlite

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestNodeListSortsCurrentProbeEvidenceBeforePagination(t *testing.T) {
	ctx := context.Background()
	db := setupNodeProjectionDB(t)
	nodes := NewNodeRepository(db)
	observations := NewProbeObservationRepository(db)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: "node-sort-run", IdempotencyKey: "node-sort-run", State: domain.ProbeRunStateSucceeded, DeadlineAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	valid := []struct {
		id      string
		latency int64
		speed   float64
	}{
		{"sort-a", 60, 40}, {"sort-b", 30, 50}, {"sort-c", 40, 5}, {"sort-d", 10, 30}, {"sort-e", 10, 30},
	}
	allIDs := make([]string, 0, 10)
	for _, value := range valid {
		node := domain.Node{LogicalID: value.id, DisplayName: value.id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, CreatedAt: now, UpdatedAt: now}
		if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
			t.Fatal(err)
		}
		saved, err := nodes.GetByLogicalID(ctx, value.id)
		if err != nil || saved.ConnectionRevision != 1 {
			t.Fatalf("node %s effective head=%+v err=%v", value.id, saved, err)
		}
		latency, speed := value.latency, value.speed
		for _, obs := range []domain.ProbeObservation{
			{ID: "latency-" + value.id, ProbeRunID: "node-sort-run", NodeLogicalID: value.id, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ConnectionRevision: &saved.ConnectionRevision, ObservedAt: now, LatencyMS: latency},
			{ID: "speed-" + value.id, ProbeRunID: "node-sort-run", NodeLogicalID: value.id, Kind: domain.ProbeKindSpeed, Verdict: domain.VerdictAvailable, ConnectionRevision: &saved.ConnectionRevision, ObservedAt: now, Throughput: &speed},
		} {
			if err := observations.Create(ctx, &obs); err != nil {
				t.Fatal(err)
			}
		}
		allIDs = append(allIDs, value.id)
	}
	addNode := func(id string) *domain.Node {
		t.Helper()
		node := domain.Node{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, CreatedAt: now, UpdatedAt: now}
		if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
			t.Fatal(err)
		}
		saved, err := nodes.GetByLogicalID(ctx, id)
		if err != nil || saved.ConnectionRevision != 1 {
			t.Fatalf("node %s effective head=%+v err=%v", id, saved, err)
		}
		allIDs = append(allIDs, id)
		return saved
	}
	addObs := func(node *domain.Node, id, kind string, verdict domain.ProbeVerdict, revision int64, observed time.Time, latency int64, speed float64) {
		t.Helper()
		var probeKind domain.ProbeKind
		switch kind {
		case "baseline":
			probeKind = domain.ProbeKindBaseline
		case "speed":
			probeKind = domain.ProbeKindSpeed
		default:
			t.Fatalf("unknown fixture kind %q", kind)
		}
		if err := observations.Create(ctx, &domain.ProbeObservation{ID: id, ProbeRunID: "node-sort-run", NodeLogicalID: node.LogicalID, Kind: probeKind, Verdict: verdict, ConnectionRevision: &revision, ObservedAt: observed, LatencyMS: latency, Throughput: &speed}); err != nil {
			t.Fatalf("create %s observation: %v", id, err)
		}
	}
	addNode("sort-null-a-missing")
	failed := addNode("sort-null-b-failed")
	stale := addNode("sort-null-c-stale")
	mismatch := addNode("sort-null-d-revision")
	future := addNode("sort-null-e-future")
	// A latest failed sample must invalidate, not fall back to, older success.
	addObs(failed, "old-baseline-failed", "baseline", domain.VerdictAvailable, failed.ConnectionRevision, now.Add(-2*time.Second), 1, 1)
	addObs(failed, "new-baseline-failed", "baseline", domain.VerdictError, failed.ConnectionRevision, now.Add(-time.Second), 0, 0)
	addObs(failed, "old-speed-failed", "speed", domain.VerdictAvailable, failed.ConnectionRevision, now.Add(-2*time.Second), 1, 1)
	addObs(failed, "new-speed-failed", "speed", domain.VerdictError, failed.ConnectionRevision, now.Add(-time.Second), 0, 0)
	addObs(stale, "stale-baseline", "baseline", domain.VerdictStale, stale.ConnectionRevision, now, 2, 2)
	addObs(stale, "stale-speed", "speed", domain.VerdictStale, stale.ConnectionRevision, now, 2, 2)
	addObs(mismatch, "mismatch-baseline", "baseline", domain.VerdictAvailable, mismatch.ConnectionRevision+1, now, 3, 3)
	addObs(mismatch, "mismatch-speed", "speed", domain.VerdictAvailable, mismatch.ConnectionRevision+1, now, 3, 3)
	addObs(future, "future-baseline", "baseline", domain.VerdictAvailable, future.ConnectionRevision, now.Add(time.Minute), 4, 4)
	addObs(future, "future-speed", "speed", domain.VerdictAvailable, future.ConnectionRevision, now.Add(time.Minute), 4, 4)

	// Without an evidence sort, equal creation timestamps use logical_id ASC.
	// Both metric winners therefore originate beyond the first default page.
	for pageNumber, expected := range map[int]string{1: "sort-a", 3: "sort-c", 4: "sort-d"} {
		page, total, err := nodes.ListReadModel(ctx, domain.NodeFilter{Now: &now, Pagination: domain.Pagination{Page: pageNumber, PageSize: 1}})
		if err != nil || total != len(allIDs) || len(page) != 1 || page[0].Node.LogicalID != expected {
			t.Fatalf("default page %d: total=%d page=%v err=%v; want %s", pageNumber, total, page, err, expected)
		}
	}
	wantBySort := map[string]map[string][]string{
		"latency_ms": {
			"asc":  {"sort-d", "sort-e", "sort-b", "sort-c", "sort-a", "sort-null-a-missing", "sort-null-b-failed", "sort-null-c-stale", "sort-null-d-revision", "sort-null-e-future"},
			"desc": {"sort-a", "sort-c", "sort-b", "sort-d", "sort-e", "sort-null-a-missing", "sort-null-b-failed", "sort-null-c-stale", "sort-null-d-revision", "sort-null-e-future"},
		},
		"speed_kib_s": {
			"asc":  {"sort-c", "sort-d", "sort-e", "sort-a", "sort-b", "sort-null-a-missing", "sort-null-b-failed", "sort-null-c-stale", "sort-null-d-revision", "sort-null-e-future"},
			"desc": {"sort-b", "sort-a", "sort-d", "sort-e", "sort-c", "sort-null-a-missing", "sort-null-b-failed", "sort-null-c-stale", "sort-null-d-revision", "sort-null-e-future"},
		},
	}
	assertPages := func(filter domain.NodeFilter, want []string) {
		t.Helper()
		for pageIndex, expected := range want {
			filter.Pagination = domain.Pagination{Page: pageIndex + 1, PageSize: 1}
			page, total, err := nodes.ListReadModel(ctx, filter)
			if err != nil || total != len(allIDs) || len(page) != 1 || page[0].Node.LogicalID != expected {
				t.Fatalf("sort=%s order=%s page=%d: total=%d items=%v err=%v; want %s", filter.SortBy, filter.SortOrder, pageIndex+1, total, page, err, expected)
			}
		}
	}
	for sortBy, byOrder := range wantBySort {
		for order, want := range byOrder {
			assertPages(domain.NodeFilter{SortBy: sortBy, SortOrder: order, Now: &now}, want)
		}
	}
	if err := NewIPRiskProviderSettingsRepository(db).Upsert(ctx, &domain.IPRiskProviderSettings{Provider: "scamalytics", SchemaVersion: "v1", Enabled: true, SecretReference: "secret://test/risk", MaxConcurrency: 1, RequestsPerMinute: 60, DailyRequestBudget: 100, PerRequestTimeout: time.Second, MaxResponseBytes: 1024}); err != nil {
		t.Fatal(err)
	}
	policy := domain.RiskPolicy{RevisionID: domain.MustNewUUIDv7(), ProviderSelection: domain.RiskProviderSelection{Mode: domain.RiskFusionSingleProvider, Providers: []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "v1"}}}, MaxObservationAge: time.Hour, MinimumConfidence: 50, ScoreBands: []domain.ScoreBand{{Min: 0, Max: 100, Band: domain.RiskBandHigh, Action: domain.RiskActionReview}}, UnknownAction: domain.RiskActionReview}
	policies := NewRiskPolicyRevisionRepository(db)
	if err := policies.Create(ctx, &domain.RiskPolicyRevision{RiskPolicy: policy, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := policies.SetActive(ctx, policy.RevisionID, true); err != nil {
		t.Fatal(err)
	}
	for sortBy, byOrder := range wantBySort {
		for order, want := range byOrder {
			assertPages(domain.NodeFilter{SortBy: sortBy, SortOrder: order, Now: &now, RiskBands: []domain.RiskBand{domain.RiskBandUnknown}}, want)
		}
	}
}
