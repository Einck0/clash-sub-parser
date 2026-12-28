package http_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func seedFullLiveSubscriptionData(t *testing.T, db *sql.DB, target domain.CompilerTarget) (*domain.SubscriptionLink, string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()

	// 1. Revision
	revID := "rev-client-1"
	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO configuration_revisions (id, parent_id, content_digest, state, created_at)
		VALUES (?, NULL, 'digest-rev-1', 'active', ?);
	`, revID, now.Format(time.RFC3339Nano))

	// 2. Admission rule
	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO admission_rules (id, revision_id, name, expression, action, position)
		VALUES ('ar-client-1', ?, 'Allow All', 'true', 'allow', 0);
	`, revID)

	// 3. Subscription & fetch
	subID := "sub-client-1"
	fetchID := "fetch-client-1"
	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO subscriptions (id, name, source_url_secret_ref, enabled, revision, created_at, updated_at)
		VALUES (?, 'Sub Client', 'secret://url', 1, '1', ?, ?);
	`, subID, now.Format(time.RFC3339), now.Format(time.RFC3339))

	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO subscription_fetches (id, subscription_id, started_at, outcome, content_digest, nodes_parsed, nodes_valid)
		VALUES (?, ?, ?, 'success', 'hash-1', 1, 1);
	`, fetchID, subID, now.Format(time.RFC3339Nano))

	// 4. Node
	nodeID := "node_0123456789abcdef"
	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO nodes (logical_id, protocol, display_name, server, port, config_json, active, created_at, updated_at, connection_revision)
		VALUES (?, 'ss', 'Live Node 1', '1.2.3.4', 8388, '{"method":"aes-128-gcm","password":"secret"}', 1, ?, ?, 1);
	`, nodeID, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))

	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id)
		VALUES (?, ?, ?);
	`, nodeID, subID, fetchID)

	// 5. Node group & source (for Mihomo)
	sqlitetest.AdoptSourceFixture(t, db, subID, fetchID)
	groupID := domain.MustNewUUIDv7()
	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO node_groups (id, name, group_type, created_at, updated_at, empty_fallback_pass, revision)
		VALUES (?, 'Proxy', 'select', ?, ?, 0, 1);
	`, groupID, now.Format(time.RFC3339), now.Format(time.RFC3339))

	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO policy_group_sources (id, group_id, operation, kind, position, node_logical_id, created_at, updated_at)
		VALUES ('pgs-c-1', ?, 'add', 'manual_node', 0, ?, ?, ?);
	`, groupID, nodeID, now.Format(time.RFC3339), now.Format(time.RFC3339))

	_, _ = db.ExecContext(ctx, `
		INSERT OR IGNORE INTO policy_rules (id, revision_id, target_group_id, expression, position)
		VALUES ('pr-c-1', ?, ?, 'MATCH', 0);
	`, revID, groupID)

	// 6. Create subscription link
	rawToken := "pub_secret_client_token_1234567890abcdef"
	tokenHash := publication.HashToken(rawToken)
	linkID := "link-" + string(target) + "-1"
	link := &domain.SubscriptionLink{
		ID:        linkID,
		Label:     "Test Link " + string(target),
		Target:    target,
		Token:     rawToken,
		TokenHash: tokenHash,
		State:     domain.SubscriptionLinkStateActive,
		IsDefault: true,
		CreatedAt: now,
		UpdatedAt: now,
	}

	linkRepo := sqlite.NewSubscriptionLinkRepository(db)
	_ = linkRepo.Create(ctx, link)

	return link, rawToken
}

func TestLiveSubscriptionClientEndpoint_AuthenticationAndRejections(t *testing.T) {
	router, db, _, _ := setupLiveSubTestRouter(t)

	link, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetMihomo)

	basePath := "/subscribe/v1/" + link.ID

	assertSecurityHeaders := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("expected Cache-Control: no-store, got %q", cc)
		}
		if ref := rec.Header().Get("Referrer-Policy"); ref != "no-referrer" {
			t.Fatalf("expected Referrer-Policy: no-referrer, got %q", ref)
		}
	}

	// 1. Valid request via Query parameter
	recQuery := doRequest(router, http.MethodGet, basePath+"?token="+rawToken, "", "")
	if recQuery.Code != http.StatusOK {
		t.Fatalf("GET via query token failed: %d, body: %s", recQuery.Code, recQuery.Body.String())
	}
	assertSecurityHeaders(t, recQuery)
	etag := recQuery.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on 200 response")
	}

	// 2. Valid request via Authorization: Bearer <token>
	recBearer := doRequest(router, http.MethodGet, basePath, "", rawToken)
	if recBearer.Code != http.StatusOK {
		t.Fatalf("GET via Bearer token failed: %d, body: %s", recBearer.Code, recBearer.Body.String())
	}
	assertSecurityHeaders(t, recBearer)

	// 3. Ambiguous credentials: both query token and Bearer token -> 401 token_ambiguous
	recBoth := doRequest(router, http.MethodGet, basePath+"?token="+rawToken, "", rawToken)
	if recBoth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for both query and Bearer, got %d", recBoth.Code)
	}
	assertSecurityHeaders(t, recBoth)

	// 4. Duplicate query parameter: ?token=a&token=b -> 400 token_ambiguous
	recDup := doRequest(router, http.MethodGet, basePath+"?token="+rawToken+"&token=other", "", "")
	if recDup.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for duplicate query token, got %d", recDup.Code)
	}
	assertSecurityHeaders(t, recDup)

	// 5. Casing collision query parameter: ?token=a&TOKEN=b -> 400 token_ambiguous
	recCase := doRequest(router, http.MethodGet, basePath+"?token="+rawToken+"&TOKEN="+rawToken, "", "")
	if recCase.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for case duplicate token, got %d", recCase.Code)
	}
	assertSecurityHeaders(t, recCase)

	// 6. Forbidden override parameters: ?token=a&target=singbox -> 422 override_parameters_rejected
	recOverride := doRequest(router, http.MethodGet, basePath+"?token="+rawToken+"&target=singbox", "", "")
	if recOverride.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for forbidden override parameters, got %d", recOverride.Code)
	}
	assertSecurityHeaders(t, recOverride)

	// 7. Missing credentials -> 401 unauthorized
	recNoAuth := doRequest(router, http.MethodGet, basePath, "", "")
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing credentials, got %d", recNoAuth.Code)
	}
	assertSecurityHeaders(t, recNoAuth)

	// 8. Invalid token -> 401 unauthorized
	recBadToken := doRequest(router, http.MethodGet, basePath+"?token=wrong_token", "", "")
	if recBadToken.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad token, got %d", recBadToken.Code)
	}
	assertSecurityHeaders(t, recBadToken)

	// 9. Master token or Admin token used on client subscription -> 401 unauthorized
	recMaster := doRequest(router, http.MethodGet, basePath+"?token=admin-secret-token", "", "")
	if recMaster.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when master/admin token is used on client link, got %d", recMaster.Code)
	}
	assertSecurityHeaders(t, recMaster)

	// 10. Non-existent link ID -> 404
	recNotFound := doRequest(router, http.MethodGet, "/subscribe/v1/non-existent-link?token="+rawToken, "", "")
	if recNotFound.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-existent link, got %d", recNotFound.Code)
	}
	assertSecurityHeaders(t, recNotFound)
}

func TestLiveSubscriptionClientEndpoint_ConditionalRequestAndRevocation(t *testing.T) {
	router, db, _, pubSvc := setupLiveSubTestRouter(t)

	link, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetSingBox)
	basePath := "/subscribe/v1/" + link.ID

	// 1. Initial request -> 200 OK with ETag
	rec := doRequest(router, http.MethodGet, basePath+"?token="+rawToken, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("initial GET failed: %d", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	if excl := rec.Header().Get("X-Export-Excluded-Count"); excl == "" {
		t.Fatal("missing X-Export-Excluded-Count header on 200 response")
	}

	// 2. Request with matching If-None-Match -> 304 Not Modified
	req304 := httptest.NewRequest(http.MethodGet, basePath+"?token="+rawToken, nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	router.ServeHTTP(rec304, req304)

	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec304.Code)
	}
	if excl := rec304.Header().Get("X-Export-Excluded-Count"); excl == "" {
		t.Fatalf("expected X-Export-Excluded-Count on 304, got %q", excl)
	}
	if cc := rec304.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on 304, got %q", cc)
	}
	if ref := rec304.Header().Get("Referrer-Policy"); ref != "no-referrer" {
		t.Fatalf("expected Referrer-Policy: no-referrer on 304, got %q", ref)
	}

	// 3. Revoke link -> subsequent conditional request with matching ETag MUST return 403 (checked before 304)
	err := pubSvc.RevokeSubscriptionLink(context.Background(), link.ID, domain.ActorKindAdmin, "test-rev")
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}

	reqRevoked := httptest.NewRequest(http.MethodGet, basePath+"?token="+rawToken, nil)
	reqRevoked.Header.Set("If-None-Match", etag)
	recRevoked := httptest.NewRecorder()
	router.ServeHTTP(recRevoked, reqRevoked)

	if recRevoked.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for revoked link on conditional request, got %d", recRevoked.Code)
	}
	if cc := recRevoked.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on 403, got %q", cc)
	}
}

func TestLiveSubscriptionClientEndpoint_NonMihomoIgnoresEmptyGroup(t *testing.T) {
	router, db, _, _ := setupLiveSubTestRouter(t)

	// Seed for TargetSurge
	link, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetSurge)

	// Add an empty group to database
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO node_groups (id, name, group_type, created_at, updated_at, empty_fallback_pass, revision)
		VALUES ('grp-empty', 'Empty Group', 'select', datetime('now'), datetime('now'), 0, 1);
	`)
	if err != nil {
		t.Fatalf("insert empty group failed: %v", err)
	}

	// Request Surge subscription: empty group MUST NOT block pure nodes export
	rec := doRequest(router, http.MethodGet, "/subscribe/v1/"+link.ID+"?token="+rawToken, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for Surge with empty group in DB, got %d body: %s", rec.Code, rec.Body.String())
	}
}

func TestExportTokenCannotAccessAdminAPI(t *testing.T) {
	router, db, settingsRepo, pubSvc := setupLiveSubTestRouter(t)

	_, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetMihomo)

	// 1. Using the client subscription token as Bearer to call Admin API -> 403 invalid_token_scope
	recAdmin := doRequest(router, http.MethodGet, "/api/v1/subscription-links", "", rawToken)
	if recAdmin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 invalid_token_scope when export token accesses admin API, got %d body: %s", recAdmin.Code, recAdmin.Body.String())
	}

	// 2. Open Mode: even when Admin authentication is open/disabled, export token MUST STILL be forbidden
	openRouter := transporthttp.NewRouter(transporthttp.RouterConfig{
		SettingsRepository:      settingsRepo,
		AuditRepository:         sqlite.NewAuditRepository(db),
		PublicationService:      pubSvc,
		IsSubscriptionLinkToken: pubSvc.IsSubscriptionLinkToken,
	})
	recOpenAdmin := doRequest(openRouter, http.MethodGet, "/api/v1/subscription-links", "", rawToken)
	if recOpenAdmin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 invalid_token_scope in open mode when export token accesses admin API, got %d body: %s", recOpenAdmin.Code, recOpenAdmin.Body.String())
	}

	// But an anonymous request without the export token succeeds in open mode
	recOpenAnon := doRequest(openRouter, http.MethodGet, "/api/v1/subscription-links", "", "")
	if recOpenAnon.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for anonymous request in open mode, got %d", recOpenAnon.Code)
	}
}

func TestLiveSubscriptionClientEndpoint_RotateToken_OldTokenRejected_NewTokenAccepted(t *testing.T) {
	router, db, _, pubSvc := setupLiveSubTestRouter(t)

	link, oldToken := seedFullLiveSubscriptionData(t, db, domain.TargetMihomo)
	basePath := "/subscribe/v1/" + link.ID

	// 1. Initially old token works
	recOld1 := doRequest(router, http.MethodGet, basePath+"?token="+oldToken, "", "")
	if recOld1.Code != http.StatusOK {
		t.Fatalf("initial GET with old token failed: %d", recOld1.Code)
	}

	// 2. Rotate token
	updatedLink, err := pubSvc.RotateSubscriptionLinkToken(context.Background(), link.ID, domain.ActorKindAdmin, "test-rotate")
	if err != nil {
		t.Fatalf("RotateSubscriptionLinkToken failed: %v", err)
	}
	newToken := updatedLink.Token

	// 3. Old token MUST return 401 Unauthorized
	recOld2 := doRequest(router, http.MethodGet, basePath+"?token="+oldToken, "", "")
	if recOld2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for rotated old token, got %d", recOld2.Code)
	}

	// 4. New token MUST return 200 OK
	recNew := doRequest(router, http.MethodGet, basePath+"?token="+newToken, "", "")
	if recNew.Code != http.StatusOK {
		t.Fatalf("expected 200 for new token, got %d body: %s", recNew.Code, recNew.Body.String())
	}
}

func TestLiveSubscriptionClientEndpoint_ZeroExportableNodes_Returns422(t *testing.T) {
	router, db, _, _ := setupLiveSubTestRouter(t)

	link, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetSingBox)

	// Deactivate all nodes
	_, err := db.ExecContext(context.Background(), `UPDATE nodes SET active = 0;`)
	if err != nil {
		t.Fatalf("failed to deactivate nodes: %v", err)
	}

	rec := doRequest(router, http.MethodGet, "/subscribe/v1/"+link.ID+"?token="+rawToken, "", "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 Unprocessable Entity when 0 exportable nodes, got %d body: %s", rec.Code, rec.Body.String())
	}
}

func TestLiveSubscriptionClientEndpoint_ConcurrentRequestsRaceSafety_And_ReadOnlyNoDraft(t *testing.T) {
	router, db, _, _ := setupLiveSubTestRouter(t)

	link, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetMihomo)
	basePath := "/subscribe/v1/" + link.ID + "?token=" + rawToken

	// Count drafts and frozen schema before requests.
	var revCountBefore, frozenTableCountBefore int
	if err := db.QueryRow(`SELECT count(*) FROM configuration_revisions WHERE state = 'draft';`).Scan(&revCountBefore); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('publications','publication_payload_refs')`).Scan(&frozenTableCountBefore); err != nil {
		t.Fatal(err)
	}
	if frozenTableCountBefore != 0 {
		t.Fatalf("removed frozen schema remains: %d tables", frozenTableCountBefore)
	}

	const concurrency = 10
	var wg sync.WaitGroup
	errCh := make(chan error, concurrency)
	etags := make([]string, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := doRequest(router, http.MethodGet, basePath, "", "")
			if rec.Code != http.StatusOK {
				errCh <- fmt.Errorf("goroutine %d got status %d: %s", idx, rec.Code, rec.Body.String())
				return
			}
			etag := rec.Header().Get("ETag")
			if etag == "" {
				errCh <- fmt.Errorf("goroutine %d missing ETag", idx)
				return
			}
			etags[idx] = etag
		}(i)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}

	// Verify all concurrent requests produced identical deterministic ETag
	firstEtag := etags[0]
	for idx, etag := range etags {
		if etag != firstEtag {
			t.Fatalf("goroutine %d produced differing ETag: %s vs %s", idx, etag, firstEtag)
		}
	}

	// Verify zero drafts were created and frozen storage remains absent.
	var revCountAfter, frozenTableCountAfter int
	if err := db.QueryRow(`SELECT count(*) FROM configuration_revisions WHERE state = 'draft';`).Scan(&revCountAfter); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('publications','publication_payload_refs')`).Scan(&frozenTableCountAfter); err != nil {
		t.Fatal(err)
	}

	if revCountAfter != revCountBefore {
		t.Fatalf("client GET created drafts: before=%d after=%d", revCountBefore, revCountAfter)
	}
	if frozenTableCountAfter != frozenTableCountBefore {
		t.Fatalf("client GET changed frozen storage absence: before=%d after=%d", frozenTableCountBefore, frozenTableCountAfter)
	}
}

func TestLiveSubscriptionClientEndpoint_ContextCancellation(t *testing.T) {
	router, db, _, _ := setupLiveSubTestRouter(t)

	link, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetMihomo)
	basePath := "/subscribe/v1/" + link.ID + "?token=" + rawToken

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel before executing

	req := httptest.NewRequest(http.MethodGet, basePath, nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	// Should not panic, should return cleanly
	router.ServeHTTP(rec, req)
}

func TestLiveSubscriptionClientEndpoint_GlobalEmptyGroupPassUsesNormalExport(t *testing.T) {
	router, db, _, _ := setupLiveSubTestRouter(t)

	link, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetMihomo)
	basePath := "/subscribe/v1/" + link.ID + "?token=" + rawToken
	ctx := context.Background()

	// 1. Mark subscription as primary
	_, err := db.ExecContext(ctx, `UPDATE subscriptions SET is_primary = 1 WHERE id = 'sub-client-1';`)
	if err != nil {
		t.Fatalf("failed to update primary subscription: %v", err)
	}

	// 2. Set global filter that excludes the fixture node.
	filterResult, err := db.ExecContext(ctx, `
		UPDATE global_node_filters
		SET filter_spec = '{"conditions":[{"field":"display_name","op":"contains","value":"NONEXISTENT"}]}'
		WHERE id = 1;
	`)
	if err != nil {
		t.Fatalf("failed to set global filter: %v", err)
	}
	if affected, err := filterResult.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("expected global filter update to affect its row, affected=%d err=%v", affected, err)
	}

	var fixtureNodeName string
	if err := db.QueryRowContext(ctx, `SELECT display_name FROM nodes WHERE logical_id = ?`, "node_0123456789abcdef").Scan(&fixtureNodeName); err != nil {
		t.Fatalf("failed to read seeded fixture node: %v", err)
	}
	// setupLiveSubTestRouter already seeds this ID; INSERT OR IGNORE keeps its display name.
	if fixtureNodeName != "Admin Test Node" {
		t.Fatalf("unexpected seeded fixture node name: %q", fixtureNodeName)
	}

	// The global empty-group PASS setting defaults to enabled. Export must keep
	// the normal rendered config (including the now-empty Proxy group), not
	// substitute the original subscription or another fallback body.
	rec := doRequest(router, http.MethodGet, basePath, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with global empty-group PASS enabled, got %d body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "proxies: []") {
		t.Errorf("expected normal Mihomo config with empty top-level proxies, got: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "- empty-fallback: PASS") || !strings.Contains(rec.Body.String(), "- PASS") || !strings.Contains(rec.Body.String(), "name: Proxy") {
		t.Errorf("expected empty group to contain PASS in normal Mihomo config, got: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "MATCH,Proxy") {
		t.Errorf("expected normal rule to target the empty Proxy group, got: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "主订阅兜底") || strings.Contains(rec.Body.String(), fixtureNodeName) {
		t.Errorf("empty-group PASS must not substitute fallback or include the filtered fixture node %q: %s", fixtureNodeName, rec.Body.String())
	}

	// Explicitly disabling global empty-group PASS preserves strict rejection.
	strictResult, err := db.ExecContext(ctx, `UPDATE global_node_filters SET empty_fallback_pass = 0 WHERE id = 1;`)
	if err != nil {
		t.Fatalf("failed to disable global empty-group PASS: %v", err)
	}
	if affected, err := strictResult.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("expected strict-off update to affect the global filter row, affected=%d err=%v", affected, err)
	}
	var strictOff bool
	var filterSpec string
	if err := db.QueryRowContext(ctx, `SELECT empty_fallback_pass, filter_spec FROM global_node_filters WHERE id = 1`).Scan(&strictOff, &filterSpec); err != nil {
		t.Fatalf("failed to verify strict-off setting and retained filter: %v", err)
	}
	if strictOff || !strings.Contains(filterSpec, "NONEXISTENT") {
		t.Fatalf("expected strict-off to retain the excluding filter, pass=%t filter=%q", strictOff, filterSpec)
	}
	recStrict := doRequest(router, http.MethodGet, basePath, "", "")
	if recStrict.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 with global empty-group PASS disabled, got %d body: %s", recStrict.Code, recStrict.Body.String())
	}

	// Restore PASS for the independent disabled-subscription check: it must not
	// turn a disabled subscription into a successful fallback response.
	_, err = db.ExecContext(ctx, `UPDATE global_node_filters SET empty_fallback_pass = 1 WHERE id = 1;`)
	if err != nil {
		t.Fatalf("failed to restore global empty-group PASS: %v", err)
	}

	// 4. Disable primary subscription. The observed client export remains a
	// normal PASS config with no filtered node or subscription fallback.
	_, err = db.ExecContext(ctx, `UPDATE subscriptions SET enabled = 0 WHERE id = 'sub-client-1';`)
	if err != nil {
		t.Fatalf("failed to disable primary subscription: %v", err)
	}

	recDisabled := doRequest(router, http.MethodGet, basePath, "", "")
	if recDisabled.Code != http.StatusOK {
		t.Fatalf("expected 200 OK when primary subscription is disabled, got %d body: %s", recDisabled.Code, recDisabled.Body.String())
	}
	if !strings.Contains(recDisabled.Body.String(), "proxies: []") || !strings.Contains(recDisabled.Body.String(), "- empty-fallback: PASS") || !strings.Contains(recDisabled.Body.String(), "- PASS") {
		t.Errorf("expected disabled subscription to return normal empty PASS config, got: %s", recDisabled.Body.String())
	}
	if strings.Contains(recDisabled.Body.String(), fixtureNodeName) || strings.Contains(recDisabled.Body.String(), "主订阅兜底") {
		t.Errorf("disabled subscription response must not contain filtered node %q or fallback content: %s", fixtureNodeName, recDisabled.Body.String())
	}
}

func TestLiveSubscriptionClientEndpoint_TargetAdaptation_ExclusionsAndErrors(t *testing.T) {
	router, db, _, _ := setupLiveSubTestRouter(t)
	ctx := context.Background()
	now := time.Now().UTC()

	// Seed client link for Surge
	link, rawToken := seedFullLiveSubscriptionData(t, db, domain.TargetSurge)
	basePath := "/subscribe/v1/" + link.ID

	// Insert VLESS node (unsupported on Surge)
	vlessID := "node_client_vless_unsupported"
	_, err := db.ExecContext(ctx, `
		INSERT INTO nodes (logical_id, protocol, display_name, server, port, config_json, active, created_at, updated_at, connection_revision)
		VALUES (?, 'vless', 'Client VLESS Node', '2.2.2.2', 443, '{"uuid":"01944aa0-0000-7000-8000-000000000001"}', 1, ?, ?, 1);
	`, vlessID, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatalf("failed to insert VLESS node: %v", err)
	}
	_, _ = db.ExecContext(ctx, `
		INSERT INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id)
		VALUES (?, 'sub-client-1', 'fetch-client-1');
	`, vlessID)
	sqlitetest.AdoptSourceFixture(t, db, "sub-client-1", "fetch-client-1")

	// 1. Live export should succeed, deliver SS node, exclude VLESS node, and set X-Export-Excluded-Count: 1
	recSurge := doRequest(router, http.MethodGet, basePath+"?token="+rawToken, "", "")
	if recSurge.Code != http.StatusOK {
		t.Fatalf("expected 200 for Surge live link with mixed inventory, got %d: %s", recSurge.Code, recSurge.Body.String())
	}
	if excl := recSurge.Header().Get("X-Export-Excluded-Count"); excl != "1" {
		t.Errorf("expected X-Export-Excluded-Count: 1, got %q", excl)
	}
	if manifestHeader := recSurge.Header().Get("X-Export-Manifest"); manifestHeader == "" {
		t.Fatal("expected X-Export-Manifest header on live export")
	} else {
		rawManifest, decErr := base64.RawURLEncoding.DecodeString(manifestHeader)
		if decErr != nil {
			t.Fatalf("decode live manifest header: %v", decErr)
		}
		var carrier struct {
			Target        string `json:"target"`
			IncludedCount int    `json:"included_count"`
			ExcludedCount int    `json:"excluded_count"`
			Excluded      []struct {
				NodeID string `json:"node_id"`
				Code   string `json:"code"`
				Reason string `json:"reason"`
			} `json:"excluded"`
		}
		if err := json.Unmarshal(rawManifest, &carrier); err != nil {
			t.Fatalf("unmarshal live manifest header: %v", err)
		}
		if carrier.Target != "surge" || carrier.ExcludedCount != 1 || len(carrier.Excluded) != 1 || carrier.Excluded[0].NodeID != vlessID {
			t.Fatalf("unexpected live manifest carrier: %+v", carrier)
		}
		if strings.Contains(manifestHeader, rawToken) {
			t.Fatal("live manifest header leaked export token")
		}
	}
	surgeBody := recSurge.Body.String()
	if !strings.Contains(surgeBody, "Admin Test Node = ss,") {
		t.Errorf("expected live SS node in surge output: %s", surgeBody)
	}
	if strings.Contains(surgeBody, "Client VLESS Node") {
		t.Errorf("expected VLESS node to be excluded from surge output: %s", surgeBody)
	}
	etag := recSurge.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag in surge live response")
	}

	// 2. 304 response on live endpoint should report X-Export-Excluded-Count: 1
	req304 := httptest.NewRequest(http.MethodGet, basePath+"?token="+rawToken, nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	router.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec304.Code)
	}
	if excl := rec304.Header().Get("X-Export-Excluded-Count"); excl != "1" {
		t.Errorf("expected 304 X-Export-Excluded-Count: 1, got %q", excl)
	}

	// 3. All-excluded nonempty inventory: deactivate SS node, leaving only VLESS
	_, err = db.ExecContext(ctx, `UPDATE nodes SET active = 0 WHERE logical_id = 'node_0123456789abcdef';`)
	if err != nil {
		t.Fatalf("failed to deactivate SS node: %v", err)
	}

	recAllExcluded := doRequest(router, http.MethodGet, basePath+"?token="+rawToken, "", "")
	if recAllExcluded.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for all-excluded nodes on live link, got %d: %s", recAllExcluded.Code, recAllExcluded.Body.String())
	}
	if !strings.Contains(recAllExcluded.Body.String(), "no_compatible_nodes") {
		t.Fatalf("expected no_compatible_nodes in error response, got: %s", recAllExcluded.Body.String())
	}

	// 4. Active chain on non-Mihomo: restore SS node, add enabled proxy chain binding
	_, err = db.ExecContext(ctx, `UPDATE nodes SET active = 1 WHERE logical_id = 'node_0123456789abcdef';`)
	if err != nil {
		t.Fatalf("failed to reactivate SS node: %v", err)
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO proxy_chain_bindings (id, target_type, target_id, dialer_type, dialer_id, enabled, sort_order, revision, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
	`, "chain-client-test", "subscription", "sub-client-1", "node", "node_0123456789abcdef", 1, 0, 1, now.Format(time.RFC3339), now.Format(time.RFC3339))
	if err != nil {
		t.Fatalf("failed to insert chain binding: %v", err)
	}

	recChain := doRequest(router, http.MethodGet, basePath+"?token="+rawToken, "", "")
	if recChain.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for active chain on Surge live link, got %d: %s", recChain.Code, recChain.Body.String())
	}
	if !strings.Contains(recChain.Body.String(), "unsupported_target_capability") {
		t.Fatalf("expected unsupported_target_capability in error response, got: %s", recChain.Body.String())
	}
}
