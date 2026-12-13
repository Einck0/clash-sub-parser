package sqlite_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func TestRiskSamplePrecisionAndLatestConsumerAgreement(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	nodes, observations := sqlite.NewNodeRepository(db), sqlite.NewProbeObservationRepository(db)
	runs := sqlite.NewProbeRunRepository(db)
	const nodeID = "node_aaaaaaaaaaaaaaaa"
	if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, DisplayName: "Risk precision", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
		t.Fatal(err)
	}
	node, err := nodes.GetByLogicalID(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	if err := runs.Create(ctx, &domain.ProbeRun{ID: "risk-precision", IdempotencyKey: "risk-precision", State: domain.ProbeRunStateSucceeded, DeadlineAt: base}); err != nil {
		t.Fatal(err)
	}
	// IDs deliberately sort opposite to time. The old row's exact-second
	// spelling must not outrank the later fractional sample in either reader.
	old := domain.ProbeObservation{ID: "zz-old-risk", ProbeRunID: "risk-precision", NodeLogicalID: nodeID, Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &node.ConnectionRevision, ObservedAt: base, RiskScore: "0"}
	if err := observations.Create(ctx, &old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE probe_observations SET observed_at=? WHERE id=?`, base.Format(time.RFC3339), old.ID); err != nil {
		t.Fatal(err)
	}
	current := old
	current.ID, current.ObservedAt, current.RiskScore, current.EvidenceData = "aa-current-risk", base.Add(time.Nanosecond), "40", ""
	if err := observations.Create(ctx, &current); err != nil {
		t.Fatal(err)
	}
	stored, err := observations.GetByID(ctx, current.ID)
	if err != nil || !stored.ObservedAt.Equal(current.ObservedAt) {
		t.Fatalf("lost sample precision: %+v %v", stored, err)
	}
	latest, err := observations.ListLatestByNodes(ctx, []string{nodeID}, []domain.ProbeKind{domain.ProbeKindIPRisk})
	if err != nil || latest[nodeID][domain.ProbeKindIPRisk].ID != current.ID {
		t.Fatalf("wrong latest risk: %+v %v", latest, err)
	}
	t.Run("chronological history and linked projection", func(t *testing.T) {
		byNode, err := observations.ListByNode(ctx, nodeID, 1)
		if err != nil || len(byNode) != 1 || byNode[0].ID != current.ID || !byNode[0].ObservedAt.Equal(current.ObservedAt) {
			t.Fatalf("node history limit returned wrong sample: %+v %v", byNode, err)
		}
		byRun, err := observations.ListByRun(ctx, old.ProbeRunID)
		if err != nil || len(byRun) != 2 || byRun[0].ID != old.ID || byRun[1].ID != current.ID {
			t.Fatalf("ascending run timeline out of order: %+v %v", byRun, err)
		}
		const admin = "risk-history-test-admin"
		router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: admin, ProbeService: probe.NewService(runs), ProbeRunRepository: runs, ProbeObservationRepository: observations})
		riskRepo := sqlite.NewIPRiskObservationRepository(db)
		settings := budgetSettings()
		if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, &settings); err != nil {
			t.Fatal(err)
		}
		canonicalIDs := make(map[string]string)
		for _, sample := range []domain.ProbeObservation{old, current} {
			score, err := strconv.Atoi(sample.RiskScore)
			if err != nil {
				t.Fatal(err)
			}
			risk := domain.IPRiskObservation{ID: domain.MustNewUUIDv7(), NodeLogicalID: nodeID, Provider: settings.Provider, ProviderSchemaVersion: settings.SchemaVersion, Status: domain.IPRiskStatusAvailable, NetworkClass: domain.NetworkClassUnknown, Score: &score, ObservedAt: sample.ObservedAt, ExpiresAt: sample.ObservedAt.Add(time.Hour), ProbeObservationID: &sample.ID, ExitIdentityDigest: "sha256:" + strings.Repeat("a", 64), EvidenceDigest: "sha256:" + strings.Repeat("b", 64)}
			if err := riskRepo.Create(ctx, &risk); err != nil {
				t.Fatal(err)
			}
			canonicalIDs[sample.ID] = risk.ID
		}
		for i, want := range []domain.ProbeObservation{current, old} {
			page := i + 1
			req := httptest.NewRequest(http.MethodGet, "/api/v1/nodes/"+nodeID+"/observations?page_size=1&page="+strconv.Itoa(page), nil)
			req.Header.Set("Authorization", "Bearer "+admin)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			var result struct {
				Data transporthttp.PaginatedData[domain.ProbeObservation] `json:"data"`
			}
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Data.Total != 2 || len(result.Data.Items) != 1 || result.Data.Items[0].ID != want.ID || !result.Data.Items[0].ObservedAt.Equal(want.ObservedAt) {
				t.Fatalf("wrong HTTP history page %d: %d %+v", page, rec.Code, result.Data)
			}
			rows, total, err := riskRepo.List(ctx, domain.IPRiskObservationFilter{NodeLogicalID: nodeID, Page: page, PageSize: 1})
			if err != nil || total != 2 || len(rows) != 1 || rows[0].ID != canonicalIDs[want.ID] || rows[0].ProbeObservationID == nil || *rows[0].ProbeObservationID != want.ID || !rows[0].ObservedAt.Equal(want.ObservedAt) {
				t.Fatalf("canonical history diverged from probe page %d: %+v %v", page, rows, err)
			}
		}
	})
	max := 100
	tooEarly, count, err := nodes.List(ctx, domain.NodeFilter{IPRiskScoreMax: &max, Now: &base, LogicalIDs: []string{nodeID}})
	if err != nil || count != 0 || len(tooEarly) != 0 {
		t.Fatal("subsecond future observation classified as a current score")
	}
	asOf := base.Add(time.Second)
	for _, max := range []int{0, 40} {
		want := 0
		if max == 40 {
			want = 1
		}
		rows, total, err := nodes.List(ctx, domain.NodeFilter{IPRiskScoreMax: &max, Now: &asOf, LogicalIDs: []string{nodeID}})
		if err != nil || total != want || len(rows) != want {
			t.Fatalf("filter/read selection diverged: max=%d total=%d err=%v", max, total, err)
		}
	}
	// A newer failed attempt invalidates the score instead of exposing an old
	// available sample to list filters or the ordinary latest reader.
	current.ID, current.ObservedAt, current.Verdict, current.RiskScore, current.EvidenceData = "aaa-failed-risk", base.Add(2*time.Nanosecond), domain.VerdictError, "", ""
	if err := observations.Create(ctx, &current); err != nil {
		t.Fatal(err)
	}
	rows, total, err := nodes.List(ctx, domain.NodeFilter{IPRiskScoreMax: &max, Now: &asOf, LogicalIDs: []string{nodeID}})
	if err != nil || total != 0 || len(rows) != 0 {
		t.Fatal("latest failure resurrected a prior risk score")
	}
	latest, err = observations.ListLatestByNodes(ctx, []string{nodeID}, []domain.ProbeKind{domain.ProbeKindIPRisk})
	if err != nil || latest[nodeID][domain.ProbeKindIPRisk].ID != current.ID {
		t.Fatal("latest failure missing from ordinary readback")
	}
}
