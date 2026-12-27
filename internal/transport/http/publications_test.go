package http_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	"clash-sub-parser/internal/resolver"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func setupPublicationTestRouter(t *testing.T, db *sql.DB, extraOptions ...publication.Option) (http.Handler, *publication.Service) {
	t.Helper()
	routerCfg := newTestRouterConfig(true)
	pubRepo := sqlite.NewPublicationRepository(db)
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
	pubSvc := publication.NewService(
		pubRepo,
		auditRepo,
		pubOptions...,
	)

	routerCfg.PublicationService = pubSvc
	routerCfg.IPRiskService = ipriskSvc
	routerCfg.RiskPolicyRepository = riskPolicyRepo
	routerCfg.RiskBindingRepository = riskBindingRepo
	routerCfg.PublicationTokenValidator = func(ctx context.Context, publicationID, token string) (bool, error) {
		return pubSvc.ValidateToken(ctx, publicationID, token)
	}
	routerCfg.IsPublicationToken = func(ctx context.Context, token string) bool {
		return pubSvc.IsPublicationToken(ctx, token)
	}
	routerCfg.AuditRepository = auditRepo

	return transporthttp.NewRouter(routerCfg), pubSvc
}

// attachTestNodeToEnabledSub attaches seeded nodes to an enabled subscription with a successful fetch.
func attachTestNodeToEnabledSub(t *testing.T, db *sql.DB, nodeIDs ...string) {
	t.Helper()
	ctx := context.Background()
	subID := "sub-test-" + domain.MustNewUUIDv7()
	fetchID := "fetch-test-" + domain.MustNewUUIDv7()
	nowStr := domain.NowUTC().Format(time.RFC3339)
	_, err := db.ExecContext(ctx, `INSERT INTO subscriptions (id, name, source_url_secret_ref, enabled, revision, created_at, updated_at) VALUES (?, 'Sub Test', 'secret://test', 1, 'rev1', ?, ?);`, subID, nowStr, nowStr)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO subscription_fetches (id, subscription_id, started_at, finished_at, outcome) VALUES (?, ?, ?, ?, 'success');`, fetchID, subID, nowStr, nowStr)
	if err != nil {
		t.Fatal(err)
	}
	for _, nid := range nodeIDs {
		_, err = db.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id) VALUES (?, ?, ?);`, nid, subID, fetchID)
		if err != nil {
			t.Fatal(err)
		}
	}
	sqlitetest.AdoptSourceFixture(t, db, subID, fetchID)
}

// seedSamplePolicyData sets up an active revision, a node, a policy group, and rules.
func seedSamplePolicyData(t *testing.T, db *sql.DB) (string, string) {
	t.Helper()
	ctx := context.Background()

	// 1. Insert Node
	nodeRepo := sqlite.NewNodeRepository(db)
	nodeID := domain.ComputeNodeLogicalID(domain.ProtocolTrojan, "tokyo.example.com", 443, nil)
	err := nodeRepo.UpsertBatch(ctx, []domain.Node{
		{
			LogicalID:   nodeID,
			Protocol:    domain.ProtocolTrojan,
			DisplayName: "Tokyo-01",
			Server:      "tokyo.example.com",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{
				Password: "tokyo-trojan-password",
			},
			Active:    true,
			UpdatedAt: domain.NowUTC(),
		},
	})
	if err != nil {
		t.Fatalf("failed to insert node: %v", err)
	}
	attachTestNodeToEnabledSub(t, db, nodeID)

	// 2. Insert Revision
	revRepo := sqlite.NewRevisionRepository(db)
	revID, _ := domain.NewUUIDv7()
	err = revRepo.Create(ctx, &domain.ConfigurationRevision{
		ID:            revID,
		ContentDigest: "sha256:rev-digest",
		State:         domain.RevisionStateDraft,
		CreatedAt:     domain.NowUTC(),
	})
	if err != nil {
		t.Fatalf("failed to create revision: %v", err)
	}
	if err := revRepo.SetActive(ctx, revID); err != nil {
		t.Fatalf("failed to set active revision: %v", err)
	}

	// 3. Insert Group and Edges
	policyRepo := sqlite.NewPolicyRepository(db)
	groupID, _ := domain.NewUUIDv7()
	edgeID, _ := domain.NewUUIDv7()
	err = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
		ID:        groupID,
		Name:      "ProxyGroup",
		GroupType: domain.GroupTypeSelect,
		CreatedAt: domain.NowUTC(),
		UpdatedAt: domain.NowUTC(),
	})
	if err != nil {
		t.Fatalf("failed to create group: %v", err)
	}
	err = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
		{
			ID:            edgeID,
			ParentGroupID: groupID,
			NodeLogicalID: &nodeID,
			Position:      0,
		},
	})
	if err != nil {
		t.Fatalf("failed to set edges: %v", err)
	}

	// 4. Insert Policy Rule
	ruleID, _ := domain.NewUUIDv7()
	err = policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
		Enabled:       true,
		ID:            ruleID,
		RevisionID:    revID,
		TargetGroupID: groupID,
		Expression:    "MATCH",
		Position:      0,
	})
	if err != nil {
		t.Fatalf("failed to create rule: %v", err)
	}

	return revID, nodeID
}

func previewPublicationFixture(t *testing.T, ctx context.Context, svc *publication.Service, target domain.CompilerTarget) string {
	t.Helper()
	preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: target, ActorKind: domain.ActorKindAdmin})
	if err != nil {
		t.Fatalf("preview fixture: %v", err)
	}
	if preview.SnapshotID == "" {
		t.Fatal("preview fixture did not create a frozen draft")
	}
	return preview.SnapshotID
}

type publicationCreateResponse struct {
	Data struct {
		Publication struct {
			ID             string `json:"id"`
			Target         string `json:"target"`
			SnapshotDigest string `json:"snapshot_digest"`
			State          string `json:"state"`
		} `json:"publication"`
		RawToken       string `json:"raw_token"`
		ExportURL      string `json:"export_url"`
		ContentDigest  string `json:"content_digest"`
		SnapshotDigest string `json:"snapshot_digest"`
		ContentType    string `json:"content_type"`
		Filename       string `json:"filename"`
	} `json:"data"`
}

type previewResponse struct {
	Data struct {
		SnapshotID     string `json:"snapshot_id"`
		Target         string `json:"target"`
		SnapshotDigest string `json:"snapshot_digest"`
		ContentDigest  string `json:"content_digest"`
		Content        string `json:"content"`
		ContentType    string `json:"content_type"`
		Filename       string `json:"filename"`
	} `json:"data"`
}

func TestPublicationClientExportAuthModes(t *testing.T) {
	db := newCleanSQLiteDB(t)
	seedSamplePolicyData(t, db)
	pubRepo := sqlite.NewPublicationRepository(db)
	svc := publication.NewService(pubRepo, sqlite.NewAuditRepository(db),
		publication.WithPolicyRepository(sqlite.NewPolicyRepository(db)),
		publication.WithRevisionRepository(sqlite.NewRevisionRepository(db)),
		publication.WithNodeRepository(sqlite.NewNodeRepository(db)),
		publication.WithConsistentFactsLoader(sqlite.NewConsistentFactsLoader(db)))
	res, err := svc.Publish(context.Background(), publication.PublishCommand{SnapshotID: previewPublicationFixture(t, context.Background(), svc, domain.TargetSingBox), Target: domain.TargetSingBox, ActorKind: domain.ActorKindAdmin, RequestID: "auth-modes"})
	if err != nil {
		t.Fatal(err)
	}
	if svc.IsPublicationToken(context.Background(), "pub_not_issued") {
		t.Fatal("unknown publication-looking token must not be recognized as valid export credential")
	}
	holder := transporthttp.NewDynamicTokenHolder(transporthttp.TokenHolderConfig{InitialToken: "shared-master", HashCost: transporthttp.MinHashCost})
	router := transporthttp.NewRouter(transporthttp.RouterConfig{TokenHolder: holder, PublicationService: svc, IsPublicationToken: svc.IsPublicationToken})
	request := func(path, bearer string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	url := "/publish/v1/" + res.Publication.ID
	cases := []struct {
		name, path, bearer string
		want               int
	}{
		{"publication token query", url + "?token=" + res.RawToken, "", http.StatusOK},
		{"master bearer", url, "shared-master", http.StatusOK},
		{"master query short path", "/p/" + res.Publication.ID + "?token=shared-master", "", http.StatusOK},
		{"invalid", url + "?token=incorrect", "", http.StatusUnauthorized},
		{"unknown publication-shaped token", url, "pub_not_issued", http.StatusUnauthorized},
		{"missing", url, "", http.StatusUnauthorized},
		{"unknown short path", "/p/nonexistent?token=shared-master", "", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(tc.path, tc.bearer)
			if rec.Code != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, rec.Code, rec.Body.String())
			}
			if tc.want == http.StatusOK && (rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("ETag") == "" || len(rec.Body.Bytes()) == 0) {
				t.Fatalf("missing artifact or headers: %d %+v", rec.Code, rec.Header())
			}
		})
	}
	// Export protection must still accept publication tokens when there is no master token.
	if err := holder.UpdateToken(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if rec := request(url+"?token="+res.RawToken, ""); rec.Code != http.StatusOK {
		t.Fatalf("publication token must work without a configured master: %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(url, "shared-master"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("removed master token must fail: %d", rec.Code)
	}
	holder.SetAuthSwitches(true, false)
	for _, path := range []string{url, url + "?token=incorrect", "/p/" + res.Publication.ID} {
		if rec := request(path, ""); rec.Code != http.StatusOK {
			t.Fatalf("open export %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := request("/p/nonexistent", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown publication in open mode: %d", rec.Code)
	}
}

func TestPublicationClientHandlerMapsFrozenArtifactFailures(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, svc := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)

	published, err := svc.Publish(context.Background(), publication.PublishCommand{SnapshotID: previewPublicationFixture(t, context.Background(), svc, domain.TargetSingBox), Target: domain.TargetSingBox, ActorKind: domain.ActorKindAdmin, RequestID: "integrity-handler"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE publications SET content = ? WHERE id = ?`, []byte("corrupted frozen content"), published.Publication.ID); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", published.Publication.ID, published.RawToken), nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("corrupt frozen content status %d: %s", rec.Code, rec.Body.String())
	}
	var corrupt struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &corrupt); err != nil || corrupt.Code != "publication_content_integrity_failed" {
		t.Fatalf("unexpected corrupt artifact response: %s", rec.Body.String())
	}

	rawToken := "legacy-unavailable-token"
	hash := sha256.Sum256([]byte(rawToken))
	legacyID := "legacy-unavailable-publication"
	if _, err := db.Exec(`INSERT INTO publications (id, target, snapshot_digest, token_hash, state, created_at) VALUES (?, ?, ?, ?, ?, ?)`, legacyID, domain.TargetSingBox, "legacy-snapshot", hex.EncodeToString(hash[:]), domain.PublicationStateActive, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	legacyReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", legacyID, rawToken), nil)
	legacyRec := httptest.NewRecorder()
	router.ServeHTTP(legacyRec, legacyReq)
	if legacyRec.Code != http.StatusConflict {
		t.Fatalf("unavailable frozen content status %d: %s", legacyRec.Code, legacyRec.Body.String())
	}
	var unavailable struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(legacyRec.Body.Bytes(), &unavailable); err != nil || unavailable.Code != "publication_artifact_unavailable" {
		t.Fatalf("unexpected unavailable artifact response: %s", legacyRec.Body.String())
	}
}

func TestPublicationClientSubscriptionEndpoint(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, pubSvc := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)

	// Publish for SingBox
	ctx := context.Background()
	pubRes, err := pubSvc.Publish(ctx, publication.PublishCommand{
		SnapshotID: previewPublicationFixture(t, ctx, pubSvc, domain.TargetSingBox),
		Target:     domain.TargetSingBox,
		ActorKind:  domain.ActorKindAdmin,
		RequestID:  "req-pub-clash",
	})
	if err != nil {
		t.Fatalf("publish failed: %v", err)
	}

	pubID := pubRes.Publication.ID
	rawToken := pubRes.RawToken

	// 1. Success via query param token
	t.Run("success_via_query_param", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d. body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "json") {
			t.Fatalf("expected Content-Type json, got %s", rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("X-Content-Digest") != pubRes.ContentDigest {
			t.Fatalf("expected X-Content-Digest %s, got %s", pubRes.ContentDigest, rec.Header().Get("X-Content-Digest"))
		}
		if rec.Header().Get("X-Snapshot-Digest") != pubRes.SnapshotDigest {
			t.Fatalf("expected X-Snapshot-Digest %s, got %s", pubRes.SnapshotDigest, rec.Header().Get("X-Snapshot-Digest"))
		}
		if !strings.Contains(rec.Header().Get("Content-Disposition"), "sing-box.json") {
			t.Fatalf("expected Content-Disposition with sing-box.json, got %s", rec.Header().Get("Content-Disposition"))
		}
		body := rec.Body.String()
		if !strings.Contains(body, "outbounds") || !strings.Contains(body, "Tokyo-01") {
			t.Fatalf("served body missing expected singbox configuration content: %s", body)
		}
	})

	// Both the standard and historical short routes serve the same artifact.
	t.Run("short_path_success", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/p/%s?token=%s", pubID, rawToken), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Content-Digest") != pubRes.ContentDigest {
			t.Fatalf("short path: %d %s", rec.Code, rec.Body.String())
		}
	})

	// 2. Success via Authorization: Bearer token
	t.Run("success_via_bearer_header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s", pubID), nil)
		req.Header.Set("Authorization", "Bearer "+rawToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}
		if rec.Header().Get("X-Content-Digest") != pubRes.ContentDigest {
			t.Fatalf("expected X-Content-Digest %s, got %s", pubRes.ContentDigest, rec.Header().Get("X-Content-Digest"))
		}
	})

	// 3. Missing token returns 401 Unauthorized
	t.Run("missing_token_returns_401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s", pubID), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected status 401, got %d", rec.Code)
		}
	})

	// 4. Invalid token returns 401 Unauthorized
	t.Run("invalid_token_returns_401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=wrong-token", pubID), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected status 401, got %d", rec.Code)
		}
	})

	// 5. Unknown publication returns 404 Not Found
	t.Run("unknown_publication_returns_404", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/0191e4a0-0000-7000-8000-000000000099?token=%s", rawToken), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected status 404, got %d", rec.Code)
		}
	})
}

func TestPublicationRevocationRejectionNoFallback(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, pubSvc := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)

	ctx := context.Background()
	pubRes, err := pubSvc.Publish(ctx, publication.PublishCommand{
		SnapshotID: previewPublicationFixture(t, ctx, pubSvc, domain.TargetSingBox),
		Target:     domain.TargetSingBox,
		ActorKind:  domain.ActorKindAdmin,
		RequestID:  "req-pub-singbox",
	})
	if err != nil {
		t.Fatalf("publish failed: %v", err)
	}

	pubID := pubRes.Publication.ID
	rawToken := pubRes.RawToken

	// 1. Before revocation, publication is accessible
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 before revocation, got %d", rec.Code)
	}

	// 2. Revoke publication via admin API
	revokeReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/publications/%s/revoke", pubID), nil)
	revokeReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	revokeRec := httptest.NewRecorder()
	router.ServeHTTP(revokeRec, revokeReq)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for revoke, got %d. body: %s", revokeRec.Code, revokeRec.Body.String())
	}

	// 3. After revocation, export URL MUST return 403 Forbidden (publication_revoked), NEVER fallback!
	reqAfter := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
	recAfter := httptest.NewRecorder()
	router.ServeHTTP(recAfter, reqAfter)

	if recAfter.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 Forbidden for revoked publication, got %d. body: %s", recAfter.Code, recAfter.Body.String())
	}

	var errResp testErrorResponse
	if err := json.Unmarshal(recAfter.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("failed to decode error body: %v", err)
	}
	if errResp.Code != "publication_revoked" {
		t.Fatalf("expected error code publication_revoked, got %s", errResp.Code)
	}
}

func TestPublicationTokenStrictlyForbiddenOnAdminAPI(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, pubSvc := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)

	ctx := context.Background()
	pubRes, err := pubSvc.Publish(ctx, publication.PublishCommand{
		SnapshotID: previewPublicationFixture(t, ctx, pubSvc, domain.TargetSurge),
		Target:     domain.TargetSurge,
		ActorKind:  domain.ActorKindAdmin,
		RequestID:  "req-pub-surge",
	})
	if err != nil {
		t.Fatalf("publish failed: %v", err)
	}

	rawToken := pubRes.RawToken

	adminRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/nodes"},
		{http.MethodGet, "/api/v1/policies/groups"},
		{http.MethodGet, fmt.Sprintf("/api/v1/publications/%s", pubRes.Publication.ID)},
		{http.MethodPost, "/api/v1/publications/preview"},
	}

	for _, route := range adminRoutes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, nil)
			req.Header.Set("Authorization", "Bearer "+rawToken)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403 Forbidden when export token accesses admin route %s, got status %d. body: %s", route.path, rec.Code, rec.Body.String())
			}

			var errResp testErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
				t.Fatalf("failed to decode error response: %v", err)
			}
			if errResp.Code != "invalid_token_scope" {
				t.Fatalf("expected error code invalid_token_scope, got %s", errResp.Code)
			}
		})
	}
}

func TestAdminPreviewAndPublishConsistency(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)

	// 1. Preview via admin API
	previewBody := `{"target": "singbox"}`
	previewReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(previewBody))
	previewReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	previewReq.Header.Set("Content-Type", "application/json")
	previewRec := httptest.NewRecorder()
	router.ServeHTTP(previewRec, previewReq)

	if previewRec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for preview, got %d. body: %s", previewRec.Code, previewRec.Body.String())
	}

	var previewResp previewResponse
	if err := json.Unmarshal(previewRec.Body.Bytes(), &previewResp); err != nil {
		t.Fatalf("failed to parse preview response: %v", err)
	}

	if previewResp.Data.Target != "singbox" {
		t.Fatalf("expected target singbox, got %s", previewResp.Data.Target)
	}
	if previewResp.Data.SnapshotDigest == "" || previewResp.Data.ContentDigest == "" {
		t.Fatal("expected non-empty snapshot and content digests in preview")
	}

	// 2. Publish via admin API
	publishBody := fmt.Sprintf(`{"target": "singbox", "snapshot_id": %q}`, previewResp.Data.SnapshotID)
	publishReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(publishBody))
	publishReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	publishReq.Header.Set("Content-Type", "application/json")
	publishRec := httptest.NewRecorder()
	router.ServeHTTP(publishRec, publishReq)

	if publishRec.Code != http.StatusCreated {
		t.Fatalf("expected status 201 for publish, got %d. body: %s", publishRec.Code, publishRec.Body.String())
	}

	var pubResp publicationCreateResponse
	if err := json.Unmarshal(publishRec.Body.Bytes(), &pubResp); err != nil {
		t.Fatalf("failed to parse publish response: %v", err)
	}

	// 3. Verify snapshot and content digests match between preview and publish
	if previewResp.Data.SnapshotDigest != pubResp.Data.SnapshotDigest {
		t.Fatalf("snapshot digest mismatch: preview=%s, publish=%s", previewResp.Data.SnapshotDigest, pubResp.Data.SnapshotDigest)
	}
	if previewResp.Data.ContentDigest != pubResp.Data.ContentDigest {
		t.Fatalf("content digest mismatch: preview=%s, publish=%s", previewResp.Data.ContentDigest, pubResp.Data.ContentDigest)
	}

	// 4. Retrieve publication detail via GET /api/v1/publications/{id}
	getReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/publications/%s", pubResp.Data.Publication.ID), nil)
	getReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)

	if getRec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for GET publication, got %d. body: %s", getRec.Code, getRec.Body.String())
	}

	// Verify raw token is NOT exposed in GET publication detail
	if strings.Contains(getRec.Body.String(), pubResp.Data.RawToken) || strings.Contains(getRec.Body.String(), `"token_hash"`) {
		t.Fatalf("publication token or verifier must NOT be exposed in GET publication detail: %s", getRec.Body.String())
	}
}

func TestAdminPublicationEndpointsAuthGuardrails(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)

	// 1. Unauthenticated request to preview -> 401
	req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "singbox"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", rec.Code)
	}

	// 2. Cookie session without CSRF to create publication -> 403
	req = httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(`{"target": "singbox"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: transporthttp.SessionCookieName, Value: testValidSessionID})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for missing CSRF, got %d", rec.Code)
	}

	// 3. Cookie session without CSRF to revoke -> 403
	req = httptest.NewRequest(http.MethodPost, "/api/v1/publications/pub-123/revoke", nil)
	req.AddCookie(&http.Cookie{Name: transporthttp.SessionCookieName, Value: testValidSessionID})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for missing CSRF on revoke, got %d", rec.Code)
	}
}

type preflightResponse struct {
	Data struct {
		Allowed        bool   `json:"allowed"`
		PolicyRevision string `json:"policy_revision,omitempty"`
		SnapshotDigest string `json:"snapshot_digest,omitempty"`
		Diagnostics    []struct {
			Severity string `json:"severity"`
			Code     string `json:"code"`
			Message  string `json:"message"`
			Target   string `json:"target,omitempty"`
		} `json:"diagnostics,omitempty"`
	} `json:"data"`
}

func TestAdminPublicationPreflightEndpoint(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)

	// 1. POST /api/v1/publications/preflight -> 200 OK with allowed=true
	body := `{"target": "singbox"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preflight", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for preflight, got %d. body: %s", rec.Code, rec.Body.String())
	}

	var resp preflightResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode preflight response: %v", err)
	}
	if !resp.Data.Allowed {
		t.Fatalf("expected allowed=true, got false with diagnostics: %+v", resp.Data.Diagnostics)
	}

	// 2. GET /api/v1/publications/preflight?target=singbox -> 200 OK
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/publications/preflight?target=singbox", nil)
	getReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)

	if getRec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for GET preflight, got %d. body: %s", getRec.Code, getRec.Body.String())
	}

	// 3. Invalid target -> 422
	invReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preflight", strings.NewReader(`{"target": "invalid-compiler"}`))
	invReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	invReq.Header.Set("Content-Type", "application/json")
	invRec := httptest.NewRecorder()
	router.ServeHTTP(invRec, invReq)

	if invRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid target, got %d", invRec.Code)
	}
}

func TestAdminPublicationPreflightRecomputationConflict(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	_, nodeID := seedSamplePolicyData(t, db)

	// 1. Create provider settings and activate a risk policy (score > 60 -> Block, reviewAction -> Block)
	providerRepo := sqlite.NewIPRiskProviderSettingsRepository(db)
	provSettings := &domain.IPRiskProviderSettings{
		Provider: "ipinfo", SchemaVersion: "v1", Enabled: true,
		SecretReference: "secret://fixture", MaxConcurrency: 1,
		RequestsPerMinute: 10, DailyRequestBudget: 100,
		PerRequestTimeout: 1500 * time.Millisecond, MaxResponseBytes: 1024,
	}
	if err := providerRepo.Upsert(context.Background(), provSettings); err != nil {
		t.Fatalf("failed to insert provider settings: %v", err)
	}

	riskPolicyRepo := sqlite.NewRiskPolicyRevisionRepository(db)
	policyRevID := domain.MustNewUUIDv7()
	policyRev := domain.RiskPolicyRevision{
		RiskPolicy: domain.RiskPolicy{
			RevisionID: policyRevID,
			ProviderSelection: domain.RiskProviderSelection{
				Mode: domain.RiskFusionSingleProvider,
				Providers: []domain.ProviderRef{
					{Provider: "ipinfo", SchemaVersion: "v1"},
				},
			},
			MaxObservationAge: 24 * time.Hour,
			MinimumConfidence: 50,
			ScoreBands: []domain.ScoreBand{
				{Min: 0, Max: 25, Band: domain.RiskBandLow, Action: domain.RiskActionAllow},
				{Min: 26, Max: 60, Band: domain.RiskBandMedium, Action: domain.RiskActionReview},
				{Min: 61, Max: 85, Band: domain.RiskBandHigh, Action: domain.RiskActionBlock},
				{Min: 86, Max: 100, Band: domain.RiskBandCritical, Action: domain.RiskActionBlock},
			},
			UnknownAction:  domain.RiskActionReview,
			ConflictAction: domain.RiskActionReview,
			ReviewAction:   domain.RiskActionBlock,
		},
		Active:    true,
		CreatedAt: time.Now().UTC(),
	}
	if err := riskPolicyRepo.Create(context.Background(), &policyRev); err != nil {
		t.Fatalf("failed to create risk policy: %v", err)
	}

	// 2. Add high-risk observation for nodeID (score=80 -> Block)
	obsRepo := sqlite.NewIPRiskObservationRepository(db)
	obsID := domain.MustNewUUIDv7()
	score80 := 80
	conf90 := 90
	h := sha256.Sum256([]byte(obsID + "ipinfo" + "v1"))
	now := time.Now().UTC()
	obs := domain.IPRiskObservation{
		ID:                    obsID,
		NodeLogicalID:         nodeID,
		ExitIdentityDigest:    "sha256:" + strings.Repeat("e", 64),
		Provider:              "ipinfo",
		ProviderSchemaVersion: "v1",
		ObservedAt:            now,
		ExpiresAt:             now.Add(12 * time.Hour),
		Status:                domain.IPRiskStatusAvailable,
		Score:                 &score80,
		Confidence:            &conf90,
		NetworkClass:          domain.NetworkClassResidential,
		EvidenceDigest:        "sha256:" + hex.EncodeToString(h[:]),
		RedactedSummary:       "high risk node observation",
	}
	sqlitetest.LinkRiskObservation(t, db, &obs)
	if err := obsRepo.Create(context.Background(), &obs); err != nil {
		t.Fatalf("failed to insert observation: %v", err)
	}

	// 3. Standalone preflight returns 200 with allowed=false and diagnostic
	preflightReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preflight", strings.NewReader(`{"target": "singbox"}`))
	preflightReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	preflightReq.Header.Set("Content-Type", "application/json")
	preflightRec := httptest.NewRecorder()
	router.ServeHTTP(preflightRec, preflightReq)

	if preflightRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for preflight, got %d", preflightRec.Code)
	}
	var preflightRes preflightResponse
	if err := json.Unmarshal(preflightRec.Body.Bytes(), &preflightRes); err != nil {
		t.Fatalf("failed to decode preflight response: %v", err)
	}
	if preflightRes.Data.Allowed {
		t.Fatal("expected preflight to report allowed=false for blocked node")
	}
	if len(preflightRes.Data.Diagnostics) == 0 {
		t.Fatal("expected diagnostics in preflight response")
	}

	// 4. A new draft MUST be rejected before it can be activated.
	pubReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "singbox"}`))
	pubReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	pubReq.Header.Set("Content-Type", "application/json")
	pubRec := httptest.NewRecorder()
	router.ServeHTTP(pubRec, pubReq)

	if pubRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when publishing blocked node, got %d. body: %s", pubRec.Code, pubRec.Body.String())
	}

	var errResp testErrorResponse
	if err := json.Unmarshal(pubRec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("failed to decode error body: %v", err)
	}
	if errResp.Code != "publication_preflight_rejected" {
		t.Fatalf("expected error code publication_preflight_rejected, got %s", errResp.Code)
	}

	// 5. Activation without a successful draft is rejected before any facts read.
	assertNoDraftActivation(t, router, "singbox")

	// Verify NO publication was created in the database
	var pubCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM publications").Scan(&pubCount); err != nil {
		t.Fatalf("failed to count publications: %v", err)
	}
	if pubCount != 0 {
		t.Fatalf("expected 0 publications after preflight rejection, got %d", pubCount)
	}
}

func TestExistingPublicationImmutableToSubsequentObservationsHTTP(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	_, nodeID := seedSamplePolicyData(t, db)

	// 1. Create provider settings and activate a risk policy
	providerRepo := sqlite.NewIPRiskProviderSettingsRepository(db)
	provSettings := &domain.IPRiskProviderSettings{
		Provider: "ipinfo", SchemaVersion: "v1", Enabled: true,
		SecretReference: "secret://fixture", MaxConcurrency: 1,
		RequestsPerMinute: 10, DailyRequestBudget: 100,
		PerRequestTimeout: 1500 * time.Millisecond, MaxResponseBytes: 1024,
	}
	if err := providerRepo.Upsert(context.Background(), provSettings); err != nil {
		t.Fatalf("failed to insert provider settings: %v", err)
	}

	riskPolicyRepo := sqlite.NewRiskPolicyRevisionRepository(db)
	policyRevID := domain.MustNewUUIDv7()
	policyRev := domain.RiskPolicyRevision{
		RiskPolicy: domain.RiskPolicy{
			RevisionID: policyRevID,
			ProviderSelection: domain.RiskProviderSelection{
				Mode: domain.RiskFusionSingleProvider,
				Providers: []domain.ProviderRef{
					{Provider: "ipinfo", SchemaVersion: "v1"},
				},
			},
			MaxObservationAge: 24 * time.Hour,
			MinimumConfidence: 50,
			ScoreBands: []domain.ScoreBand{
				{Min: 0, Max: 25, Band: domain.RiskBandLow, Action: domain.RiskActionAllow},
				{Min: 26, Max: 60, Band: domain.RiskBandMedium, Action: domain.RiskActionReview},
				{Min: 61, Max: 85, Band: domain.RiskBandHigh, Action: domain.RiskActionBlock},
				{Min: 86, Max: 100, Band: domain.RiskBandCritical, Action: domain.RiskActionBlock},
			},
			UnknownAction:  domain.RiskActionReview,
			ConflictAction: domain.RiskActionReview,
			ReviewAction:   domain.RiskActionBlock,
		},
		Active:    true,
		CreatedAt: time.Now().UTC(),
	}
	if err := riskPolicyRepo.Create(context.Background(), &policyRev); err != nil {
		t.Fatalf("failed to create risk policy: %v", err)
	}

	// 2. Add initial low-risk observation (score=10 -> allow)
	obsRepo := sqlite.NewIPRiskObservationRepository(db)
	obsID1 := domain.MustNewUUIDv7()
	score10 := 10
	conf90 := 90
	h1 := sha256.Sum256([]byte(obsID1 + "ipinfo" + "v1"))
	now := time.Now().UTC()
	obs1 := domain.IPRiskObservation{
		ID:                    obsID1,
		NodeLogicalID:         nodeID,
		ExitIdentityDigest:    "sha256:" + strings.Repeat("1", 64),
		Provider:              "ipinfo",
		ProviderSchemaVersion: "v1",
		ObservedAt:            now,
		ExpiresAt:             now.Add(12 * time.Hour),
		Status:                domain.IPRiskStatusAvailable,
		Score:                 &score10,
		Confidence:            &conf90,
		NetworkClass:          domain.NetworkClassResidential,
		EvidenceDigest:        "sha256:" + hex.EncodeToString(h1[:]),
		RedactedSummary:       "low risk observation",
	}
	sqlitetest.LinkRiskObservation(t, db, &obs1)
	if err := obsRepo.Create(context.Background(), &obs1); err != nil {
		t.Fatalf("failed to insert initial observation: %v", err)
	}

	// 3. Create initial publication via admin API -> 201 Created
	prevReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "singbox"}`))
	prevReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	prevReq.Header.Set("Content-Type", "application/json")
	prevRec := httptest.NewRecorder()
	router.ServeHTTP(prevRec, prevReq)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("initial immutable preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	var prevResp struct {
		Data struct {
			SnapshotID string `json:"snapshot_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if prevResp.Data.SnapshotID == "" {
		t.Fatal("initial immutable preview has no snapshot")
	}

	pubReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target": "singbox", "snapshot_id": %q}`, prevResp.Data.SnapshotID)))
	pubReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	pubReq.Header.Set("Content-Type", "application/json")
	pubRec := httptest.NewRecorder()
	router.ServeHTTP(pubRec, pubReq)

	if pubRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for initial publication, got %d. body: %s", pubRec.Code, pubRec.Body.String())
	}

	var pubResp publicationCreateResponse
	if err := json.Unmarshal(pubRec.Body.Bytes(), &pubResp); err != nil {
		t.Fatalf("failed to decode publish response: %v", err)
	}
	initialPubID := pubResp.Data.Publication.ID
	rawToken := pubResp.Data.RawToken
	initialContentDigest := pubResp.Data.ContentDigest

	// 4. Verify initial publication is served via client subscription endpoint
	clientReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", initialPubID, rawToken), nil)
	clientRec := httptest.NewRecorder()
	router.ServeHTTP(clientRec, clientReq)
	if clientRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK serving publication, got %d", clientRec.Code)
	}
	if clientRec.Header().Get("X-Content-Digest") != initialContentDigest {
		t.Fatalf("expected content digest %s, got %s", initialContentDigest, clientRec.Header().Get("X-Content-Digest"))
	}
	initialBody := clientRec.Body.String()

	// 5. Subsequent observation arrives with high risk (score=95 -> block)
	obsID2 := domain.MustNewUUIDv7()
	score95 := 95
	h2 := sha256.Sum256([]byte(obsID2 + "ipinfo" + "v1"))
	obs2 := domain.IPRiskObservation{
		ID:                    obsID2,
		NodeLogicalID:         nodeID,
		ExitIdentityDigest:    "sha256:" + strings.Repeat("2", 64),
		Provider:              "ipinfo",
		ProviderSchemaVersion: "v1",
		ObservedAt:            time.Now().UTC(),
		ExpiresAt:             now.Add(13 * time.Hour),
		Status:                domain.IPRiskStatusAvailable,
		Score:                 &score95,
		Confidence:            &conf90,
		NetworkClass:          domain.NetworkClassResidential,
		EvidenceDigest:        "sha256:" + hex.EncodeToString(h2[:]),
		RedactedSummary:       "high risk subsequent observation",
	}
	sqlitetest.LinkRiskObservation(t, db, &obs2)
	if err := obsRepo.Create(context.Background(), &obs2); err != nil {
		t.Fatalf("failed to insert high-risk observation: %v", err)
	}

	// 6. Client subscription endpoint MUST continue serving the EXISTING immutable publication unchanged!
	clientReq2 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", initialPubID, rawToken), nil)
	clientRec2 := httptest.NewRecorder()
	router.ServeHTTP(clientRec2, clientReq2)
	if clientRec2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK serving existing publication, got %d", clientRec2.Code)
	}
	if clientRec2.Header().Get("X-Content-Digest") != initialContentDigest {
		t.Fatalf("existing publication content digest changed after subsequent observation! %s vs %s", initialContentDigest, clientRec2.Header().Get("X-Content-Digest"))
	}
	if clientRec2.Body.String() != initialBody {
		t.Fatal("existing publication body was altered by subsequent observation!")
	}

	// 7. A NEW preview now MUST be rejected; the existing frozen artifact remains usable.
	newPubReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "singbox"}`))
	newPubReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	newPubReq.Header.Set("Content-Type", "application/json")
	newPubRec := httptest.NewRecorder()
	router.ServeHTTP(newPubRec, newPubReq)

	if newPubRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when publishing after risk change, got %d. body: %s", newPubRec.Code, newPubRec.Body.String())
	}

	assertNoDraftActivation(t, router, "singbox")

	// 8. The existing publication MUST NOT be replaced, modified, or revoked
	getReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/publications/%s", initialPubID), nil)
	getReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for GET existing publication, got %d", getRec.Code)
	}
	var detailResp struct {
		Data struct {
			Publication struct {
				ID    string `json:"id"`
				State string `json:"state"`
			} `json:"publication"`
			ContentDigest string `json:"content_digest"`
		} `json:"data"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &detailResp); err != nil {
		t.Fatalf("failed to decode GET publication response: %v", err)
	}
	if detailResp.Data.Publication.State != string(domain.PublicationStateActive) {
		t.Fatalf("expected existing publication to remain active, got %s", detailResp.Data.Publication.State)
	}
	if detailResp.Data.ContentDigest != initialContentDigest {
		t.Fatalf("existing publication content digest changed: %s vs %s", detailResp.Data.ContentDigest, initialContentDigest)
	}
}

func TestAdminPreview_CapabilityBoundaries(t *testing.T) {
	// Subcase 1: Reject the legacy target and fail QX when filtering leaves no compatible nodes
	t.Run("Hysteria2ProtocolNotSupportedByClash", func(t *testing.T) {
		db := newCleanSQLiteDB(t)
		router, _ := setupPublicationTestRouter(t, db)
		ctx := context.Background()

		nodeRepo := sqlite.NewNodeRepository(db)
		nodeID := domain.ComputeNodeLogicalID(domain.ProtocolHysteria2, "hy2.example.com", 443, nil)
		err := nodeRepo.UpsertBatch(ctx, []domain.Node{
			{
				LogicalID:   nodeID,
				Protocol:    domain.ProtocolHysteria2,
				DisplayName: "Hy2-01",
				Server:      "hy2.example.com",
				Port:        443,
				Credentials: domain.InboundProtocolCredential{Password: "hy2-pass"},
				Active:      true,
				UpdatedAt:   domain.NowUTC(),
			},
		})
		if err != nil {
			t.Fatalf("failed to insert node: %v", err)
		}
		attachTestNodeToEnabledSub(t, db, nodeID)

		revRepo := sqlite.NewRevisionRepository(db)
		revID, _ := domain.NewUUIDv7()
		err = revRepo.Create(ctx, &domain.ConfigurationRevision{
			ID:            revID,
			ContentDigest: "sha256:hy2-rev-digest",
			State:         domain.RevisionStateActive,
			CreatedAt:     domain.NowUTC(),
		})
		if err != nil {
			t.Fatalf("failed to insert revision: %v", err)
		}

		policyRepo := sqlite.NewPolicyRepository(db)
		groupID, _ := domain.NewUUIDv7()
		err = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
			ID:        groupID,
			Name:      "PROXY",
			GroupType: domain.GroupTypeSelect,
		})
		if err != nil {
			t.Fatalf("failed to insert group: %v", err)
		}
		_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
			{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &nodeID, Position: 0},
		})

		// 1. Request preview for illegal legacy target "clash" -> 422 unsupported_target
		reqClash := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "clash"}`))
		reqClash.Header.Set("Authorization", "Bearer "+testAdminToken)
		reqClash.Header.Set("Content-Type", "application/json")
		recClash := httptest.NewRecorder()
		router.ServeHTTP(recClash, reqClash)

		if recClash.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 Unprocessable Entity, got %d. body: %s", recClash.Code, recClash.Body.String())
		}
		var errRespClash transporthttp.ErrorResponse
		if err := json.Unmarshal(recClash.Body.Bytes(), &errRespClash); err != nil {
			t.Fatalf("failed to parse error response: %v", err)
		}
		if errRespClash.Code != "unsupported_target" {
			t.Fatalf("expected error code unsupported_target, got %s", errRespClash.Code)
		}

		// 2. Automatic filtering leaves no QX-compatible nodes and returns 422 no_compatible_nodes
		reqQXDefault := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "qx"}`))
		reqQXDefault.Header.Set("Authorization", "Bearer "+testAdminToken)
		reqQXDefault.Header.Set("Content-Type", "application/json")
		recQXDefault := httptest.NewRecorder()
		router.ServeHTTP(recQXDefault, reqQXDefault)

		if recQXDefault.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 Unprocessable Entity for default qx preview, got %d. body: %s", recQXDefault.Code, recQXDefault.Body.String())
		}
		var errRespQXDefault transporthttp.ErrorResponse
		if err := json.Unmarshal(recQXDefault.Body.Bytes(), &errRespQXDefault); err != nil {
			t.Fatalf("failed to parse error response: %v", err)
		}
		if errRespQXDefault.Code != "no_compatible_nodes" {
			t.Fatalf("expected error code no_compatible_nodes, got %s", errRespQXDefault.Code)
		}

		// 3. Same setup for targets "singbox" and "surge" (which both support hysteria2) -> 200 OK
		for _, okTarget := range []string{"singbox", "surge"} {
			reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(fmt.Sprintf(`{"target": %q}`, okTarget)))
			reqOK.Header.Set("Authorization", "Bearer "+testAdminToken)
			reqOK.Header.Set("Content-Type", "application/json")
			recOK := httptest.NewRecorder()
			router.ServeHTTP(recOK, reqOK)

			if recOK.Code != http.StatusOK {
				t.Fatalf("expected 200 OK for %s with hysteria2, got %d. body: %s", okTarget, recOK.Code, recOK.Body.String())
			}
		}
	})

	// Subcase 2: Node-only target Quantumult-X ignores url-test group type and exports pure node lines -> 200 OK
	t.Run("URLTestGroupIgnoredByNodeOnlyQuantumultX", func(t *testing.T) {
		db := newCleanSQLiteDB(t)
		router, _ := setupPublicationTestRouter(t, db)
		ctx := context.Background()

		nodeRepo := sqlite.NewNodeRepository(db)
		nodeID := domain.ComputeNodeLogicalID(domain.ProtocolTrojan, "trojan.example.com", 443, nil)
		err := nodeRepo.UpsertBatch(ctx, []domain.Node{
			{
				LogicalID:   nodeID,
				Protocol:    domain.ProtocolTrojan,
				DisplayName: "Trojan-01",
				Server:      "trojan.example.com",
				Port:        443,
				Credentials: domain.InboundProtocolCredential{Password: "trojan-pass"},
				Active:      true,
				UpdatedAt:   domain.NowUTC(),
			},
		})
		if err != nil {
			t.Fatalf("failed to insert node: %v", err)
		}
		attachTestNodeToEnabledSub(t, db, nodeID)

		revRepo := sqlite.NewRevisionRepository(db)
		revID, _ := domain.NewUUIDv7()
		err = revRepo.Create(ctx, &domain.ConfigurationRevision{
			ID:            revID,
			ContentDigest: "sha256:qx-rev-digest",
			State:         domain.RevisionStateActive,
			CreatedAt:     domain.NowUTC(),
		})
		if err != nil {
			t.Fatalf("failed to insert revision: %v", err)
		}

		policyRepo := sqlite.NewPolicyRepository(db)
		groupID, _ := domain.NewUUIDv7()
		err = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
			ID:        groupID,
			Name:      "AUTO",
			GroupType: domain.GroupTypeURLTest,
		})
		if err != nil {
			t.Fatalf("failed to insert group: %v", err)
		}
		_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
			{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &nodeID, Position: 0},
		})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "qx"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for node-only qx export ignoring groups, got %d. body: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "[policy]") {
			t.Fatalf("expected pure node-only qx output without [policy], got %s", rec.Body.String())
		}
	})

	// Subcase 3: Node-only target Surge ignores GEOSITE routing rule and exports pure node lines -> 200 OK
	t.Run("GEOSITERuleIgnoredByNodeOnlySurge", func(t *testing.T) {
		db := newCleanSQLiteDB(t)
		router, _ := setupPublicationTestRouter(t, db)
		ctx := context.Background()

		nodeRepo := sqlite.NewNodeRepository(db)
		nodeID := domain.ComputeNodeLogicalID(domain.ProtocolTrojan, "trojan.example.com", 443, nil)
		err := nodeRepo.UpsertBatch(ctx, []domain.Node{
			{
				LogicalID:   nodeID,
				Protocol:    domain.ProtocolTrojan,
				DisplayName: "Trojan-01",
				Server:      "trojan.example.com",
				Port:        443,
				Credentials: domain.InboundProtocolCredential{Password: "trojan-pass"},
				Active:      true,
				UpdatedAt:   domain.NowUTC(),
			},
		})
		if err != nil {
			t.Fatalf("failed to insert node: %v", err)
		}
		attachTestNodeToEnabledSub(t, db, nodeID)

		revRepo := sqlite.NewRevisionRepository(db)
		revID, _ := domain.NewUUIDv7()
		err = revRepo.Create(ctx, &domain.ConfigurationRevision{
			ID:            revID,
			ContentDigest: "sha256:rule-rev-digest",
			State:         domain.RevisionStateActive,
			CreatedAt:     domain.NowUTC(),
		})
		if err != nil {
			t.Fatalf("failed to insert revision: %v", err)
		}

		policyRepo := sqlite.NewPolicyRepository(db)
		groupID, _ := domain.NewUUIDv7()
		err = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
			ID:        groupID,
			Name:      "PROXY",
			GroupType: domain.GroupTypeSelect,
		})
		if err != nil {
			t.Fatalf("failed to insert group: %v", err)
		}
		_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
			{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &nodeID, Position: 0},
		})

		ruleID, _ := domain.NewUUIDv7()
		err = policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
			ID:            ruleID,
			RevisionID:    revID,
			TargetGroupID: groupID,
			Expression:    "GEOSITE,category-ads-all",
			Position:      0,
			Enabled:       true,
		})
		if err != nil {
			t.Fatalf("failed to insert rule: %v", err)
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "surge"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for node-only surge export ignoring rules, got %d. body: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "[Rule]") {
			t.Fatalf("expected pure node-only surge output without [Rule], got %s", rec.Body.String())
		}
	})
}

func TestAdminPreview_InputAndRevisionBoundaries(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)

	// 1. Invalid JSON body -> 422 invalid_json
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{invalid json`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for invalid JSON, got %d", rec.Code)
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "invalid_json" {
			t.Fatalf("expected code invalid_json, got %s", errResp.Code)
		}
	}

	// 2. Missing target -> 422 invalid_target
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for missing target, got %d", rec.Code)
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "invalid_target" {
			t.Fatalf("expected code invalid_target, got %s", errResp.Code)
		}
	}

	// 3. Unknown target -> 422 unsupported_target
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "unknown-compiler"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for unknown target, got %d", rec.Code)
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "unsupported_target" {
			t.Fatalf("expected code unsupported_target, got %s", errResp.Code)
		}
	}

	// 4. No active revision in DB -> 409 no_active_revision
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "singbox"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 for no active revision, got %d", rec.Code)
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "no_active_revision" {
			t.Fatalf("expected code no_active_revision, got %s", errResp.Code)
		}
	}

	// 5. Non-existent revision_id -> 404 revision_not_found
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "singbox", "revision_id": "0195c100-0000-7000-8000-000000000000"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for non-existent revision_id, got %d", rec.Code)
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "revision_not_found" {
			t.Fatalf("expected code revision_not_found, got %s", errResp.Code)
		}
	}
}

func TestAdminPublish_CapabilityBoundaries(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	ctx := context.Background()

	// Seed Hysteria2 node and active revision
	nodeRepo := sqlite.NewNodeRepository(db)
	nodeID := domain.ComputeNodeLogicalID(domain.ProtocolHysteria2, "hy2.example.com", 443, nil)
	err := nodeRepo.UpsertBatch(ctx, []domain.Node{
		{
			LogicalID:   nodeID,
			Protocol:    domain.ProtocolHysteria2,
			DisplayName: "Hy2-01",
			Server:      "hy2.example.com",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{Password: "hy2-pass"},
			Active:      true,
			UpdatedAt:   domain.NowUTC(),
		},
	})
	if err != nil {
		t.Fatalf("failed to insert node: %v", err)
	}
	attachTestNodeToEnabledSub(t, db, nodeID)

	revRepo := sqlite.NewRevisionRepository(db)
	revID, _ := domain.NewUUIDv7()
	err = revRepo.Create(ctx, &domain.ConfigurationRevision{
		ID:            revID,
		ContentDigest: "sha256:hy2-publish-digest",
		State:         domain.RevisionStateActive,
		CreatedAt:     domain.NowUTC(),
	})
	if err != nil {
		t.Fatalf("failed to insert revision: %v", err)
	}

	policyRepo := sqlite.NewPolicyRepository(db)
	groupID, _ := domain.NewUUIDv7()
	err = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
		ID:        groupID,
		Name:      "PROXY",
		GroupType: domain.GroupTypeSelect,
	})
	if err != nil {
		t.Fatalf("failed to insert group: %v", err)
	}

	// An unsupported target cannot create an activatable draft.
	publishReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "qx"}`))
	publishReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	publishReq.Header.Set("Content-Type", "application/json")
	publishRec := httptest.NewRecorder()
	router.ServeHTTP(publishRec, publishReq)

	// Nonempty inventory whose nodes are all excluded by target projection is a
	// validation error, not the filter-exhaustion PreflightError envelope.
	if publishRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for all-incompatible qx preview, got %d. body: %s", publishRec.Code, publishRec.Body.String())
	}
	var errResp transporthttp.ErrorResponse
	if err := json.Unmarshal(publishRec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}
	if errResp.Code != "no_compatible_nodes" {
		t.Fatalf("expected no_compatible_nodes, got %s", errResp.Code)
	}
	if errResp.Message != "target qx has no compatible nodes among 1 candidate nodes" {
		t.Fatalf("all-incompatible preview lost its target/candidate explanation: %q", errResp.Message)
	}
	if len(errResp.Details) != 0 {
		t.Fatal("target rejection exposed internal projection details")
	}
	assertNoDraftActivation(t, router, "qx")
	var publicationCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM publications").Scan(&publicationCount); err != nil {
		t.Fatal(err)
	}
	if publicationCount != 0 {
		t.Fatalf("unsupported target created %d drafts or publications", publicationCount)
	}
}

func TestWriteDomainError_CapabilityErrorAndUnexpectedError(t *testing.T) {
	// 1. CapabilityError maps to 422 unsupported_target_capability
	{
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		capErr := &compiler.CapabilityError{
			Target:   domain.TargetSurge,
			Location: "nodes[0]",
			Feature:  "hysteria2",
			Reason:   "protocol is not supported",
		}
		transporthttp.WriteDomainError(rec, req, capErr)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for CapabilityError, got %d", rec.Code)
		}
		var errResp transporthttp.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
			t.Fatalf("failed to parse error response: %v", err)
		}
		if errResp.Code != "unsupported_target_capability" {
			t.Fatalf("expected code unsupported_target_capability, got %s", errResp.Code)
		}
		if !strings.Contains(errResp.Message, "hysteria2") {
			t.Fatalf("expected message to contain feature, got %s", errResp.Message)
		}
	}

	// 2. Unexpected error maps to 500 internal_error without leaking details
	{
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		unexpectedErr := errors.New("raw unredacted db connection string postgres://secret@host/db")
		transporthttp.WriteDomainError(rec, req, unexpectedErr)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 for unexpected error, got %d", rec.Code)
		}
		var errResp transporthttp.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
			t.Fatalf("failed to parse error response: %v", err)
		}
		if errResp.Code != "internal_error" {
			t.Fatalf("expected code internal_error, got %s", errResp.Code)
		}
		if strings.Contains(errResp.Message, "postgres") || strings.Contains(errResp.Message, "secret") {
			t.Fatalf("raw error details leaked in 500 message: %s", errResp.Message)
		}
	}
}

func findMihomoBinary() string {
	if bin := os.Getenv("MIHOMO_BIN"); bin != "" {
		if _, err := os.Stat(bin); err == nil {
			return bin
		}
	}
	if path, err := exec.LookPath("mihomo"); err == nil {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidate := filepath.Join(home, "clashctl", "bin", "mihomo")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func TestPublicationClientSubscription_HistoricClashRejected422(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	ctx := context.Background()

	rawToken := "pub_valid_clash_token_12345"
	tokenHash := sha256.Sum256([]byte(rawToken))
	tokenHashHex := hex.EncodeToString(tokenHash[:])
	pubID := "pub-clash-legacy-retired"

	// 1. Insert historic clash row directly into DB (simulating pre-existing database row)
	const insertQuery = `
	INSERT INTO publications (id, target, snapshot_digest, token_hash, state, created_at)
	VALUES (?, 'clash', 'sha256:legacy-snap-digest', ?, 'active', ?);`
	_, err := db.ExecContext(ctx, insertQuery, pubID, tokenHashHex, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatalf("failed to insert historic clash publication: %v", err)
	}

	// 2. Missing token returns 401 Unauthorized (Auth checked before retired target)
	{
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s", pubID), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected status 401 for missing token, got %d", rec.Code)
		}
	}

	// 3. Invalid token returns 401 Unauthorized (Auth checked before retired target)
	{
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=wrong-token", pubID), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected status 401 for invalid token, got %d", rec.Code)
		}
	}

	// 4. Revoked clash publication returns 403 Forbidden (Revocation checked before retired target)
	{
		_, revErr := db.ExecContext(ctx, "UPDATE publications SET state = 'revoked', revoked_at = ? WHERE id = ?;", time.Now().UTC().Format(time.RFC3339), pubID)
		if revErr != nil {
			t.Fatalf("failed to revoke publication: %v", revErr)
		}
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected status 403 for revoked publication, got %d", rec.Code)
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "publication_revoked" {
			t.Fatalf("expected error code publication_revoked, got %s", errResp.Code)
		}

		// Restore to active
		_, _ = db.ExecContext(ctx, "UPDATE publications SET state = 'active', revoked_at = NULL WHERE id = ?;", pubID)
	}

	// 5. Active clash publication with valid token returns 422 Unprocessable Entity (unsupported_target)
	{
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected status 422 Unprocessable Entity for unsupported clash publication, got %d. body: %s", rec.Code, rec.Body.String())
		}
		var errResp transporthttp.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
			t.Fatalf("failed to parse error response: %v", err)
		}
		if errResp.Code != "unsupported_target" {
			t.Fatalf("expected error code unsupported_target, got %s", errResp.Code)
		}
	}

	// 6. Admin GET /api/v1/publications/{id} returns detail with target="clash" intact for forensic/audit inspection
	{
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/publications/%s", pubID), nil)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 for admin GET publication, got %d", rec.Code)
		}
		var detailResp struct {
			Data struct {
				Publication struct {
					ID     string `json:"id"`
					Target string `json:"target"`
					State  string `json:"state"`
				} `json:"publication"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &detailResp); err != nil {
			t.Fatalf("failed to parse publication detail: %v", err)
		}
		if detailResp.Data.Publication.Target != "clash" {
			t.Fatalf("expected target 'clash' preserved in detail, got %s", detailResp.Data.Publication.Target)
		}
	}
}

func TestPublication_MihomoHysteria2EndToEndWithOfficialCLI(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, pubSvc := setupPublicationTestRouter(t, db)
	ctx := context.Background()

	// 1. Setup Hysteria2 node with plaintext credentials
	nodeRepo := sqlite.NewNodeRepository(db)
	hy2ID := domain.ComputeNodeLogicalID(domain.ProtocolHysteria2, "hy2.gateway.example.com", 443, nil)
	err := nodeRepo.UpsertBatch(ctx, []domain.Node{
		{
			LogicalID:   hy2ID,
			Protocol:    domain.ProtocolHysteria2,
			DisplayName: "Hy2-Direct",
			Server:      "hy2.gateway.example.com",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{
				Password: "hy2-strong-password-456",
				Transport: map[string]string{
					"sni":              "hy2.gateway.example.com",
					"skip_cert_verify": "true",
					"up":               "100 Mbps",
					"down":             "500 Mbps",
				},
			},
			Active:    true,
			UpdatedAt: domain.NowUTC(),
		},
	})
	if err != nil {
		t.Fatalf("failed to insert node: %v", err)
	}
	attachTestNodeToEnabledSub(t, db, hy2ID)

	// 3. Setup revision, group, edges, and rules
	revRepo := sqlite.NewRevisionRepository(db)
	revID, _ := domain.NewUUIDv7()
	_ = revRepo.Create(ctx, &domain.ConfigurationRevision{
		ID:            revID,
		ContentDigest: "sha256:hy2-rev-digest",
		State:         domain.RevisionStateDraft,
		CreatedAt:     domain.NowUTC(),
	})
	_ = revRepo.SetActive(ctx, revID)

	policyRepo := sqlite.NewPolicyRepository(db)
	groupID, _ := domain.NewUUIDv7()
	_ = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
		ID:        groupID,
		Name:      "HY2-GROUP",
		GroupType: domain.GroupTypeSelect,
	})
	edgeID, _ := domain.NewUUIDv7()
	_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
		{ID: edgeID, ParentGroupID: groupID, NodeLogicalID: &hy2ID, Position: 0},
	})
	ruleID, _ := domain.NewUUIDv7()
	_ = policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
		ID:            ruleID,
		RevisionID:    revID,
		TargetGroupID: groupID,
		Expression:    "MATCH",
		Position:      0,
		Enabled:       true,
	})

	// 4. Preview Mihomo via POST /api/v1/publications/preview -> 200 OK
	var previewContent string
	var previewContentDigest string
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "mihomo"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 for Mihomo preview, got %d. body: %s", rec.Code, rec.Body.String())
		}
		var prevResp previewResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &prevResp); err != nil {
			t.Fatalf("failed to decode preview response: %v", err)
		}
		previewContent = prevResp.Data.Content
		previewContentDigest = prevResp.Data.ContentDigest

		if !strings.Contains(previewContent, "type: hysteria2") || !strings.Contains(previewContent, "server: hy2.gateway.example.com") ||
			!strings.Contains(previewContent, "password: hy2-strong-password-456") || !strings.Contains(previewContent, "sni: hy2.gateway.example.com") {
			t.Fatalf("preview content missing expected Hysteria2 details:\n%s", previewContent)
		}
	}

	// 5. Publish Mihomo via POST /api/v1/publications -> 201 Created
	var pubID string
	var rawToken string
	{
		prevReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "mihomo"}`))
		prevReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		prevReq.Header.Set("Content-Type", "application/json")
		prevRec := httptest.NewRecorder()
		router.ServeHTTP(prevRec, prevReq)
		var prevResp struct {
			Data struct {
				SnapshotID string `json:"snapshot_id"`
			} `json:"data"`
		}
		_ = json.Unmarshal(prevRec.Body.Bytes(), &prevResp)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target": "mihomo", "snapshot_id": %q}`, prevResp.Data.SnapshotID)))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected status 201 for Mihomo publish, got %d. body: %s", rec.Code, rec.Body.String())
		}
		var pubResp publicationCreateResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &pubResp); err != nil {
			t.Fatalf("failed to decode publish response: %v", err)
		}
		pubID = pubResp.Data.Publication.ID
		rawToken = pubResp.Data.RawToken

		if pubResp.Data.ContentDigest != previewContentDigest {
			t.Fatalf("publish content digest %s does not match preview digest %s", pubResp.Data.ContentDigest, previewContentDigest)
		}
		if pubResp.Data.ContentType != "application/yaml" {
			t.Fatalf("expected content type application/yaml, got %s", pubResp.Data.ContentType)
		}
		if pubResp.Data.Filename != "mihomo.yaml" {
			t.Fatalf("expected filename mihomo.yaml, got %s", pubResp.Data.Filename)
		}
	}

	// 6. Download via GET /publish/v1/{id}?token={token} -> 200 OK
	{
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 for publication download, got %d. body: %s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Content-Type") != "application/yaml" {
			t.Fatalf("expected application/yaml, got %s", rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Header().Get("Content-Disposition"), "mihomo.yaml") {
			t.Fatalf("expected Content-Disposition with mihomo.yaml, got %s", rec.Header().Get("Content-Disposition"))
		}
		if rec.Header().Get("X-Content-Digest") != previewContentDigest {
			t.Fatalf("content digest header mismatch: %s vs %s", rec.Header().Get("X-Content-Digest"), previewContentDigest)
		}
		if rec.Body.String() != previewContent {
			t.Fatal("downloaded content does not match preview content")
		}
		if rec.Header().Get("X-Export-Excluded-Count") != "0" {
			t.Fatalf("frozen export lost exclusion count: %s", rec.Header().Get("X-Export-Excluded-Count"))
		}
		manifestBytes, err := base64.RawURLEncoding.DecodeString(rec.Header().Get("X-Export-Manifest"))
		if err != nil {
			t.Fatalf("decode frozen manifest header: %v", err)
		}
		var publicManifest struct {
			Target        string `json:"target"`
			IncludedCount int    `json:"included_count"`
			ExcludedCount int    `json:"excluded_count"`
			Truncated     bool   `json:"truncated"`
		}
		if err := json.Unmarshal(manifestBytes, &publicManifest); err != nil || publicManifest.Target != "mihomo" || publicManifest.IncludedCount == 0 || publicManifest.ExcludedCount != 0 || publicManifest.Truncated {
			t.Fatalf("unexpected frozen public manifest: %+v, err=%v", publicManifest, err)
		}

		// 7. Validate with official Mihomo CLI if present on host
		mihomoBin := findMihomoBinary()
		if mihomoBin != "" {
			tmpDir, dirErr := os.MkdirTemp("", "mihomo-cli-pub-*")
			if dirErr != nil {
				t.Fatalf("failed to create temp dir: %v", dirErr)
			}
			defer os.RemoveAll(tmpDir)

			cfgPath := filepath.Join(tmpDir, "config.yaml")
			if writeErr := os.WriteFile(cfgPath, rec.Body.Bytes(), 0o600); writeErr != nil {
				t.Fatalf("write config file: %v", writeErr)
			}

			cmd := exec.Command(mihomoBin, "-t", "-d", tmpDir, "-f", cfgPath)
			output, execErr := cmd.CombinedOutput()
			if execErr != nil {
				t.Fatalf("official mihomo -t configuration validation failed: %v\nOutput: %s", execErr, string(output))
			}
		}
	}

	// 8. Restart recovery test: clear in-memory artifacts map and re-request
	{
		// Fresh router with same DB simulating process restart
		restartedRouter, _ := setupPublicationTestRouter(t, db)
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
		rec := httptest.NewRecorder()
		restartedRouter.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 on restart recovery, got %d. body: %s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("X-Content-Digest") != previewContentDigest {
			t.Fatalf("recovered content digest mismatch: %s vs %s", rec.Header().Get("X-Content-Digest"), previewContentDigest)
		}
		if rec.Body.String() != previewContent {
			t.Fatal("recovered content does not match preview content")
		}
	}

	// 9. Revoke publication -> subsequent GET returns 403 Forbidden
	{
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/publications/%s/revoke", pubID), nil)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 on revoke, got %d", rec.Code)
		}

		getReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
		getRec := httptest.NewRecorder()
		router.ServeHTTP(getRec, getReq)
		if getRec.Code != http.StatusForbidden {
			t.Fatalf("expected status 403 after revocation, got %d", getRec.Code)
		}
	}

	_ = pubSvc
}

func TestPublication_NewClashRequestRejected422(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)
	seedSamplePolicyData(t, db)

	// 1. POST /api/v1/publications with target "clash" -> 422 unsupported_target
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(`{"target": "clash"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for publish with clash, got %d. body: %s", rec.Code, rec.Body.String())
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "unsupported_target" {
			t.Fatalf("expected unsupported_target error code, got %s", errResp.Code)
		}
	}

	// 2. POST /api/v1/publications/preview with target "clash" -> 422 unsupported_target
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "clash"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for preview with clash, got %d. body: %s", rec.Code, rec.Body.String())
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "unsupported_target" {
			t.Fatalf("expected unsupported_target error code, got %s", errResp.Code)
		}
	}

	// 3. POST /api/v1/publications/preflight with target "clash" -> 422 unsupported_target
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preflight", strings.NewReader(`{"target": "clash"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for preflight with clash, got %d. body: %s", rec.Code, rec.Body.String())
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "unsupported_target" {
			t.Fatalf("expected unsupported_target error code, got %s", errResp.Code)
		}
	}

	// 4. GET /api/v1/publications/preflight?target=clash -> 422 unsupported_target
	{
		req := httptest.NewRequest(http.MethodGet, "/api/v1/publications/preflight?target=clash", nil)
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for GET preflight with clash, got %d. body: %s", rec.Code, rec.Body.String())
		}
		var errResp transporthttp.ErrorResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "unsupported_target" {
			t.Fatalf("expected unsupported_target error code, got %s", errResp.Code)
		}
	}

	// 5. Verify no publications were created in the database
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM publications").Scan(&count); err != nil {
		t.Fatalf("count publications failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 publications after rejected requests, got %d", count)
	}
}

func TestFourTargetEndToEndHTTP_WireGuardTUICAndNativeCapabilityProof(t *testing.T) {
	ctx := context.Background()
	db := newCleanSQLiteDB(t)
	router, _ := setupPublicationTestRouter(t, db)

	nodeRepo := sqlite.NewNodeRepository(db)
	revRepo := sqlite.NewRevisionRepository(db)
	policyRepo := sqlite.NewPolicyRepository(db)

	wgID := domain.ComputeNodeLogicalID(domain.ProtocolWireGuard, "198.51.100.70", 51820, nil)
	tuicID := domain.ComputeNodeLogicalID(domain.ProtocolTUIC, "198.51.100.71", 8443, nil)
	ssID := domain.ComputeNodeLogicalID(domain.ProtocolSS, "198.51.100.72", 8388, nil)

	wgPrivKey := "cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXByaXZhdGUta2V5"
	wgPubKey := "cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXB1YmxpYy1rZXk="
	tuicUUID := "22222222-3333-4444-5555-666666666666"
	tuicPass := "tuic-top-secret-password-999"
	ssPass := "ss-top-secret-password-888"

	now := domain.NowUTC()
	if err := nodeRepo.UpsertBatch(ctx, []domain.Node{
		{
			LogicalID:   wgID,
			Protocol:    domain.ProtocolWireGuard,
			DisplayName: "WG-Core-01",
			Server:      "198.51.100.70",
			Port:        51820,
			Credentials: domain.InboundProtocolCredential{
				PrivateKey:   wgPrivKey,
				PublicKey:    wgPubKey,
				PreSharedKey: "cGxlYXNlLWRvLW5vdC1sZWFrLXdnLXBzaw==",
				LocalAddress: []string{"10.0.0.2/32", "fd00::2/128"},
				Reserved:     []uint8{1, 2, 3},
				MTU:          1400,
				DNS:          []string{"1.1.1.1"},
			},
			Active:    true,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			LogicalID:   tuicID,
			Protocol:    domain.ProtocolTUIC,
			DisplayName: "TUIC-Core-01",
			Server:      "198.51.100.71",
			Port:        8443,
			Credentials: domain.InboundProtocolCredential{
				UUID:              tuicUUID,
				Password:          tuicPass,
				CongestionControl: "bbr",
				UDPRelayMode:      "native",
				ALPN:              []string{"h3"},
				SNI:               "tuic.example.com",
			},
			Active:    true,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			LogicalID:   ssID,
			Protocol:    domain.ProtocolSS,
			DisplayName: "SS-Core-01",
			Server:      "198.51.100.72",
			Port:        8388,
			Credentials: domain.InboundProtocolCredential{
				Method:   "aes-256-gcm",
				Password: ssPass,
			},
			Active:    true,
			CreatedAt: now,
			UpdatedAt: now,
		},
	}); err != nil {
		t.Fatalf("upsert nodes: %v", err)
	}
	attachTestNodeToEnabledSub(t, db, wgID, tuicID, ssID)

	revID := domain.MustNewUUIDv7()
	_ = revRepo.Create(ctx, &domain.ConfigurationRevision{
		ID:            revID,
		ContentDigest: "sha256:wg-tuic-rev",
		State:         domain.RevisionStateActive,
		CreatedAt:     now,
	})
	groupID := domain.MustNewUUIDv7()
	_ = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
		ID:        groupID,
		Name:      "ProxySelect",
		GroupType: domain.GroupTypeSelect,
	})
	_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
		{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &wgID, Position: 0},
		{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &tuicID, Position: 1},
		{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &ssID, Position: 2},
	})
	_ = policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
		Enabled:       true,
		ID:            domain.MustNewUUIDv7(),
		RevisionID:    revID,
		TargetGroupID: groupID,
		Expression:    "MATCH",
		Position:      0,
	})

	// 1. Mihomo, Sing-Box, and Surge MUST succeed with real WireGuard & TUIC parameters over HTTP
	for _, target := range []string{"mihomo", "singbox", "surge"} {
		preReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preflight", strings.NewReader(fmt.Sprintf(`{"target": %q}`, target)))
		preReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		preReq.Header.Set("Content-Type", "application/json")
		preRec := httptest.NewRecorder()
		router.ServeHTTP(preRec, preReq)
		if preRec.Code != http.StatusOK {
			t.Fatalf("preflight %s failed with %d: %s", target, preRec.Code, preRec.Body.String())
		}

		prevReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(fmt.Sprintf(`{"target": %q}`, target)))
		prevReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		prevReq.Header.Set("Content-Type", "application/json")
		prevRec := httptest.NewRecorder()
		router.ServeHTTP(prevRec, prevReq)
		if prevRec.Code != http.StatusOK {
			t.Fatalf("preview %s failed with %d: %s", target, prevRec.Code, prevRec.Body.String())
		}
		if prevRec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("expected Cache-Control: no-store on preview, got %q", prevRec.Header().Get("Cache-Control"))
		}

		var prevResp previewResponse
		_ = json.Unmarshal(prevRec.Body.Bytes(), &prevResp)

		pubReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target": %q, "snapshot_id": %q}`, target, prevResp.Data.SnapshotID)))
		pubReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		pubReq.Header.Set("Content-Type", "application/json")
		pubRec := httptest.NewRecorder()
		router.ServeHTTP(pubRec, pubReq)
		if pubRec.Code != http.StatusCreated {
			t.Fatalf("publish %s failed with %d: %s", target, pubRec.Code, pubRec.Body.String())
		}
		var pubResp publicationCreateResponse
		_ = json.Unmarshal(pubRec.Body.Bytes(), &pubResp)

		dlReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubResp.Data.Publication.ID, pubResp.Data.RawToken), nil)
		dlRec := httptest.NewRecorder()
		router.ServeHTTP(dlRec, dlReq)
		if dlRec.Code != http.StatusOK {
			t.Fatalf("download %s failed with %d: %s", target, dlRec.Code, dlRec.Body.String())
		}
		dlBody := dlRec.Body.String()
		for _, want := range []string{wgPrivKey, wgPubKey, tuicUUID, tuicPass, ssPass, "198.51.100.70", "198.51.100.71"} {
			if !strings.Contains(dlBody, want) {
				t.Fatalf("downloaded %s output missing expected WG/TUIC/SS credential field %q:\n%s", target, want, dlBody)
			}
		}
	}

	// 2. Quantumult-X automatically excludes WG/TUIC and exports the compatible SS node
	{
		// Preview succeeds with one included node and two exclusions without leaking excluded secrets
		qxPrevReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "qx"}`))
		qxPrevReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		qxPrevReq.Header.Set("Content-Type", "application/json")
		qxPrevRec := httptest.NewRecorder()
		router.ServeHTTP(qxPrevRec, qxPrevReq)
		if qxPrevRec.Code != http.StatusOK {
			t.Fatalf("expected 200 for automatically filtered qx preview, got %d: %s", qxPrevRec.Code, qxPrevRec.Body.String())
		}
		var qxPrevResp struct {
			Data struct {
				SnapshotID    string `json:"snapshot_id"`
				Content       string `json:"content"`
				ContentDigest string `json:"content_digest"`
				Manifest      struct {
					NodeCount     int `json:"node_count"`
					ExcludedCount int `json:"excluded_count"`
					Included      []struct {
						NodeID string `json:"node_id"`
					} `json:"included"`
					Excluded []struct {
						NodeID string `json:"node_id"`
						Code   string `json:"code"`
						Reason string `json:"reason"`
					} `json:"excluded"`
				} `json:"manifest"`
			} `json:"data"`
		}
		if err := json.Unmarshal(qxPrevRec.Body.Bytes(), &qxPrevResp); err != nil {
			t.Fatalf("unmarshal qx preview: %v", err)
		}
		if qxPrevResp.Data.Manifest.NodeCount != 1 {
			t.Fatalf("expected 1 compatible node for qx, got %d", qxPrevResp.Data.Manifest.NodeCount)
		}
		if qxPrevResp.Data.Manifest.ExcludedCount != 2 {
			t.Fatalf("expected 2 excluded nodes for qx, got %d", qxPrevResp.Data.Manifest.ExcludedCount)
		}
		if !strings.Contains(qxPrevResp.Data.Content, ssPass) || !strings.Contains(qxPrevResp.Data.Content, "tag=SS-Core-01") {
			t.Fatalf("qx preview missing expected SS node content: %s", qxPrevResp.Data.Content)
		}
		if strings.Contains(qxPrevResp.Data.Content, wgPrivKey) || strings.Contains(qxPrevResp.Data.Content, tuicPass) {
			t.Fatalf("qx preview leaked unsupported WG/TUIC secrets: %s", qxPrevResp.Data.Content)
		}

		// Publish the automatically filtered QX draft
		qxPubReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target": "qx", "snapshot_id": %q}`, qxPrevResp.Data.SnapshotID)))
		qxPubReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		qxPubReq.Header.Set("Content-Type", "application/json")
		qxPubRec := httptest.NewRecorder()
		router.ServeHTTP(qxPubRec, qxPubReq)
		if qxPubRec.Code != http.StatusCreated {
			t.Fatalf("publish filtered qx draft failed with %d: %s", qxPubRec.Code, qxPubRec.Body.String())
		}
		var qxPubResp publicationCreateResponse
		if err := json.Unmarshal(qxPubRec.Body.Bytes(), &qxPubResp); err != nil {
			t.Fatalf("unmarshal qx publish response: %v", err)
		}

		// Download with valid token
		qxDlReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", qxPubResp.Data.Publication.ID, qxPubResp.Data.RawToken), nil)
		qxDlRec := httptest.NewRecorder()
		router.ServeHTTP(qxDlRec, qxDlReq)
		if qxDlRec.Code != http.StatusOK {
			t.Fatalf("download qx failed with %d: %s", qxDlRec.Code, qxDlRec.Body.String())
		}
		if qxDlRec.Body.String() != qxPrevResp.Data.Content {
			t.Fatalf("qx download content does not match preview content")
		}

		// Download with invalid token returns 401
		badDlReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=bad-token", qxPubResp.Data.Publication.ID), nil)
		badDlRec := httptest.NewRecorder()
		router.ServeHTTP(badDlRec, badDlReq)
		if badDlRec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for bad token download on qx, got %d", badDlRec.Code)
		}
	}

	// 3. Verify Surge and Quantumult-X succeed end-to-end (including restart recovery & credential rotation guard) when only supported nodes are active
	_, _ = db.ExecContext(ctx, "UPDATE nodes SET active = 0 WHERE logical_id IN (?, ?);", wgID, tuicID)
	_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
		{ID: domain.MustNewUUIDv7(), ParentGroupID: groupID, NodeLogicalID: &ssID, Position: 0},
	})

	for _, target := range []string{"surge", "qx"} {
		prevReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(fmt.Sprintf(`{"target": %q}`, target)))
		prevReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		prevReq.Header.Set("Content-Type", "application/json")
		prevRec := httptest.NewRecorder()
		router.ServeHTTP(prevRec, prevReq)
		var prevResp struct {
			Data struct {
				SnapshotID string `json:"snapshot_id"`
			} `json:"data"`
		}
		_ = json.Unmarshal(prevRec.Body.Bytes(), &prevResp)

		pubReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target": %q, "snapshot_id": %q}`, target, prevResp.Data.SnapshotID)))
		pubReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		pubReq.Header.Set("Content-Type", "application/json")
		pubRec := httptest.NewRecorder()
		router.ServeHTTP(pubRec, pubReq)
		if pubRec.Code != http.StatusCreated {
			t.Fatalf("publish %s with supported SS node failed with %d: %s", target, pubRec.Code, pubRec.Body.String())
		}
		var pubResp publicationCreateResponse
		_ = json.Unmarshal(pubRec.Body.Bytes(), &pubResp)

		// Restart recovery succeeds
		restartedRouter, _ := setupPublicationTestRouter(t, db)
		dlReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubResp.Data.Publication.ID, pubResp.Data.RawToken), nil)
		dlRec := httptest.NewRecorder()
		restartedRouter.ServeHTTP(dlRec, dlReq)
		if dlRec.Code != http.StatusOK || !strings.Contains(dlRec.Body.String(), ssPass) {
			t.Fatalf("restart recovery for %s failed: code=%d body=%s", target, dlRec.Code, dlRec.Body.String())
		}
	}
}

func TestPublication_MihomoPreviewTargetedIntegration_HTTP_Socks5_AnyTLS_Mihomo200_Others422(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, pubSvc := setupPublicationTestRouter(t, db)
	ctx := context.Background()

	nodeRepo := sqlite.NewNodeRepository(db)

	httpID := domain.ComputeNodeLogicalID(domain.ProtocolHTTP, "http.proxy.example.com", 8080, nil)
	socksID := domain.ComputeNodeLogicalID(domain.ProtocolSocks5, "socks.proxy.example.com", 1080, nil)
	anytlsID := domain.ComputeNodeLogicalID(domain.ProtocolAnyTLS, "anytls.proxy.example.com", 443, nil)
	vmessID := domain.ComputeNodeLogicalID(domain.ProtocolVMess, "vmess.proxy.example.com", 443, nil)

	nodes := []domain.Node{
		{
			LogicalID:   httpID,
			Protocol:    domain.ProtocolHTTP,
			DisplayName: "HTTP-Node",
			Server:      "http.proxy.example.com",
			Port:        8080,
			Credentials: domain.InboundProtocolCredential{
				Username: "user-http",
				Password: "pass-http-secret",
				Transport: map[string]string{
					"tls":              "true",
					"sni":              "http.proxy.example.com",
					"skip_cert_verify": "true",
					"headers":          `{"X-Custom-Header":"custom-val"}`,
				},
			},
			Active:    true,
			UpdatedAt: domain.NowUTC(),
		},
		{
			LogicalID:   socksID,
			Protocol:    domain.ProtocolSocks5,
			DisplayName: "SOCKS5-Node",
			Server:      "socks.proxy.example.com",
			Port:        1080,
			Credentials: domain.InboundProtocolCredential{
				Username: "user-socks",
				Password: "pass-socks-secret",
				Transport: map[string]string{
					"udp":              "true",
					"tls":              "true",
					"sni":              "socks.proxy.example.com",
					"skip_cert_verify": "true",
				},
			},
			Active:    true,
			UpdatedAt: domain.NowUTC(),
		},
		{
			LogicalID:   anytlsID,
			Protocol:    domain.ProtocolAnyTLS,
			DisplayName: "AnyTLS-Node",
			Server:      "anytls.proxy.example.com",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{
				Password: "pass-anytls-secret",
				Transport: map[string]string{
					"sni":                         "anytls.proxy.example.com",
					"alpn":                        "h2,http/1.1",
					"fp":                          "chrome",
					"skip_cert_verify":            "true",
					"udp":                         "true",
					"idle-session-check-interval": "30",
					"idle-session-timeout":        "60",
					"min-idle-session":            "1",
				},
			},
			Active:    true,
			UpdatedAt: domain.NowUTC(),
		},
		{
			LogicalID:   vmessID,
			Protocol:    domain.ProtocolVMess,
			DisplayName: "VMess-Node",
			Server:      "vmess.proxy.example.com",
			Port:        443,
			Credentials: domain.InboundProtocolCredential{
				UUID:    "11111111-1111-1111-1111-111111111111",
				Method:  "auto",
				AlterID: 0,
				Transport: map[string]string{
					"network": "ws",
					"tls":     "true",
					"sni":     "vmess.proxy.example.com",
					"path":    "/vmess-ws",
					"host":    "vmess.proxy.example.com",
				},
			},
			Active:    true,
			UpdatedAt: domain.NowUTC(),
		},
	}

	if err := nodeRepo.UpsertBatch(ctx, nodes); err != nil {
		t.Fatalf("failed to insert test nodes: %v", err)
	}
	attachTestNodeToEnabledSub(t, db, httpID, socksID, anytlsID, vmessID)

	revRepo := sqlite.NewRevisionRepository(db)
	revID, _ := domain.NewUUIDv7()
	_ = revRepo.Create(ctx, &domain.ConfigurationRevision{
		ID:            revID,
		ContentDigest: "sha256:mixed-protocols-rev-digest",
		State:         domain.RevisionStateDraft,
		CreatedAt:     domain.NowUTC(),
	})
	_ = revRepo.SetActive(ctx, revID)

	policyRepo := sqlite.NewPolicyRepository(db)
	groupID, _ := domain.NewUUIDv7()
	_ = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
		ID:        groupID,
		Name:      "ALL-NODES",
		GroupType: domain.GroupTypeSelect,
	})
	_ = policyRepo.SetEdgesForGroup(ctx, groupID, []domain.GroupEdge{
		{ID: "e1", ParentGroupID: groupID, NodeLogicalID: &httpID, Position: 0},
		{ID: "e2", ParentGroupID: groupID, NodeLogicalID: &socksID, Position: 1},
		{ID: "e3", ParentGroupID: groupID, NodeLogicalID: &anytlsID, Position: 2},
		{ID: "e4", ParentGroupID: groupID, NodeLogicalID: &vmessID, Position: 3},
	})
	ruleID, _ := domain.NewUUIDv7()
	_ = policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
		ID:            ruleID,
		RevisionID:    revID,
		TargetGroupID: groupID,
		Expression:    "MATCH",
		Position:      0,
		Enabled:       true,
	})

	// 1. POST /api/v1/publications/preview target=mihomo -> 200 OK
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "mihomo"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for mihomo preview with HTTP/SOCKS5/AnyTLS, got %d: %s", rec.Code, rec.Body.String())
		}
		var prevResp struct {
			Data struct {
				SnapshotID string                     `json:"snapshot_id"`
				Target     string                     `json:"target"`
				Content    string                     `json:"content"`
				Manifest   domain.PublicationManifest `json:"manifest"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &prevResp); err != nil {
			t.Fatalf("failed to decode preview response: %v", err)
		}
		if prevResp.Data.Target != "mihomo" {
			t.Errorf("expected target=mihomo, got %s", prevResp.Data.Target)
		}
		if prevResp.Data.SnapshotID == "" {
			t.Errorf("expected non-empty snapshot_id")
		}
		if prevResp.Data.Manifest.NodeCount != 4 {
			t.Errorf("expected 4 nodes in manifest, got %d", prevResp.Data.Manifest.NodeCount)
		}

		content := prevResp.Data.Content
		for _, substr := range []string{
			"type: http",
			"username: user-http",
			"password: pass-http-secret",
			"X-Custom-Header: custom-val",
			"type: socks5",
			"username: user-socks",
			"password: pass-socks-secret",
			"type: anytls",
			"password: pass-anytls-secret",
			"idle-session-check-interval: 30",
			"idle-session-timeout: 60",
			"min-idle-session: 1",
			"type: vmess",
		} {
			if !strings.Contains(content, substr) {
				t.Errorf("expected compiled YAML to contain %q, but missing:\n%s", substr, content)
			}
		}

		// Validate with official mihomo CLI if present
		if mihomoBin := findMihomoBinary(); mihomoBin != "" {
			tmpDir := t.TempDir()
			cfgPath := filepath.Join(tmpDir, "config.yaml")
			if writeErr := os.WriteFile(cfgPath, []byte(content), 0o600); writeErr != nil {
				t.Fatalf("write temp config: %v", writeErr)
			}
			cmd := exec.Command(mihomoBin, "-t", "-d", tmpDir, "-f", cfgPath)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("official mihomo -t failed on compiled YAML: %v\nOutput: %s", err, string(out))
			}
		}
	}

	// 2. Each pure-node target keeps VMess and automatically excludes HTTP, SOCKS5 and AnyTLS
	for _, target := range []string{"singbox", "surge", "qx"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(fmt.Sprintf(`{"target": %q}`, target)))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for automatically filtered %s preview, got %d: %s", target, rec.Code, rec.Body.String())
		}
		var prevResp struct {
			Data struct {
				Content  string                     `json:"content"`
				Manifest domain.PublicationManifest `json:"manifest"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &prevResp); err != nil {
			t.Fatalf("failed to decode %s preview response: %v", target, err)
		}
		manifest := prevResp.Data.Manifest
		if manifest.NodeCount != 1 || manifest.ExcludedCount != 3 {
			t.Fatalf("expected one included and three excluded nodes for %s, got %+v", target, manifest)
		}
		if len(manifest.Included) != 1 || manifest.Included[0].NodeID != vmessID {
			t.Errorf("expected VMess as the only included node for %s, got %+v", target, manifest.Included)
		}
		excludedIDs := make(map[string]bool)
		wantLabels := map[string]string{httpID: "HTTP-Node", socksID: "SOCKS5-Node", anytlsID: "AnyTLS-Node"}
		for _, excluded := range manifest.Excluded {
			excludedIDs[excluded.NodeID] = true
			if excluded.DisplayName != wantLabels[excluded.NodeID] {
				t.Errorf("missing snapshot identity in %s management preview: %+v", target, excluded)
			}
			if excluded.Code != "unsupported_target_capability" || excluded.Reason == "" {
				t.Errorf("expected target-specific exclusion reason for %s, got %+v", target, excluded)
			}
		}
		if len(excludedIDs) != 3 || !excludedIDs[httpID] || !excludedIDs[socksID] || !excludedIDs[anytlsID] {
			t.Errorf("unexpected %s exclusions: %+v", target, manifest.Excluded)
		}
		if !strings.Contains(prevResp.Data.Content, "VMess-Node") {
			t.Errorf("expected VMess node in %s content, got %s", target, prevResp.Data.Content)
		}
		for _, secret := range []string{"pass-http-secret", "pass-socks-secret", "pass-anytls-secret"} {
			if strings.Contains(prevResp.Data.Content, secret) {
				t.Errorf("%s output contains excluded node credentials", target)
			}
		}
	}

	_ = pubSvc
}

func TestPublication_MihomoPreviewAndPublish_OptInPruneEmptyOptionalGroup(t *testing.T) {
	db := newCleanSQLiteDB(t)
	router, pubSvc := setupPublicationTestRouter(t, db, publication.WithNodeFilterRepository(sqlite.NewNodeFilterRepository(db)))
	ctx := context.Background()

	nodeRepo := sqlite.NewNodeRepository(db)
	nodeID := domain.ComputeNodeLogicalID(domain.ProtocolSS, "ss.example.com", 8388, nil)
	err := nodeRepo.UpsertBatch(ctx, []domain.Node{
		{
			LogicalID:   nodeID,
			Protocol:    domain.ProtocolSS,
			DisplayName: "SS-Node-1",
			Server:      "ss.example.com",
			Port:        8388,
			Credentials: domain.InboundProtocolCredential{
				Method:   "aes-256-gcm",
				Password: "ss-password-123",
			},
			Active:    true,
			UpdatedAt: domain.NowUTC(),
		},
	})
	if err != nil {
		t.Fatalf("failed to insert test node: %v", err)
	}
	attachTestNodeToEnabledSub(t, db, nodeID)

	revRepo := sqlite.NewRevisionRepository(db)
	revID, _ := domain.NewUUIDv7()
	_ = revRepo.Create(ctx, &domain.ConfigurationRevision{
		ID:            revID,
		ContentDigest: "sha256:warp-prune-test",
		State:         domain.RevisionStateDraft,
		CreatedAt:     domain.NowUTC(),
	})
	_ = revRepo.SetActive(ctx, revID)

	policyRepo := sqlite.NewPolicyRepository(db)
	warpGroupID, _ := domain.NewUUIDv7()
	_ = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
		ID:        warpGroupID,
		Name:      "WARP",
		GroupType: domain.GroupTypeURLTest,
	})
	// WARP has NO edges (0 members)!

	parentGroupID, _ := domain.NewUUIDv7()
	_ = policyRepo.CreateGroup(ctx, &domain.NodeGroup{
		ID:        parentGroupID,
		Name:      "选择节点",
		GroupType: domain.GroupTypeSelect,
	})
	// Parent group has 2 edges: SS-Node-1 and WARP
	_ = policyRepo.SetEdgesForGroup(ctx, parentGroupID, []domain.GroupEdge{
		{ID: "e1", ParentGroupID: parentGroupID, NodeLogicalID: &nodeID, Position: 0},
		{ID: "e2", ParentGroupID: parentGroupID, ChildGroupID: &warpGroupID, Position: 1},
	})

	ruleID, _ := domain.NewUUIDv7()
	_ = policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
		ID:            ruleID,
		RevisionID:    revID,
		TargetGroupID: parentGroupID,
		Expression:    "MATCH",
		Position:      0,
		Enabled:       true,
	})

	// Without global PASS fallback, an unpruned empty optional group remains invalid
	emptyPass := false
	if err := sqlite.NewNodeFilterRepository(db).SetGlobalFilter(ctx, &domain.GlobalNodeFilter{EmptyFallbackPass: &emptyPass}); err != nil {
		t.Fatalf("failed to disable global filter empty pass: %v", err)
	}

	// Capture initial DB state to verify DB is never modified
	var initialGroupCount, initialEdgeCount, initialRuleCount int
	_ = db.QueryRow("SELECT count(*) FROM node_groups").Scan(&initialGroupCount)
	_ = db.QueryRow("SELECT count(*) FROM group_edges").Scan(&initialEdgeCount)
	_ = db.QueryRow("SELECT count(*) FROM policy_rules").Scan(&initialRuleCount)

	// 1. Preview WITHOUT pruning returns 422 required_nonempty
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "mihomo"}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for preview with empty WARP group, got %d: %s", rec.Code, rec.Body.String())
		}
		var errResp struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "required_nonempty" {
			t.Errorf("expected required_nonempty code, got %s", errResp.Code)
		}
	}

	// Preflight and preview must apply the same optional-group pruning decision.
	for _, tc := range []struct {
		name, method, path, body string
		wantStatus               int
		wantAllowed              bool
	}{
		{"post without prune", http.MethodPost, "/api/v1/publications/preflight", `{"target":"mihomo"}`, http.StatusOK, false},
		{"get without prune", http.MethodGet, "/api/v1/publications/preflight?target=mihomo", "", http.StatusOK, false},
		{"post with prune", http.MethodPost, "/api/v1/publications/preflight", `{"target":"mihomo","prune_unavailable_optional_groups":true}`, http.StatusOK, true},
		{"get with prune", http.MethodGet, "/api/v1/publications/preflight?target=mihomo&prune_unavailable_optional_groups=true", "", http.StatusOK, true},
		{"post invalid prune", http.MethodPost, "/api/v1/publications/preflight", `{"target":"mihomo","prune_unavailable_optional_groups":"invalid"}`, http.StatusUnprocessableEntity, false},
		{"get invalid prune", http.MethodGet, "/api/v1/publications/preflight?target=mihomo&prune_unavailable_optional_groups=invalid", "", http.StatusBadRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+testAdminToken)
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("preflight status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			var response struct {
				Data struct {
					Allowed bool   `json:"allowed"`
					Target  string `json:"target"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode preflight: %v", err)
			}
			if response.Data.Target != "mihomo" || response.Data.Allowed != tc.wantAllowed {
				t.Fatalf("preflight target/allowed = %q/%t, want mihomo/%t", response.Data.Target, response.Data.Allowed, tc.wantAllowed)
			}
		})
	}

	// 2. Preview WITH prune_unavailable_optional_groups: true returns 200 OK
	var snapshotID string
	var previewContent string
	var previewContentDigest string
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target": "mihomo", "prune_unavailable_optional_groups": true}`))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for preview with prune_unavailable_optional_groups: true, got %d: %s", rec.Code, rec.Body.String())
		}
		var prevResp struct {
			Data struct {
				SnapshotID    string                `json:"snapshot_id"`
				Content       string                `json:"content"`
				ContentDigest string                `json:"content_digest"`
				Diagnostics   []resolver.Diagnostic `json:"diagnostics"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &prevResp); err != nil {
			t.Fatalf("failed to decode preview response: %v", err)
		}
		snapshotID = prevResp.Data.SnapshotID
		previewContent = prevResp.Data.Content
		previewContentDigest = prevResp.Data.ContentDigest

		if snapshotID == "" {
			t.Errorf("expected non-empty snapshot_id")
		}

		// The application exposes stable group identity and safe guidance, not
		// private group names or the compiler's selector-reference text.
		foundPruneDiag := false
		for _, d := range prevResp.Data.Diagnostics {
			if d.Code == "optional_group_pruned" && d.Target == warpGroupID {
				foundPruneDiag = true
				if d.Severity != resolver.DiagnosticSeverityWarning || d.Reason != "disabled-source" || !strings.Contains(d.Message, "暂不可用，本次备选移除，用户设置保留") {
					t.Errorf("prune diagnostic lost safe guidance, severity or reason: %+v", d)
				}
				if strings.Contains(d.Message, "WARP") || strings.Contains(d.Message, "选择节点") {
					t.Error("prune diagnostic exposed private policy group names")
				}
			}
		}
		if !foundPruneDiag {
			t.Errorf("expected optional_group_pruned diagnostic for the stable group ID, got %+v", prevResp.Data.Diagnostics)
		}

		// Content must not contain empty WARP group
		if strings.Contains(previewContent, "name: WARP") {
			t.Errorf("rendered YAML must not contain pruned WARP group:\n%s", previewContent)
		}
		if strings.Contains(previewContent, "- WARP") {
			t.Errorf("rendered YAML must not reference pruned WARP group in parent:\n%s", previewContent)
		}

		// Official mihomo -t validation if binary present
		if mihomoBin := findMihomoBinary(); mihomoBin != "" {
			tmpDir := t.TempDir()
			cfgPath := filepath.Join(tmpDir, "config.yaml")
			if writeErr := os.WriteFile(cfgPath, []byte(previewContent), 0o600); writeErr != nil {
				t.Fatalf("write temp config: %v", writeErr)
			}
			cmd := exec.Command(mihomoBin, "-t", "-d", tmpDir, "-f", cfgPath)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("official mihomo -t failed on pruned config: %v\nOutput: %s", err, string(out))
			}
		}
	}

	// 3. Publish using the snapshot_id from the pruned preview -> 201 Created
	var pubID, rawToken string
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target": "mihomo", "snapshot_id": %q}`, snapshotID)))
		req.Header.Set("Authorization", "Bearer "+testAdminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created for publication, got %d: %s", rec.Code, rec.Body.String())
		}
		var pubResp publicationCreateResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &pubResp); err != nil {
			t.Fatalf("failed to decode publish response: %v", err)
		}
		pubID = pubResp.Data.Publication.ID
		rawToken = pubResp.Data.RawToken
		if pubResp.Data.ContentDigest != previewContentDigest {
			t.Errorf("content digest mismatch between preview and publication: %s vs %s", previewContentDigest, pubResp.Data.ContentDigest)
		}
	}

	// 4. Download publication from client endpoint /publish/v1/{id}?token={token} -> 200 OK with identical bytes
	{
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/publish/v1/%s?token=%s", pubID, rawToken), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for download, got %d: %s", rec.Code, rec.Body.String())
		}
		if rec.Body.String() != previewContent {
			t.Fatalf("downloaded content does not match preview content")
		}
	}

	// 5. Verify database counts remain strictly unchanged (0 DB mutations)
	var finalGroupCount, finalEdgeCount, finalRuleCount int
	_ = db.QueryRow("SELECT count(*) FROM node_groups").Scan(&finalGroupCount)
	_ = db.QueryRow("SELECT count(*) FROM group_edges").Scan(&finalEdgeCount)
	_ = db.QueryRow("SELECT count(*) FROM policy_rules").Scan(&finalRuleCount)

	if finalGroupCount != initialGroupCount || finalEdgeCount != initialEdgeCount || finalRuleCount != initialRuleCount {
		t.Fatalf("DB was modified! groups: %d->%d, edges: %d->%d, rules: %d->%d",
			initialGroupCount, finalGroupCount, initialEdgeCount, finalEdgeCount, initialRuleCount, finalRuleCount)
	}

	_ = pubSvc
}
