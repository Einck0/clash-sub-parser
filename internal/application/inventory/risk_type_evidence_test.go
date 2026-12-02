package inventory_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestRiskTypeReadbackUsesOnlyCurrentTypedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, evidence string
		verdict        domain.ProbeVerdict
		oldRevision    bool
		wantClass      domain.NetworkClass
		wantTraits     []domain.AnonymizerTrait
	}{
		{"score_with_class_and_traits", `{"risk_score":"0","network_class":"datacenter","anonymizer_traits":["vpn","hosting"]}`, domain.VerdictAvailable, false, domain.NetworkClassDatacenter, []domain.AnonymizerTrait{domain.TraitVPN, domain.TraitHosting}},
		{"type_only", `{"network_class":"residential","anonymizer_traits":["vpn"]}`, domain.VerdictUnknown, false, domain.NetworkClassResidential, []domain.AnonymizerTrait{domain.TraitVPN}},
		{"unrelated_invalid_field", `{"network_class":"datacenter","anonymizer_traits":["hosting"],"throughput":"invalid"}`, domain.VerdictUnknown, false, domain.NetworkClassDatacenter, []domain.AnonymizerTrait{domain.TraitHosting}},
		{"invalid_class", `{"network_class":"sensitive-provider-text","anonymizer_traits":["vpn"]}`, domain.VerdictUnknown, false, "", nil},
		{"invalid_trait", `{"network_class":"datacenter","anonymizer_traits":["invalid"]}`, domain.VerdictUnknown, false, "", nil},
		{"restricted_does_not_revive_types", `{}`, domain.VerdictRestricted, false, "", nil},
		{"old_revision", `{"network_class":"datacenter","anonymizer_traits":["vpn"]}`, domain.VerdictAvailable, true, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, subs, fetches, nodes, sources := setupTestEnv(t)
			ctx := context.Background()
			repo := sqlite.NewProbeObservationRepository(db)
			svc := inventory.NewService(db, subs, fetches, nodes, sources, nil, inventory.WithProbeObservationRepository(repo))
			now := time.Now().UTC().Add(-time.Minute)
			id := "risk-type-node"
			if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: id, DisplayName: "Type fixture", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 443, Active: true}}); err != nil {
				t.Fatal(err)
			}
			node, err := nodes.GetByLogicalID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			revision := node.ConnectionRevision
			runID := domain.MustNewUUIDv7()
			if err := sqlite.NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: runID, IdempotencyKey: runID, State: domain.ProbeRunStateSucceeded, DeadlineAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if tc.verdict == domain.VerdictRestricted {
				if err := repo.Create(ctx, &domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: id, Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ObservedAt: now.Add(-time.Minute), ConnectionRevision: &revision, RiskScore: "0", NetworkClass: domain.NetworkClassResidential, AnonymizerTraits: []domain.AnonymizerTrait{domain.TraitVPN}}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.oldRevision {
				revision--
			}
			if err := repo.Create(ctx, &domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: runID, NodeLogicalID: id, Kind: domain.ProbeKindIPRisk, Verdict: tc.verdict, ObservedAt: now, ConnectionRevision: &revision, EvidenceData: tc.evidence}); err != nil {
				t.Fatal(err)
			}
			list, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Pagination: domain.Pagination{Page: 1, PageSize: 10}})
			if err != nil || total != 1 || len(list) != 1 {
				t.Fatalf("list count=%d error=%v", total, err)
			}
			detail, err := svc.GetNodeDetailWithRisk(ctx, id, "")
			if err != nil {
				t.Fatal(err)
			}
			for _, view := range []inventory.NodeView{list[0], detail.ToNodeView()} {
				cap := view.Capabilities["ip_risk"]
				if cap.NetworkClass != tc.wantClass || !slices.Equal(cap.AnonymizerTraits, tc.wantTraits) {
					t.Fatalf("current types=%+v", cap)
				}
				if tc.verdict != domain.VerdictAvailable && cap.RiskScore != "" {
					t.Fatal("type-only or restricted result resurrected score")
				}
			}
		})
	}
}
