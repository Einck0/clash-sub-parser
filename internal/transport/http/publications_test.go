package http_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func setupPublicationTestRouter(t *testing.T, db *sql.DB, extraOptions ...publication.Option) (http.Handler, *publication.Service) {
	t.Helper()
	routerCfg := newTestRouterConfig(true)
	auditRepo := sqlite.NewAuditRepository(db)
	policyRepo := sqlite.NewPolicyRepository(db)
	revRepo := sqlite.NewRevisionRepository(db)
	nodeRepo := sqlite.NewNodeRepository(db)
	riskPolicyRepo := sqlite.NewRiskPolicyRevisionRepository(db)
	riskBindingRepo := sqlite.NewRiskPolicyGroupBindingRepository(db)
	riskObsRepo := sqlite.NewIPRiskObservationRepository(db)

	ipriskSvc := iprisk.NewService(
		riskObsRepo,
		riskPolicyRepo,
		iprisk.WithBindingRepository(riskBindingRepo),
		iprisk.WithGroupRepository(policyRepo),
		iprisk.WithNodeRepository(nodeRepo),
		iprisk.WithAuditRepository(auditRepo),
	)

	pubOptions := []publication.Option{
		publication.WithPolicyRepository(policyRepo),
		publication.WithRevisionRepository(revRepo),
		publication.WithNodeRepository(nodeRepo),
		publication.WithConsistentFactsLoader(sqlite.NewConsistentFactsLoader(db)),
		publication.WithIPRiskService(ipriskSvc),
		publication.WithRiskPolicyRepository(riskPolicyRepo),
		publication.WithRiskBindingRepository(riskBindingRepo),
		publication.WithRiskObservationRepository(riskObsRepo),
	}
	pubOptions = append(pubOptions, extraOptions...)
	pubSvc := publication.NewService(auditRepo, pubOptions...)

	routerCfg.PublicationService = pubSvc
	routerCfg.IPRiskService = ipriskSvc
	routerCfg.RiskPolicyRepository = riskPolicyRepo
	routerCfg.RiskBindingRepository = riskBindingRepo
	routerCfg.IsSubscriptionLinkToken = pubSvc.IsSubscriptionLinkToken
	routerCfg.AuditRepository = auditRepo

	return transporthttp.NewRouter(routerCfg), pubSvc
}

func attachTestNodeToEnabledSub(t *testing.T, db *sql.DB, nodeIDs ...string) {
	t.Helper()
	ctx := context.Background()
	subID := "sub-test-" + domain.MustNewUUIDv7()
	fetchID := "fetch-test-" + domain.MustNewUUIDv7()
	now := domain.NowUTC().Format(time.RFC3339)
	if _, err := db.ExecContext(ctx, `INSERT INTO subscriptions (id, name, source_url_secret_ref, enabled, revision, created_at, updated_at) VALUES (?, 'Sub Test', 'secret://test', 1, 'rev1', ?, ?);`, subID, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO subscription_fetches (id, subscription_id, started_at, finished_at, outcome) VALUES (?, ?, ?, ?, 'success');`, fetchID, subID, now, now); err != nil {
		t.Fatal(err)
	}
	for _, nodeID := range nodeIDs {
		if _, err := db.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id) VALUES (?, ?, ?);`, nodeID, subID, fetchID); err != nil {
			t.Fatal(err)
		}
	}
	sqlitetest.AdoptSourceFixture(t, db, subID, fetchID)
}

func seedSamplePolicyData(t *testing.T, db *sql.DB) (string, string) {
	t.Helper()
	ctx := context.Background()
	nodeRepo := sqlite.NewNodeRepository(db)
	nodeID := domain.ComputeNodeLogicalID(domain.ProtocolTrojan, "tokyo.example.com", 443, nil)
	if err := nodeRepo.UpsertBatch(ctx, []domain.Node{{
		LogicalID: nodeID, Protocol: domain.ProtocolTrojan, DisplayName: "Tokyo-01",
		Server: "tokyo.example.com", Port: 443,
		Credentials: domain.InboundProtocolCredential{Password: "tokyo-trojan-password"},
		Active:      true, UpdatedAt: domain.NowUTC(),
	}}); err != nil {
		t.Fatal(err)
	}
	attachTestNodeToEnabledSub(t, db, nodeID)

	revRepo := sqlite.NewRevisionRepository(db)
	revID, _ := domain.NewUUIDv7()
	if err := revRepo.Create(ctx, &domain.ConfigurationRevision{
		ID: revID, ContentDigest: "sha256:rev-digest", State: domain.RevisionStateDraft, CreatedAt: domain.NowUTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := revRepo.SetActive(ctx, revID); err != nil {
		t.Fatal(err)
	}

	policyRepo := sqlite.NewPolicyRepository(db)
	groupID, _ := domain.NewUUIDv7()
	edgeID, _ := domain.NewUUIDv7()
	if err := policyRepo.CreateGroup(ctx, &domain.NodeGroup{ID: groupID, Name: "ProxyGroup", GroupType: domain.GroupTypeSelect, CreatedAt: domain.NowUTC(), UpdatedAt: domain.NowUTC()}); err != nil {
		t.Fatal(err)
	}
	if err := policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{{ID: edgeID, ParentGroupID: groupID, NodeLogicalID: &nodeID, Position: 0}}); err != nil {
		t.Fatal(err)
	}
	ruleID, _ := domain.NewUUIDv7()
	if err := policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{Enabled: true, ID: ruleID, RevisionID: revID, TargetGroupID: groupID, Expression: "MATCH", Position: 0}); err != nil {
		t.Fatal(err)
	}
	return revID, nodeID
}

func previewRequest(router http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func assertNoSnapshotID(t *testing.T, body []byte) {
	t.Helper()
	if strings.Contains(string(body), `"snapshot_id"`) || strings.Contains(string(body), `"publication_id"`) {
		t.Fatalf("response contains removed frozen identifier: %s", body)
	}
}

func assertNoFrozenPublicationTable(t *testing.T, db *sql.DB) {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('publications','publication_payload_refs')`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("frozen publication schema remains: %d tables", count)
	}
}

func TestAdminPublicationPreflightEndpoint(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)

	rec := previewRequest(router, "/api/v1/publications/preflight", `{"target":"singbox"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("preflight failed: %d %s", rec.Code, rec.Body.String())
	}
	assertNoSnapshotID(t, rec.Body.Bytes())
}

func TestAdminPreviewSuccessIsEphemeral(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)
	for _, target := range []string{"mihomo", "singbox", "surge", "qx"} {
		for _, suffix := range []string{"", "?format=raw"} {
			rec := previewRequest(router, "/api/v1/publications/preview"+suffix, `{"target":"`+target+`"}`)
			if rec.Code != http.StatusOK || len(rec.Body.Bytes()) == 0 {
				t.Fatalf("preview %s%s failed: %d %s", target, suffix, rec.Code, rec.Body.String())
			}
			assertNoSnapshotID(t, rec.Body.Bytes())
		}
	}
	assertNoFrozenPublicationTable(t, db)
}

func TestAdminPreviewUsesRealFourTargetCompilersWithoutFrozenState(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)
	for _, target := range []string{"mihomo", "singbox", "surge", "qx"} {
		t.Run(target, func(t *testing.T) {
			jsonRec := previewRequest(router, "/api/v1/publications/preview", `{"target":"`+target+`"}`)
			if jsonRec.Code != http.StatusOK {
				t.Fatalf("real compiler preview returned %d: %s", jsonRec.Code, jsonRec.Body.String())
			}
			var response struct {
				Data struct {
					Target        string `json:"target"`
					Content       string `json:"content"`
					ContentType   string `json:"content_type"`
					ContentDigest string `json:"content_digest"`
				} `json:"data"`
			}
			if err := json.Unmarshal(jsonRec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Data.Target != target || response.Data.Content == "" || response.Data.ContentType == "" || response.Data.ContentDigest == "" || !strings.Contains(response.Data.Content, "Tokyo-01") {
				t.Fatalf("compiler response missing target/artifact/seed node: %+v", response.Data)
			}
			assertNoSnapshotID(t, jsonRec.Body.Bytes())

			rawRec := previewRequest(router, "/api/v1/publications/preview?format=raw", `{"target":"`+target+`"}`)
			if rawRec.Code != http.StatusOK || rawRec.Body.Len() == 0 || !strings.Contains(rawRec.Body.String(), "Tokyo-01") {
				t.Fatalf("raw compiler preview returned %d: %s", rawRec.Code, rawRec.Body.String())
			}
			filenames := map[string]string{
				"mihomo":  "mihomo.yaml",
				"singbox": "sing-box.json",
				"surge":   "surge.conf",
				"qx":      "quantumult-x.conf",
			}
			wantDisposition := `inline; filename="` + filenames[target] + `"`
			if rawRec.Header().Get("Cache-Control") != "no-store" || rawRec.Header().Get("Content-Disposition") != wantDisposition {
				t.Fatalf("raw preview headers = %v, want inline filename and no-store", rawRec.Header())
			}
		})
	}
	assertNoFrozenPublicationTable(t, db)
}

func TestAdminPreviewJSONAndRawErrorsHaveNoFrozenReference(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	cases := []struct {
		name string
		body string
		code int
	}{
		{name: "invalid json", body: `{invalid`, code: http.StatusUnprocessableEntity},
		{name: "missing target", body: `{}`, code: http.StatusUnprocessableEntity},
		{name: "unknown target", body: `{"target":"unknown-compiler"}`, code: http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, suffix := range []string{"", "?format=raw"} {
				rec := previewRequest(router, "/api/v1/publications/preview"+suffix, tc.body)
				if rec.Code != tc.code {
					t.Fatalf("got %d, want %d: %s", rec.Code, tc.code, rec.Body.String())
				}
				if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
					t.Fatalf("error must remain JSON for %s: %v", suffix, rec.Header())
				}
				assertNoSnapshotID(t, rec.Body.Bytes())
			}
		})
	}
}

func TestAdminPreviewNoActiveRevisionIsConflictWithoutSnapshotID(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	for _, suffix := range []string{"", "?format=raw"} {
		rec := previewRequest(router, "/api/v1/publications/preview"+suffix, `{"target":"singbox"}`)
		if rec.Code != http.StatusConflict {
			t.Fatalf("got %d, want 409: %s", rec.Code, rec.Body.String())
		}
		assertNoSnapshotID(t, rec.Body.Bytes())
	}
}

func TestRemovedFrozenPublicationRoutesAreNotUsable(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	adminRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/publications"},
		{http.MethodPost, "/api/v1/publications/"},
		{http.MethodGet, "/api/v1/publications/pub-123"},
		{http.MethodPost, "/api/v1/publications/pub-123/revoke"},
		{http.MethodDelete, "/api/v1/publications/pub-123"},
	}
	for _, route := range adminRoutes {
		req := httptest.NewRequest(route.method, route.path, nil)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s with admin identity returned %d, want 404", route.method, route.path, rec.Code)
		}
	}
	for _, path := range []string{"/publish/v1/pub-123", "/p/pub-123"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			req := httptest.NewRequest(method, path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s returned %d, want 404", method, path, rec.Code)
			}
		}
	}
}

func TestWriteDomainErrorDoesNotLeakUnexpectedDetails(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	transporthttp.WriteDomainError(rec, req, errors.New("postgres://secret@host/db"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("got %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "postgres") || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("unexpected error leaked: %s", rec.Body.String())
	}
}
