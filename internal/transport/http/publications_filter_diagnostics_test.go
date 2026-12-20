package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

// These endpoints inspect live facts. Activation instead requires a successful
// frozen preview and never recomputes these reads.
func publicationFilterRequest(t *testing.T, router http.Handler, endpoint, target string) *httptest.ResponseRecorder {
	t.Helper()
	var bodyJSON string
	if endpoint == "/api/v1/publications" {
		prevReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(fmt.Sprintf(`{"target":%q}`, target)))
		prevReq.Header.Set("Authorization", "Bearer "+testAdminToken)
		prevReq.Header.Set("Content-Type", "application/json")
		prevRec := httptest.NewRecorder()
		router.ServeHTTP(prevRec, prevReq)
		var prevResp struct {
			Data struct {
				SnapshotID string `json:"snapshot_id"`
			} `json:"data"`
		}
		if prevRec.Code != http.StatusOK {
			t.Fatalf("activation prerequisite preview: %d %s", prevRec.Code, prevRec.Body.String())
		}
		if err := json.Unmarshal(prevRec.Body.Bytes(), &prevResp); err != nil {
			t.Fatal(err)
		}
		if prevResp.Data.SnapshotID == "" {
			t.Fatal("activation prerequisite has no frozen snapshot")
		}
		bodyJSON = fmt.Sprintf(`{"target":%q,"snapshot_id":%q}`, target, prevResp.Data.SnapshotID)
	} else {
		bodyJSON = fmt.Sprintf(`{"target":%q}`, target)
	}
	req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(bodyJSON))
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func assertNoDraftActivation(t *testing.T, router http.Handler, target string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target":%q}`, target)))
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "snapshot_required") {
		t.Fatalf("activation without explicit preview snapshot was not rejected: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPublicationFilterDiagnosticsOverHTTP(t *testing.T) {
	for _, target := range []string{"mihomo", "singbox", "surge", "qx"} {
		for _, withRoute := range []bool{false, true} {
			name := target + "/without_route"
			if withRoute {
				name = target + "/with_route"
			}
			t.Run(name, func(t *testing.T) {
				db := newCleanSQLiteDB(t)
				seedSamplePolicyData(t, db)
				if _, err := db.Exec("UPDATE node_groups SET inherit_global_filter = 1"); err != nil {
					t.Fatal(err)
				}
				if !withRoute {
					if _, err := db.Exec("DELETE FROM policy_rules"); err != nil {
						t.Fatal(err)
					}
				}
				filterRepo := sqlite.NewNodeFilterRepository(db)
				router, _ := setupPublicationTestRouter(t, db, publication.WithNodeFilterRepository(filterRepo))
				ctx := context.Background()

				// A configured condition eliminates the seeded node; both raw and JSON
				// previews reject admission before any draft can be activated.
				falseVal := false
				filter := &domain.GlobalNodeFilter{
					Spec: domain.NodeFilterSpec{Conditions: []domain.FilterCondition{{
						Field: domain.FilterFieldDisplayName, Op: domain.FilterOpContains, Value: "never-matches-tokyo",
					}}},
					EmptyFallbackPass: &falseVal,
				}
				if err := filterRepo.SetGlobalFilter(ctx, filter); err != nil {
					t.Fatal(err)
				}
				for _, endpoint := range []string{"/api/v1/publications/preview", "/api/v1/publications/preview?format=raw"} {
					rec := publicationFilterRequest(t, router, endpoint, target)
					if rec.Code != http.StatusConflict {
						t.Fatalf("%s: expected 409, got %d: %s", endpoint, rec.Code, rec.Body.String())
					}
					var body struct {
						Code        string `json:"code"`
						Diagnostics []struct {
							Code    string `json:"code"`
							Message string `json:"message"`
						} `json:"diagnostics"`
					}
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
						t.Fatal(err)
					}
					found := false
					for _, diagnostic := range body.Diagnostics {
						if diagnostic.Code == "filtered_nodes_empty" && diagnostic.Message != "" {
							found = true
						}
					}
					if body.Code != "publication_preflight_rejected" || !found {
						t.Fatalf("%s: missing filter diagnostic: %+v", endpoint, body)
					}
					if rec.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("%s: missing actionable message or no-store", endpoint)
					}
				}
				var auditCount int
				if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action='publication.preview' AND result='failure' AND actor_kind='admin'`).Scan(&auditCount); err != nil {
					t.Fatal(err)
				}
				if auditCount != 2 {
					t.Fatalf("expected one failure audit for each rejected preview, got %d", auditCount)
				}
				pre := publicationFilterRequest(t, router, "/api/v1/publications/preflight", target)
				var result struct {
					Data struct {
						Allowed     bool `json:"allowed"`
						Diagnostics []struct {
							Code string `json:"code"`
						} `json:"diagnostics"`
					} `json:"data"`
				}
				if err := json.Unmarshal(pre.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				found := false
				for _, diagnostic := range result.Data.Diagnostics {
					if diagnostic.Code == "filtered_nodes_empty" {
						found = true
					}
				}
				if pre.Code != http.StatusOK || result.Data.Allowed || !found {
					t.Fatalf("preflight expected filtered_nodes_empty: %d %+v", pre.Code, result)
				}
				assertNoDraftActivation(t, router, target)
				var count int
				if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM publications").Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != 0 {
					t.Fatalf("rejected publish created %d records", count)
				}

				var finalAuditCount int
				if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action='publication.preview' AND result='failure'`).Scan(&finalAuditCount); err != nil {
					t.Fatal(err)
				}
				if finalAuditCount != auditCount {
					t.Fatal("preflight or missing-snapshot activation created a preview rejection audit")
				}
				// Mihomo still requires an explicit route when the positive case no
				// longer has a user-group rule; this is saved policy, not fallback.
				if target == "mihomo" && !withRoute {
					var revisionID string
					if err := db.QueryRowContext(ctx, `SELECT id FROM configuration_revisions WHERE state='active'`).Scan(&revisionID); err != nil {
						t.Fatal(err)
					}
					policyRepo := sqlite.NewPolicyRepository(db)
					if err := policyRepo.CreatePolicyRule(ctx, &domain.PolicyRule{
						ID: "filter-direct-rule", RevisionID: revisionID, BuiltinTarget: "DIRECT", Expression: "MATCH", Position: 0, Enabled: true,
					}); err != nil {
						t.Fatal(err)
					}
				}
				// Empty conditions pass through the original node for every target.
				if err := filterRepo.SetGlobalFilter(ctx, &domain.GlobalNodeFilter{Spec: domain.NodeFilterSpec{}}); err != nil {
					t.Fatal(err)
				}
				positiveJSON := publicationFilterRequest(t, router, "/api/v1/publications/preview", target)
				if positiveJSON.Code != http.StatusOK || !strings.Contains(positiveJSON.Body.String(), "Tokyo-01") || positiveJSON.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("positive JSON preview did not preserve filtered node/no-store: %d %s", positiveJSON.Code, positiveJSON.Body.String())
				}
				positiveRaw := publicationFilterRequest(t, router, "/api/v1/publications/preview?format=raw", target)
				if positiveRaw.Code != http.StatusOK || !strings.Contains(positiveRaw.Body.String(), "Tokyo-01") || positiveRaw.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("positive raw preview did not preserve filtered node/no-store: %d %s", positiveRaw.Code, positiveRaw.Body.String())
				}
				positivePreflight := publicationFilterRequest(t, router, "/api/v1/publications/preflight", target)
				var preflight struct {
					Data struct {
						Allowed bool `json:"allowed"`
					} `json:"data"`
				}
				if err := json.Unmarshal(positivePreflight.Body.Bytes(), &preflight); err != nil {
					t.Fatal(err)
				}
				if positivePreflight.Code != http.StatusOK || !preflight.Data.Allowed {
					t.Fatalf("positive preflight was not allowed: %d %s", positivePreflight.Code, positivePreflight.Body.String())
				}
				var preview struct {
					Data struct {
						SnapshotID string `json:"snapshot_id"`
					} `json:"data"`
				}
				if err := json.Unmarshal(positiveJSON.Body.Bytes(), &preview); err != nil {
					t.Fatal(err)
				}
				if preview.Data.SnapshotID == "" {
					t.Fatal("positive preview did not return a snapshot ID")
				}
				publishReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications", strings.NewReader(fmt.Sprintf(`{"target":%q,"snapshot_id":%q}`, target, preview.Data.SnapshotID)))
				publishReq.Header.Set("Authorization", "Bearer "+testAdminToken)
				publishReq.Header.Set("Content-Type", "application/json")
				publishRec := httptest.NewRecorder()
				router.ServeHTTP(publishRec, publishReq)
				if publishRec.Code != http.StatusCreated {
					t.Fatalf("positive snapshot activation failed: %d %s", publishRec.Code, publishRec.Body.String())
				}

			})
		}
	}
}

func TestPublicationFilterReadFailureHTTPIsClosedAndRedacted(t *testing.T) {
	const secret = "fixture-db-password-never-return"
	for _, target := range []string{"mihomo", "singbox", "surge", "qx"} {
		t.Run(target, func(t *testing.T) {
			db := newCleanSQLiteDB(t)
			seedSamplePolicyData(t, db)
			router, _ := setupPublicationTestRouter(t, db)
			// Fail the actual loader's global-filter SQL read. The dangling view
			// makes SQLite's underlying error contain the synthetic secret.
			if _, err := db.Exec(`DROP TABLE global_node_filters; CREATE VIEW global_node_filters AS SELECT * FROM "fixture-db-password-never-return"`); err != nil {
				t.Fatal(err)
			}
			var filterSpec string
			var emptyPass bool
			if err := db.QueryRow(`SELECT filter_spec, empty_fallback_pass FROM global_node_filters WHERE id=1`).Scan(&filterSpec, &emptyPass); err == nil || !strings.Contains(err.Error(), secret) {
				t.Fatal("fixture did not inject the intended sensitive global-filter read failure")
			}
			for _, endpoint := range []string{"/api/v1/publications/preview", "/api/v1/publications/preview?format=raw", "/api/v1/publications/preflight"} {
				rec := publicationFilterRequest(t, router, endpoint, target)
				var body struct {
					Code        string            `json:"code"`
					Diagnostics []json.RawMessage `json:"diagnostics"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if rec.Code != http.StatusInternalServerError || body.Code != "internal_error" || len(body.Diagnostics) != 0 || strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), "Tokyo-01") {
					t.Fatalf("%s: unsafe failure: status=%d body=%s", endpoint, rec.Code, rec.Body.String())
				}
			}
			assertNoDraftActivation(t, router, target)
			var count int
			if err := db.QueryRow("SELECT COUNT(*) FROM publications").Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatalf("failed read created %d records", count)
			}
		})
	}
}
