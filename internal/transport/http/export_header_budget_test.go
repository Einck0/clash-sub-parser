package http_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strconv"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

// Measure the whole HTTP/1 response header envelope, including the status line,
// CRLF delimiters and headers added by net/http, not just X-Export-Manifest.
func assertExportHeaderBudget(t *testing.T, res *http.Response, excluded int) {
	t.Helper()
	block, err := httputil.DumpResponse(res, false)
	if err != nil {
		t.Fatal(err)
	}
	// Reserve another 512 bytes below a 4 KiB first proxy buffer. The response
	// includes a maximal accepted request ID and ordinary numeric userinfo.
	if len(block) > 3584 {
		t.Fatalf("aggregate export response headers exceed budget: %d bytes", len(block))
	}
	if res.Header.Get("Date") == "" {
		t.Fatal("header measurement omitted net/http transport overhead")
	}
	if got := res.Header.Get("X-Export-Excluded-Count"); got != strconv.Itoa(excluded) {
		t.Fatalf("excluded count = %q, want %d", got, excluded)
	}
	header := res.Header.Get("X-Export-Manifest")
	if header == "" || len(header) > 2048 {
		t.Fatalf("unbounded export manifest: %d bytes", len(header))
	}
	payload, err := base64.RawURLEncoding.DecodeString(header)
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		IncludedCount int                           `json:"included_count"`
		ExcludedCount int                           `json:"excluded_count"`
		Truncated     bool                          `json:"truncated"`
		Excluded      []domain.ManifestExcludedNode `json:"excluded"`
	}
	if err := json.Unmarshal(payload, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.IncludedCount < 1 || manifest.ExcludedCount != excluded {
		t.Fatal("public manifest lost included or full excluded counts")
	}
	if excluded > 64 && (!manifest.Truncated || len(manifest.Excluded) == 0 || len(manifest.Excluded) >= excluded) {
		t.Fatal("large public manifest must retain a bounded sample and signal truncation")
	}
	if excluded == 0 && (manifest.Truncated || len(manifest.Excluded) != 0) {
		t.Fatal("compatible export incorrectly reports truncation or exclusions")
	}
	for _, forbidden := range []string{"display_name", "header-private-name", "excluded-", "01944aa0-0000-7000-8000-000000000001"} {
		if strings.Contains(string(payload), forbidden) {
			t.Fatalf("public header leaked management or credential metadata: %s", forbidden)
		}
	}
}

func TestExportResponseHeaderEnvelopeWithManyExclusions(t *testing.T) {
	ctx := context.Background()
	db := newCleanSQLiteDB(t)
	_, compatibleID := seedSamplePolicyData(t, db)
	router, svc := setupPublicationTestRouter(t, db,
		publication.WithConsistentFactsLoader(sqlite.NewConsistentFactsLoader(db)),
		publication.WithSubscriptionLinkRepository(sqlite.NewSubscriptionLinkRepository(db)),
	)
	// All four numeric fields at uint64 width, larger than ordinary usage data.
	userinfo := "upload=18446744073709551615; download=18446744073709551615; total=18446744073709551615; expire=18446744073709551615"
	if _, err := db.Exec(`UPDATE subscriptions SET is_primary = 1, userinfo = ?;`, userinfo); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	client := server.Client()
	client.Timeout = 10 * time.Second
	fetch := func(t *testing.T, method, path, token, etag string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Request-ID", strings.Repeat("r", 128))
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, readErr := io.ReadAll(res.Body)
		res.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		return res, body
	}

	baseline, baselineBody := fetch(t, http.MethodGet, "/surge", testAdminToken, "")
	if baseline.StatusCode != http.StatusOK || len(baselineBody) == 0 {
		t.Fatalf("baseline compatible Surge export failed: %d", baseline.StatusCode)
	}
	const excludedCount = 256
	nodes := make([]domain.Node, 0, excludedCount)
	nodeIDs := make([]string, 0, excludedCount)
	for i := 0; i < excludedCount; i++ {
		host := fmt.Sprintf("excluded-%d.example.test", i)
		id := domain.ComputeNodeLogicalID(domain.ProtocolVLESS, host, 443, nil)
		nodes = append(nodes, domain.Node{
			LogicalID: id, Protocol: domain.ProtocolVLESS, DisplayName: fmt.Sprintf("header-private-name-%d", i),
			Server: host, Port: 443, Active: true, UpdatedAt: domain.NowUTC(),
			Credentials: domain.InboundProtocolCredential{UUID: "01944aa0-0000-7000-8000-000000000001"},
		})
		nodeIDs = append(nodeIDs, id)
	}
	if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, nodes); err != nil {
		t.Fatal(err)
	}
	attachTestNodeToEnabledSub(t, db, nodeIDs...)
	link, err := svc.CreateSubscriptionLink(ctx, publication.CreateSubscriptionLinkCommand{
		Label: "Header budget", Target: domain.TargetSurge, ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetSurge})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Manifest.Excluded) != excludedCount {
		t.Fatal("management preview lost full exclusion details")
	}
	frozen, err := svc.Publish(ctx, publication.PublishCommand{
		Target: domain.TargetSurge, SnapshotID: preview.SnapshotID,
		ActorKind: domain.ActorKindAdmin, RequestID: "header-budget",
	})
	if err != nil {
		t.Fatal(err)
	}
	if frozen.Publication.Manifest == nil || len(frozen.Publication.Manifest.Excluded) != excludedCount {
		t.Fatal("frozen management manifest lost full exclusion details")
	}
	manifestBefore, err := json.Marshal(frozen.Publication.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	paths := []struct {
		name, path, token string
		conditional       bool
	}{
		{"direct", "/surge", testAdminToken, true},
		{"direct-generic", "/sub/surge", testAdminToken, true},
		{"live", "/subscribe/v1/" + link.ID, link.Token, true},
		{"frozen", "/publish/v1/" + frozen.Publication.ID, frozen.RawToken, false},
		{"frozen-short", "/p/" + frozen.Publication.ID, frozen.RawToken, false},
	}
	for _, route := range paths {
		t.Run(route.name, func(t *testing.T) {
			get, body := fetch(t, http.MethodGet, route.path, route.token, "")
			if get.StatusCode != http.StatusOK {
				t.Fatalf("GET export failed: %d", get.StatusCode)
			}
			assertExportHeaderBudget(t, get, excludedCount)
			if !bytes.Equal(body, baselineBody) || get.Header.Get("ETag") != baseline.Header.Get("ETag") {
				t.Fatal("excluded-node diagnostics changed the exported representation or ETag")
			}
			if strings.HasPrefix(route.name, "direct") && get.Header.Get("Subscription-Userinfo") != userinfo {
				t.Fatal("direct export changed primary userinfo")
			}
			head, headBody := fetch(t, http.MethodHead, route.path, route.token, "")
			if head.StatusCode != http.StatusOK || len(headBody) != 0 {
				t.Fatalf("HEAD export failed or returned a body: status=%d, bytes=%d", head.StatusCode, len(headBody))
			}
			assertExportHeaderBudget(t, head, excludedCount)
			for _, key := range []string{"ETag", "Content-Type", "X-Content-Digest", "X-Snapshot-Digest", "X-Export-Manifest", "Subscription-Userinfo"} {
				if head.Header.Get(key) != get.Header.Get(key) {
					t.Fatalf("HEAD/GET disagree on %s", key)
				}
			}
			if route.conditional {
				for _, method := range []string{http.MethodGet, http.MethodHead} {
					notModified, body := fetch(t, method, route.path, route.token, get.Header.Get("ETag"))
					if notModified.StatusCode != http.StatusNotModified || len(body) != 0 {
						t.Fatalf("conditional %s failed: status=%d, bytes=%d", method, notModified.StatusCode, len(body))
					}
					assertExportHeaderBudget(t, notModified, excludedCount)
				}
			}
		})
	}
	for _, adjacent := range []struct {
		path     string
		excluded int
	}{{"/mihomo", 0}, {"/singbox", 0}, {"/qx", excludedCount}} {
		res, body := fetch(t, http.MethodGet, adjacent.path, testAdminToken, "")
		if res.StatusCode != http.StatusOK || len(body) == 0 {
			t.Fatalf("adjacent export %s failed: %d", adjacent.path, res.StatusCode)
		}
		assertExportHeaderBudget(t, res, adjacent.excluded)
	}
	rawReq, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/publications/preview?format=raw", strings.NewReader(`{"target":"surge"}`))
	if err != nil {
		t.Fatal(err)
	}
	rawReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	rawReq.Header.Set("Content-Type", "application/json")
	rawReq.Header.Set("X-Request-ID", strings.Repeat("r", 128))
	raw, err := client.Do(rawReq)
	if err != nil {
		t.Fatal(err)
	}
	rawBody, readErr := io.ReadAll(raw.Body)
	raw.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if raw.StatusCode != http.StatusOK || !bytes.Equal(rawBody, baselineBody) {
		t.Fatalf("raw preview changed representation or failed: %d", raw.StatusCode)
	}
	assertExportHeaderBudget(t, raw, excludedCount)

	stored, err := sqlite.NewPublicationRepository(db).GetByID(ctx, frozen.Publication.ID)
	if err != nil {
		t.Fatal(err)
	}
	manifestAfter, err := json.Marshal(stored.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(manifestBefore, manifestAfter) {
		t.Fatal("serving bounded headers changed persisted management diagnostics")
	}

	// A header-size fix must not make an unusable live export succeed or make
	// an immutable publication depend on today's inventory.
	if _, err := db.Exec(`UPDATE nodes SET active = 0 WHERE logical_id = ?;`, compatibleID); err != nil {
		t.Fatal(err)
	}
	failed, _ := fetch(t, http.MethodGet, "/surge", testAdminToken, "")
	if failed.StatusCode != http.StatusUnprocessableEntity || failed.Header.Get("X-Export-Manifest") != "" {
		t.Fatalf("all-excluded live export did not fail closed: %d", failed.StatusCode)
	}
	stillFrozen, body := fetch(t, http.MethodGet, "/publish/v1/"+frozen.Publication.ID, frozen.RawToken, "")
	if stillFrozen.StatusCode != http.StatusOK || !bytes.Equal(body, baselineBody) || stillFrozen.Header.Get("ETag") != baseline.Header.Get("ETag") {
		t.Fatal("frozen export changed after live inventory became incompatible")
	}
	assertExportHeaderBudget(t, stillFrozen, excludedCount)
}
