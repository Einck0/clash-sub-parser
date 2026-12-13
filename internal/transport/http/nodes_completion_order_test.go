package http_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

// Auxiliary capabilities still choose newest completion, even if an earlier
// start (or old connection revision) completes last. DTO validity and the SQL
// filters must consume that same row rather than fall back to an older success.
func TestNodesAuxiliaryCompletionOrderDTOFilterParity(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		oldRevision, tiedCompletion bool
	}{
		{"same-revision-late-completion", false, false},
		{"old-revision-late-completion", true, false},
		{"same-revision-id-tiebreak", false, true},
		{"old-revision-id-tiebreak", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldRevision := tc.oldRevision
			now := time.Now().UTC().Truncate(time.Second)
			completedAt := now.Add(-time.Minute)
			if tc.tiedCompletion {
				completedAt = completedAt.Add(-time.Minute)
			}
			db := newCleanSQLiteDB(t)
			ctx := context.Background()
			const nodeID = "0123456789abcdef0123456789abcdef"
			nodes := sqlite.NewNodeRepository(db)
			if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, DisplayName: "completion-order", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, CreatedAt: now, UpdatedAt: now}}); err != nil {
				t.Fatal(err)
			}
			if err := sqlite.NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: "completion-run", IdempotencyKey: "completion-run", State: domain.ProbeRunStateSucceeded, CreatedAt: now.Add(-time.Hour), DeadlineAt: now}); err != nil {
				t.Fatal(err)
			}
			observations := sqlite.NewProbeObservationRepository(db)
			for _, kind := range []domain.ProbeKind{domain.ProbeKindSpeed, domain.ProbeKindIPRisk} {
				for _, late := range []bool{false, true} {
					revision := int64(1)
					start, finish := now.Add(-5*time.Minute), now.Add(-2*time.Minute)
					id, speed, score := "newer-start-", 5.0, "90"
					if late {
						start, finish = now.Add(-10*time.Minute), now.Add(-time.Minute)
						id, speed, score = "z-older-start-", 100, "10"
						if tc.tiedCompletion {
							finish = completedAt
						}
						if oldRevision {
							revision = 0
						}
					}
					obs := &domain.ProbeObservation{ID: id + string(kind), ProbeRunID: "completion-run", NodeLogicalID: nodeID, Kind: kind, Verdict: domain.VerdictAvailable, ConnectionRevision: &revision, ObservedAt: finish, Attempt: &domain.ProbeAttemptEvidence{Executed: true, Category: "success", StartedAt: start, FinishedAt: finish}}
					if kind == domain.ProbeKindSpeed {
						obs.Throughput = &speed
					} else {
						obs.RiskScore = score
					}
					if err := observations.Create(ctx, obs); err != nil {
						t.Fatal(err)
					}
				}
			}
			// Normalized risk has its own completion-ordered source. Keep its
			// summary and SQL risk filters exercised beside legacy probe scores.
			provider := &domain.IPRiskProviderSettings{Provider: "fixture", SchemaVersion: "v1", Enabled: true, SecretReference: "secret://test/completion", MaxConcurrency: 1, RequestsPerMinute: 60, DailyRequestBudget: 100, PerRequestTimeout: time.Second, MaxResponseBytes: 1024}
			if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, provider); err != nil {
				t.Fatal(err)
			}
			policyID := domain.MustNewUUIDv7()
			policies := sqlite.NewRiskPolicyRevisionRepository(db)
			policy := domain.RiskPolicy{RevisionID: policyID, ProviderSelection: domain.RiskProviderSelection{Mode: domain.RiskFusionSingleProvider, Providers: []domain.ProviderRef{{Provider: "fixture", SchemaVersion: "v1"}}}, MaxObservationAge: time.Hour, MinimumConfidence: 50, ScoreBands: []domain.ScoreBand{{Min: 0, Max: 49, Band: domain.RiskBandLow, Action: domain.RiskActionAllow}, {Min: 50, Max: 100, Band: domain.RiskBandCritical, Action: domain.RiskActionBlock}}, UnknownAction: domain.RiskActionReview}
			if err := policies.Create(ctx, &domain.RiskPolicyRevision{RiskPolicy: policy, CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if err := policies.SetActive(ctx, policyID, true); err != nil {
				t.Fatal(err)
			}
			for index, score := range []int{90, 10} {
				confidence := 90
				id := "019b0000-0000-7000-8000-000000000001"
				at := now.Add(-2 * time.Minute)
				if index == 1 {
					id = "019b0000-0000-7000-8000-000000000002"
					at = now.Add(-time.Minute)
				}
				probeID := "newer-start-ip_risk"
				if index == 1 {
					probeID = "z-older-start-ip_risk"
				}
				if err := sqlite.NewIPRiskObservationRepository(db).Create(ctx, &domain.IPRiskObservation{ID: id, ProbeObservationID: &probeID, NodeLogicalID: nodeID, ExitIdentityDigest: "sha256:" + strings.Repeat("a", 64), Provider: "fixture", ProviderSchemaVersion: "v1", ObservedAt: at, ExpiresAt: now.Add(time.Hour), Status: domain.IPRiskStatusAvailable, Score: &score, Confidence: &confidence, NetworkClass: domain.NetworkClassDatacenter, AnonymizerTraits: []domain.AnonymizerTrait{}, EvidenceDigest: "sha256:" + strings.Repeat("b", 64), RedactedSummary: "completion fixture"}); err != nil {
					t.Fatal(err)
				}
			}
			router := speedTestRouter(db, inventory.WithProbeObservationRepository(observations), inventory.WithClock(func() time.Time { return now }))
			baseURL := "/api/v1/nodes?scope=all_assets&sort_by=display_name"
			wantVisible := !oldRevision
			for _, query := range []string{"", "&speed_min_kib_s=100", "&ip_risk_score_max=10", "&ip_risk_band=low", "&speed_min_kib_s=101", "&ip_risk_score_max=9"} {
				rec, response := getNodesPaginated(t, router, baseURL+query, testAdminToken)
				if rec.Code != http.StatusOK {
					t.Fatalf("%s: %d %s", query, rec.Code, rec.Body.String())
				}
				wantCount := 0
				if query == "" || wantVisible && query != "&speed_min_kib_s=101" && query != "&ip_risk_score_max=9" {
					wantCount = 1
				}
				if response.Data.Total != wantCount || len(response.Data.Items) != wantCount {
					t.Fatalf("%s: total=%d items=%d want=%d", query, response.Data.Total, len(response.Data.Items), wantCount)
				}
				if wantCount == 0 {
					continue
				}
				view := response.Data.Items[0]
				speed, risk := view.Capabilities["speed"], view.Capabilities["ip_risk"]
				if !speed.ObservedAt.Equal(completedAt) || !risk.ObservedAt.Equal(completedAt) {
					t.Fatalf("DTO did not choose newest completion: speed=%+v risk=%+v", speed, risk)
				}
				if wantVisible {
					if speed.Stale || speed.Throughput == nil || *speed.Throughput != 100 || risk.Stale || risk.RiskScore != "10" {
						t.Fatalf("DTO/filter disagree on completed evidence: speed=%+v risk=%+v", speed, risk)
					}
				} else if !speed.Stale || !risk.Stale || speed.Throughput == nil || *speed.Throughput != 100 || risk.RiskScore != "10" {
					t.Fatalf("old revision was made current: speed=%+v risk=%+v", speed, risk)
				}
			}
			for _, band := range []string{"low", "critical", "unknown"} {
				rec, response := getNodesPaginated(t, router, baseURL+"&risk_band="+band, testAdminToken)
				want := 0
				if band == "low" && !oldRevision || band == "unknown" && oldRevision {
					want = 1
				}
				if rec.Code != http.StatusOK || response.Data.Total != want || len(response.Data.Items) != want {
					t.Fatalf("normalized risk %s: status=%d total=%d items=%d", band, rec.Code, response.Data.Total, len(response.Data.Items))
				}
				if want == 1 {
					summary := response.Data.Items[0].IPRiskSummary
					wantBand, wantDecision := domain.RiskBandLow, domain.RiskActionAllow
					if oldRevision {
						wantBand, wantDecision = domain.RiskBandUnknown, domain.RiskActionReview
					}
					if summary == nil || summary.RiskBand != wantBand || summary.Decision != wantDecision {
						t.Fatalf("normalized summary/filter disagree: %+v", summary)
					}
				}
			}
		})
	}
}
