package sqlite_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func seedProbeRiskSourceRun(t *testing.T, db *sql.DB, at time.Time) string {
	t.Helper()
	id := domain.MustNewUUIDv7()
	if err := sqlite.NewProbeRunRepository(db).Create(context.Background(), &domain.ProbeRun{
		ID: id, IdempotencyKey: id, ActorScope: "test", ConfigRevision: "risk-source-test",
		State: domain.ProbeRunStateSucceeded, DeadlineAt: at.Add(time.Hour), CreatedAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func seedProbeRiskSourceNode(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	if err := sqlite.NewNodeRepository(db).UpsertBatch(context.Background(), []domain.Node{{
		LogicalID: id, Protocol: domain.ProtocolSS, DisplayName: "Risk source fixture", Server: "192.0.2.1", Port: 8388,
		Credentials: domain.InboundProtocolCredential{Method: "aes-256-gcm", Password: "fixture-only"}, Active: true,
	}}); err != nil {
		t.Fatal(err)
	}
}

func seedProbeRiskSourceProvider(t *testing.T, db *sql.DB, provider, schema string) {
	t.Helper()
	secretReference := ""
	if provider == "fixture" {
		secretReference = "secret://fixture"
	}
	if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(context.Background(), &domain.IPRiskProviderSettings{
		Provider: provider, SchemaVersion: schema, SecretReference: secretReference, Enabled: true, MaxConcurrency: 1, RequestsPerMinute: 10,
		DailyRequestBudget: 100, PerRequestTimeout: time.Second, MaxResponseBytes: 1024,
	}); err != nil {
		t.Fatal(err)
	}
}

func probeRiskSourceLink(obs domain.ProbeObservation, nodeID, provider, schema string) *domain.IPRiskObservation {
	return &domain.IPRiskObservation{
		ID: domain.MustNewUUIDv7(), NodeLogicalID: nodeID, Provider: provider, ProviderSchemaVersion: schema,
		ProbeObservationID: &obs.ID, ObservedAt: obs.ObservedAt, ExpiresAt: obs.ObservedAt.Add(time.Hour),
		ExitIdentityDigest: "sha256:" + strings.Repeat("a", 64), EvidenceDigest: "sha256:" + strings.Repeat("b", 64),
		Status: domain.IPRiskStatusUnknown, NetworkClass: domain.NetworkClassUnknown,
	}
}

func TestProbeRiskSourcesExactAssociationAcrossReadPaths(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	runID := seedProbeRiskSourceRun(t, db, at)
	repo := sqlite.NewProbeObservationRepository(db)
	canonical := sqlite.NewIPRiskObservationRepository(db)
	pager := repo.(domain.ProbeObservationNodePager)
	seedProbeRiskSourceProvider(t, db, "scamalytics", "public-v1")
	seedProbeRiskSourceProvider(t, db, "fixture", "v1")
	const otherNode = "node_ffffffffffffffff"
	seedProbeRiskSourceNode(t, db, otherNode)

	cases := []struct {
		name                            string
		links                           []domain.ProviderRef
		wrongNode, rejectSave, typeOnly bool
		want                            *domain.ProviderRef
	}{
		{name: "single", links: []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}}, want: &domain.ProviderRef{Provider: "scamalytics", SchemaVersion: "public-v1"}},
		{name: "type_only", links: []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}}, typeOnly: true, want: &domain.ProviderRef{Provider: "scamalytics", SchemaVersion: "public-v1"}},
		{name: "missing"},
		{name: "duplicate_same_provider", links: []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}, {Provider: "scamalytics", SchemaVersion: "public-v1"}}},
		{name: "conflicting_providers", links: []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}, {Provider: "fixture", SchemaVersion: "v1"}}},
		{name: "wrong_node", links: []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}}, wrongNode: true},
		{name: "same_and_wrong_node", links: []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}, {Provider: "fixture", SchemaVersion: "v1"}}, wrongNode: true},
		{name: "scored_but_canonical_save_failed", rejectSave: true},
	}
	var nodeIDs []string
	var orderedIDs []string
	wants := make(map[string]*domain.ProviderRef)
	check := func(t *testing.T, obs domain.ProbeObservation) {
		t.Helper()
		want, exists := wants[obs.ID]
		if !exists {
			t.Fatalf("unexpected observation %s", obs.ID)
		}
		if want == nil {
			if obs.RiskSource != nil {
				t.Fatalf("%s fabricated source: %+v", obs.ID, obs.RiskSource)
			}
		} else if obs.RiskSource == nil || *obs.RiskSource != *want {
			t.Fatalf("%s source=%+v, want %+v", obs.ID, obs.RiskSource, want)
		}
	}
	for i, tc := range cases {
		nodeID := fmt.Sprintf("node_%016x", i+1)
		nodeIDs = append(nodeIDs, nodeID)
		seedProbeRiskSourceNode(t, db, nodeID)
		revision := int64(1)
		old := domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: nodeID,
			Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ObservedAt: at.Add(time.Duration(i) * time.Minute),
			ConnectionRevision: &revision, RiskScore: "99"}
		if err := repo.Create(ctx, &old); err != nil {
			t.Fatal(err)
		}
		if err := canonical.Create(ctx, probeRiskSourceLink(old, nodeID, "fixture", "v1")); err != nil {
			t.Fatal(err)
		}
		wants[old.ID] = &domain.ProviderRef{Provider: "fixture", SchemaVersion: "v1"}
		// A summary, runner identity, injected evidence source and successful score
		// must not stand in for the selected observation's canonical association.
		evidence := `{"risk_score":"7","network_class":"residential","anonymizer_traits":["residential_proxy","hosting"],"risk_source":{"provider":"forged","schema_version":"v1"},"attempt":{"executed":true,"source":"csp-runner","contract_source":"scamalytics/public-v1"}}`
		verdict := domain.VerdictAvailable
		if tc.typeOnly {
			evidence = `{"network_class":"residential","anonymizer_traits":["residential_proxy","hosting"]}`
			verdict = domain.VerdictUnknown
		}
		current := domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: nodeID,
			Kind: domain.ProbeKindIPRisk, Verdict: verdict, ObservedAt: old.ObservedAt.Add(time.Second),
			ConnectionRevision: &revision, EvidenceData: evidence, RedactedSummary: "scamalytics public-v1 success"}
		if err := repo.Create(ctx, &current); err != nil {
			t.Fatal(err)
		}
		for j, source := range tc.links {
			linkedNode := nodeID
			if tc.wrongNode && j == len(tc.links)-1 {
				linkedNode = otherNode
			}
			if err := canonical.Create(ctx, probeRiskSourceLink(current, linkedNode, source.Provider, source.SchemaVersion)); err != nil {
				t.Fatal(err)
			}
		}
		if tc.rejectSave {
			// The scored probe is already durable. A valid canonical result now
			// fails persistence because its provider/schema settings are absent.
			failed := probeRiskSourceLink(current, nodeID, "scamalytics", "unconfigured-v1")
			if err := failed.Validate(); err != nil {
				t.Fatalf("canonical failure fixture is not valid: %v", err)
			}
			if err := canonical.Create(ctx, failed); err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
				t.Fatalf("expected canonical insert FK failure, got %v", err)
			}
		}
		wants[current.ID] = tc.want
		orderedIDs = append(orderedIDs, old.ID, current.ID)
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.GetByID(ctx, current.ID)
			if err != nil {
				t.Fatal(err)
			}
			check(t, *got)
			if got.NetworkClass != domain.NetworkClassResidential || len(got.AnonymizerTraits) != 2 {
				t.Fatalf("lost multi-trait evidence: %+v", got)
			}
			if tc.typeOnly && got.RiskScore != "" {
				t.Fatal("type-only finding acquired a score")
			}
			if !tc.typeOnly && got.RiskScore != "7" {
				t.Fatalf("score=%q", got.RiskScore)
			}
			rows, err := repo.ListByNode(ctx, nodeID, 1)
			if err != nil || len(rows) != 1 || rows[0].ID != current.ID {
				t.Fatalf("selected node rows=%+v err=%v", rows, err)
			}
			check(t, rows[0])
			for page, wantID := range []string{current.ID, old.ID} {
				rows, total, err := pager.ListByNodePaginated(ctx, nodeID, page+1, 1)
				if err != nil || total != 2 || len(rows) != 1 || rows[0].ID != wantID {
					t.Fatalf("page %d rows=%+v total=%d err=%v", page+1, rows, total, err)
				}
				check(t, rows[0])
			}
		})
	}
	rows, err := repo.ListByRun(ctx, runID)
	if err != nil || len(rows) != len(orderedIDs) {
		t.Fatalf("run rows=%d err=%v", len(rows), err)
	}
	for i, row := range rows {
		if row.ID != orderedIDs[i] {
			t.Fatalf("run ordering at %d: %s want %s", i, row.ID, orderedIDs[i])
		}
		check(t, row)
	}
	latest, err := repo.ListLatestByNodes(ctx, nodeIDs, []domain.ProbeKind{domain.ProbeKindIPRisk})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range nodeIDs {
		obs := latest[id][domain.ProbeKindIPRisk]
		if obs.ID != orderedIDs[i*2+1] {
			t.Fatalf("latest %s picked %s", id, obs.ID)
		}
		check(t, obs)
	}
}

func TestProbeRiskSourcesBatchBoundary(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	runID := seedProbeRiskSourceRun(t, db, at)
	const nodeID = "node_0123456789abcdef"
	seedProbeRiskSourceNode(t, db, nodeID)
	seedProbeRiskSourceProvider(t, db, "scamalytics", "public-v1")
	repo := sqlite.NewProbeObservationRepository(db)
	for i := 0; i < 101; i++ {
		obs := domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: nodeID,
			Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ObservedAt: at.Add(time.Duration(i) * time.Second), RiskScore: "7"}
		if err := repo.Create(ctx, &obs); err != nil {
			t.Fatal(err)
		}
		if err := sqlite.NewIPRiskObservationRepository(db).Create(ctx, probeRiskSourceLink(obs, nodeID, "scamalytics", "public-v1")); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := repo.ListByRun(ctx, runID)
	if err != nil || len(rows) != 101 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	for i, obs := range rows {
		if obs.RiskSource == nil || *obs.RiskSource != (domain.ProviderRef{Provider: "scamalytics", SchemaVersion: "public-v1"}) {
			t.Fatalf("row %d missing source: %+v", i, obs.RiskSource)
		}
	}
}

func TestProbeRiskSourceReadFailuresAreErrors(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	runID := seedProbeRiskSourceRun(t, db, at)
	const nodeID = "node_0123456789abcdef"
	seedProbeRiskSourceNode(t, db, nodeID)
	repo := sqlite.NewProbeObservationRepository(db)
	obs := domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: nodeID,
		Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ObservedAt: at, RiskScore: "7"}
	if err := repo.Create(ctx, &obs); err != nil {
		t.Fatal(err)
	}
	baseline := domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: nodeID,
		Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ObservedAt: at.Add(-time.Second)}
	if err := repo.Create(ctx, &baseline); err != nil {
		t.Fatal(err)
	}
	// Empty test-only table: simulate a read-side storage failure, not absent provenance.
	if _, err := db.ExecContext(ctx, `DROP TABLE ip_risk_observations`); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetByID(ctx, baseline.ID); err != nil || got.RiskSource != nil {
		t.Fatalf("non-risk read unexpectedly depends on risk storage: %+v err=%v", got, err)
	}
	if got, err := repo.ListLatestByNodes(ctx, []string{nodeID}, []domain.ProbeKind{domain.ProbeKindBaseline}); err != nil || got[nodeID][domain.ProbeKindBaseline].ID != baseline.ID {
		t.Fatalf("non-risk latest read=%+v err=%v", got, err)
	}
	checks := map[string]func() error{
		"GetByID":    func() error { _, err := repo.GetByID(ctx, obs.ID); return err },
		"ListByRun":  func() error { _, err := repo.ListByRun(ctx, runID); return err },
		"ListByNode": func() error { _, err := repo.ListByNode(ctx, nodeID, 1); return err },
		"Paginated": func() error {
			_, _, err := repo.(domain.ProbeObservationNodePager).ListByNodePaginated(ctx, nodeID, 1, 1)
			return err
		},
		"Latest": func() error { _, err := repo.ListLatestByNodes(ctx, []string{nodeID}, nil); return err },
	}
	for name, read := range checks {
		t.Run(name, func(t *testing.T) {
			if err := read(); err == nil || !strings.Contains(err.Error(), "failed to read probe risk sources") {
				t.Fatalf("read error=%v", err)
			}
		})
	}
}
