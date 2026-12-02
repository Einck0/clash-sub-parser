package http

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestPublicManifestHeaderOmitsManagementDisplayNames(t *testing.T) {
	manifest := &domain.PublicationManifest{
		Target: domain.TargetMihomo, NodeCount: 1, ExcludedCount: 1,
		Excluded: []domain.ManifestExcludedNode{{
			NodeID: "node_0123456789abcdef", DisplayName: "management-only-name",
			Code: "unsupported_target_capability", Reason: "unsupported transport",
		}},
	}
	rec := httptest.NewRecorder()
	setSafeManifestHeaders(rec, manifest)
	header := rec.Header().Get("X-Export-Manifest")
	if header == "" || len(header) > 2048 {
		t.Fatalf("missing or unbounded public manifest header: %d bytes", len(header))
	}
	payload, err := base64.RawURLEncoding.DecodeString(header)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Target        domain.CompilerTarget         `json:"target"`
		IncludedCount int                           `json:"included_count"`
		ExcludedCount int                           `json:"excluded_count"`
		Excluded      []domain.ManifestExcludedNode `json:"excluded"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Target != domain.TargetMihomo || decoded.IncludedCount != 1 || decoded.ExcludedCount != 1 || len(decoded.Excluded) != 1 || decoded.Excluded[0].NodeID != manifest.Excluded[0].NodeID || decoded.Excluded[0].Code != manifest.Excluded[0].Code {
		t.Fatalf("public identity or counts changed: %s", payload)
	}
	if strings.Contains(string(payload), "display_name") || strings.Contains(string(payload), "management-only-name") {
		t.Fatalf("management-only metadata reached public header: %s", payload)
	}
	if manifest.Excluded[0].DisplayName != "management-only-name" {
		t.Fatal("public header filtering mutated the frozen management manifest")
	}
}

func TestPublicManifestHeaderBoundsExclusionDetails(t *testing.T) {
	for _, count := range []int{1, 64, 4096} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			manifest := &domain.PublicationManifest{
				Target: domain.TargetSurge, NodeCount: 7, ExcludedCount: count,
			}
			for i := 0; i < count; i++ {
				manifest.Excluded = append(manifest.Excluded, domain.ManifestExcludedNode{
					NodeID:      fmt.Sprintf("node_%064x", i),
					DisplayName: "header-private-display",
					Code:        "unsupported_target_capability",
					Reason:      "password=header-private-secret; " + strings.Repeat("不支持<&>", 120),
				})
			}
			before, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			setSafeManifestHeaders(rec, manifest)
			header := rec.Header().Get("X-Export-Manifest")
			if header == "" || len(header) > 2048 {
				t.Fatalf("public manifest exceeds its share of the response budget: %d bytes", len(header))
			}
			payload, err := base64.RawURLEncoding.DecodeString(header)
			if err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Target        domain.CompilerTarget         `json:"target"`
				IncludedCount int                           `json:"included_count"`
				ExcludedCount int                           `json:"excluded_count"`
				Truncated     bool                          `json:"truncated"`
				Excluded      []domain.ManifestExcludedNode `json:"excluded"`
			}
			if err := json.Unmarshal(payload, &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.Target != manifest.Target || decoded.IncludedCount != 7 || decoded.ExcludedCount != count || !decoded.Truncated {
				t.Fatal("bounded public details lost target, full counts or truncation signal")
			}
			if count > 1 && len(decoded.Excluded) >= count {
				t.Fatal("large exclusion set was not reduced")
			}
			for _, forbidden := range []string{"display_name", "header-private-display", "header-private-secret"} {
				if strings.Contains(string(payload), forbidden) {
					t.Fatalf("public manifest leaked %s", forbidden)
				}
			}
			after, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("public header truncation changed the full management manifest")
			}
		})
	}
}
