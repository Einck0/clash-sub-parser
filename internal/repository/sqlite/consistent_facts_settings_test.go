package sqlite_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestConsistentFactsGlobalFilterAndPassSetting(t *testing.T) {
	for _, tc := range []struct {
		name       string
		spec       string
		pass       bool
		missing    bool
		wantFilter bool
		wantError  bool
	}{
		{name: "empty filter does not override disabled PASS", spec: `{"conditions":[]}`, pass: false},
		{name: "filter and disabled PASS", spec: `{"conditions":[{"field":"display_name","op":"contains","value":"HK"}]}`, pass: false, wantFilter: true},
		{name: "enabled PASS", spec: `{}`, pass: true},
		{name: "missing singleton uses default PASS", missing: true, pass: true},
		{name: "corrupt filter is not empty", spec: `{broken`, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, _ := setupTestDB(t)
			now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
			if _, err := db.ExecContext(ctx, `INSERT INTO configuration_revisions (id, content_digest, state, created_at) VALUES ('facts-settings', 'digest', 'active', ?);`, now.Format(time.RFC3339)); err != nil {
				t.Fatal(err)
			}
			if tc.missing {
				if _, err := db.ExecContext(ctx, `DELETE FROM global_node_filters WHERE id = 1`); err != nil {
					t.Fatal(err)
				}
			} else if _, err := db.ExecContext(ctx, `UPDATE global_node_filters SET filter_spec = ?, empty_fallback_pass = ? WHERE id = 1`, tc.spec, tc.pass); err != nil {
				t.Fatal(err)
			}
			loader := sqlite.NewConsistentFactsLoader(db)
			for _, target := range []domain.CompilerTarget{domain.TargetMihomo, domain.TargetSingBox} {
				facts, err := loader.LoadConsistentFacts(ctx, "facts-settings", target, now)
				if tc.wantError {
					if err == nil || facts != nil {
						t.Fatalf("corrupt settings returned usable facts for %s: %+v %v", target, facts, err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if facts.GlobalEmptyFallbackPass == nil || *facts.GlobalEmptyFallbackPass != tc.pass || (facts.GlobalFilter != nil) != tc.wantFilter {
					t.Fatalf("%s lost global setting: pass=%v filter=%+v", target, facts.GlobalEmptyFallbackPass, facts.GlobalFilter)
				}
				if tc.wantFilter && (len(facts.GlobalFilter.Conditions) != 1 || facts.GlobalFilter.Conditions[0].Value != "HK") {
					t.Fatalf("%s changed filter content: %+v", target, facts.GlobalFilter)
				}
			}
		})
	}
}
