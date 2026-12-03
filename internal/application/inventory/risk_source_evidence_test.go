package inventory_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestRiskSourceReadModelUsesSelectedObservation(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		verdict                domain.ProbeVerdict
		canonical, oldRevision bool
		score                  string
		wantClass              domain.NetworkClass
		wantTraits             []domain.AnonymizerTrait
	}{
		{name: "current_multi_trait", verdict: domain.VerdictAvailable, canonical: true, score: "7", wantClass: domain.NetworkClassResidential, wantTraits: []domain.AnonymizerTrait{domain.TraitResidentialProxy, domain.TraitHosting}},
		{name: "type_only", verdict: domain.VerdictUnknown, canonical: true, wantClass: domain.NetworkClassResidential, wantTraits: []domain.AnonymizerTrait{domain.TraitResidentialProxy, domain.TraitHosting}},
		{name: "scored_without_canonical", verdict: domain.VerdictAvailable, score: "7", wantClass: domain.NetworkClassResidential, wantTraits: []domain.AnonymizerTrait{domain.TraitResidentialProxy, domain.TraitHosting}},
		{name: "latest_failure_not_previous_success", verdict: domain.VerdictError},
		{name: "selected_historical_revision", verdict: domain.VerdictAvailable, canonical: true, oldRevision: true, score: "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, subs, fetches, nodes, sources := setupTestEnv(t)
			ctx := context.Background()
			repo := sqlite.NewProbeObservationRepository(db)
			svc := inventory.NewService(db, subs, fetches, nodes, sources, nil, inventory.WithProbeObservationRepository(repo))
			now := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
			const nodeID = "node_0123456789abcdef"
			if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, DisplayName: "Risk provenance fixture", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 443, Active: true}}); err != nil {
				t.Fatal(err)
			}
			node, err := nodes.GetByLogicalID(ctx, nodeID)
			if err != nil {
				t.Fatal(err)
			}
			selectedRevision := node.ConnectionRevision
			if tc.oldRevision {
				// Simulate a delayed result from the previous connection after a real edit.
				node.Server = "192.0.2.2"
				if err := nodes.UpsertBatch(ctx, []domain.Node{*node}); err != nil {
					t.Fatal(err)
				}
				node, err = nodes.GetByLogicalID(ctx, nodeID)
				if err != nil {
					t.Fatal(err)
				}
				if node.ConnectionRevision <= selectedRevision {
					t.Fatalf("edit did not advance connection revision: %d", node.ConnectionRevision)
				}
			}
			revision := node.ConnectionRevision
			runID := domain.MustNewUUIDv7()
			if err := sqlite.NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: runID, IdempotencyKey: runID, State: domain.ProbeRunStateSucceeded, DeadlineAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			providers := sqlite.NewIPRiskProviderSettingsRepository(db)
			for _, settings := range []domain.IPRiskProviderSettings{
				{Provider: "fixture", SchemaVersion: "v1", SecretReference: "secret://fixture"},
				{Provider: "scamalytics", SchemaVersion: "public-v1"},
			} {
				settings.Enabled, settings.MaxConcurrency, settings.RequestsPerMinute, settings.DailyRequestBudget = true, 1, 10, 100
				settings.PerRequestTimeout, settings.MaxResponseBytes = time.Second, 1024
				if err := providers.Upsert(ctx, &settings); err != nil {
					t.Fatal(err)
				}
			}
			link := func(obs domain.ProbeObservation, provider, schema string) {
				t.Helper()
				if err := sqlite.NewIPRiskObservationRepository(db).Create(ctx, &domain.IPRiskObservation{
					ID: domain.MustNewUUIDv7(), NodeLogicalID: nodeID, ProbeObservationID: &obs.ID,
					Provider: provider, ProviderSchemaVersion: schema, ObservedAt: obs.ObservedAt, ExpiresAt: obs.ObservedAt.Add(time.Hour),
					ExitIdentityDigest: "sha256:" + strings.Repeat("a", 64), EvidenceDigest: "sha256:" + strings.Repeat("b", 64),
					Status: domain.IPRiskStatusUnknown, NetworkClass: domain.NetworkClassUnknown,
				}); err != nil {
					t.Fatal(err)
				}
			}
			previous := domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: nodeID,
				Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ObservedAt: now.Add(-time.Minute),
				ConnectionRevision: &revision, RiskScore: "99", NetworkClass: domain.NetworkClassDatacenter, AnonymizerTraits: []domain.AnonymizerTrait{domain.TraitVPN}}
			if err := repo.Create(ctx, &previous); err != nil {
				t.Fatal(err)
			}
			link(previous, "fixture", "v1")
			selected := domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: nodeID,
				Kind: domain.ProbeKindIPRisk, Verdict: tc.verdict, ObservedAt: now, ConnectionRevision: &selectedRevision,
				RiskScore: tc.score, RedactedSummary: "scamalytics public-v1", Attempt: &domain.ProbeAttemptEvidence{Executed: true, Source: "csp-runner"}}
			if tc.verdict != domain.VerdictError {
				selected.NetworkClass = domain.NetworkClassResidential
				selected.AnonymizerTraits = []domain.AnonymizerTrait{domain.TraitResidentialProxy, domain.TraitHosting}
			}
			if err := repo.Create(ctx, &selected); err != nil {
				t.Fatal(err)
			}
			if tc.canonical {
				link(selected, "scamalytics", "public-v1")
			}
			list, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Pagination: domain.Pagination{Page: 1, PageSize: 10}})
			if err != nil || total != 1 || len(list) != 1 {
				t.Fatalf("list count=%d err=%v", total, err)
			}
			detail, err := svc.GetNodeDetailWithRisk(ctx, nodeID, "")
			if err != nil {
				t.Fatal(err)
			}
			for _, view := range []inventory.NodeView{list[0], detail.ToNodeView()} {
				cap := view.Capabilities["ip_risk"]
				if !cap.ObservedAt.Equal(now) || cap.Verdict != tc.verdict || cap.Stale != tc.oldRevision || cap.RiskScore != tc.score {
					t.Fatalf("wrong selected capability: %+v", cap)
				}
				if cap.NetworkClass != tc.wantClass || !slices.Equal(cap.AnonymizerTraits, tc.wantTraits) {
					t.Fatalf("wrong current type evidence: %+v", cap)
				}
				if tc.canonical {
					if cap.RiskSource == nil || *cap.RiskSource != (domain.ProviderRef{Provider: "scamalytics", SchemaVersion: "public-v1"}) {
						t.Fatalf("lost selected source: %+v", cap)
					}
				} else if cap.RiskSource != nil {
					t.Fatalf("borrowed source: %+v", cap.RiskSource)
				}
				encoded, err := json.Marshal(view)
				if err != nil {
					t.Fatal(err)
				}
				var wire struct {
					Capabilities map[string]struct {
						RiskSource *domain.ProviderRef `json:"risk_source"`
					} `json:"capabilities"`
				}
				if err := json.Unmarshal(encoded, &wire); err != nil {
					t.Fatal(err)
				}
				if got := wire.Capabilities["ip_risk"].RiskSource; (got != nil) != tc.canonical {
					t.Fatalf("wire source=%+v canonical=%t", got, tc.canonical)
				}
				if tc.canonical && !strings.Contains(string(encoded), `"risk_source":{"provider":"scamalytics","schema_version":"public-v1"}`) {
					t.Fatalf("wrong source JSON: %s", encoded)
				}
			}
			// Current selection must not change a previous observation's provenance.
			history, err := repo.GetByID(ctx, previous.ID)
			if err != nil {
				t.Fatal(err)
			}
			if history.RiskSource == nil || *history.RiskSource != (domain.ProviderRef{Provider: "fixture", SchemaVersion: "v1"}) || history.RiskScore != "99" {
				t.Fatalf("history changed: %+v", history)
			}
		})
	}
}
