package sqlite_test

import (
	"context"
	"database/sql"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

const publicRiskMigrationName = "000041_ip_risk_public_provider.sql"

const publicRiskProviderInsert = `INSERT INTO ip_risk_provider_settings (
 provider,schema_version,enabled,secret_reference,max_concurrency,requests_per_minute,
 daily_request_budget,per_request_timeout_ms,max_response_bytes,created_at,updated_at
) VALUES(?,?,?,?,?,?,?,?,?,?,?)`

func TestPublicRiskProviderMigrationPreservesLegacyDependents(t *testing.T) {
	ctx := context.Background()
	db := seedPublicRiskSchema40(t)
	before := publicRiskDataSnapshot(t, db)
	childSchema := publicRiskQueryRows(t, db, `SELECT type,name,tbl_name,sql FROM sqlite_schema
 WHERE name NOT LIKE 'sqlite_%' AND tbl_name<>'ip_risk_provider_settings' ORDER BY type,name`)
	columns := publicRiskQueryRows(t, db, `PRAGMA table_info(ip_risk_provider_settings)`)
	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 41); err != nil {
		t.Fatalf("upgrade nonempty schema 40: %v", err)
	}
	assertPublicRiskData(t, db, before)
	if got := publicRiskQueryRows(t, db, `SELECT type,name,tbl_name,sql FROM sqlite_schema
 WHERE name NOT LIKE 'sqlite_%' AND tbl_name<>'ip_risk_provider_settings' ORDER BY type,name`); !reflect.DeepEqual(got, childSchema) {
		t.Fatal("provider migration changed child tables, triggers or indexes")
	}
	if got := publicRiskQueryRows(t, db, `PRAGMA table_info(ip_risk_provider_settings)`); !reflect.DeepEqual(got, columns) {
		t.Fatal("provider migration changed columns, defaults or primary key")
	}
	if got := publicRiskQueryRows(t, db, `SELECT name FROM pragma_index_info('idx_ip_risk_provider_settings_enabled') ORDER BY seqno`); !reflect.DeepEqual(got, [][]any{{"enabled"}, {"provider"}, {"schema_version"}}) {
		t.Fatalf("provider enabled index lost: %v", got)
	}
	assertPublicRiskSchemaState(t, db, 41)
	assertPublicRiskGuards(t, db)
	if err := sqlite.CheckSubscriptionStorageReady(ctx, db); err != nil {
		t.Fatalf("upgraded storage readiness: %v", err)
	}
	if err := runner.RunUpTo(ctx, 41); err != nil {
		t.Fatalf("idempotent migration rerun: %v", err)
	}
	assertPublicRiskData(t, db, before)
	if _, err := db.ExecContext(ctx, publicRiskProviderInsert, "scamalytics", "public-v1", 1, "", 1, 1, 1, 100, 100, "created", "updated"); err != nil {
		t.Fatalf("insert public provider after legacy upgrade: %v", err)
	}
	// The empty-reference provider is also a real parent for every dependent
	// table, not just a settings exception that cannot store usable evidence.
	for _, query := range []string{
		`INSERT INTO ip_risk_observations(id,node_logical_id,exit_identity_digest,provider,provider_schema_version,
 observed_at,expires_at,status,network_class,evidence_digest,probe_observation_id)
 SELECT 'public-risk',node_logical_id,exit_identity_digest,'scamalytics','public-v1',observed_at,expires_at,
 status,network_class,evidence_digest,probe_observation_id FROM ip_risk_observations WHERE id='risk-linked'`,
		`INSERT INTO risk_policy_providers(revision_id,provider,schema_version,position)
 VALUES('legacy-risk-policy','scamalytics','public-v1',2)`,
		`INSERT INTO ip_risk_request_counters(provider,schema_version,minute_window,minute_used,day_window,day_used)
 VALUES('scamalytics','public-v1',1,0,1,0)`,
		`INSERT INTO ip_risk_request_leases(id,provider,schema_version,expires_at_ms)
 VALUES('public-lease','scamalytics','public-v1',999999)`,
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatalf("public provider dependency insertion: %v", err)
		}
	}
	assertPublicRiskSchemaState(t, db, 41)
}

func TestPublicRiskProviderMigrationAllowsOnlyExactPublicEmptyReference(t *testing.T) {
	ctx := context.Background()
	db, _ := setupEmptyTestDB(t)
	if err := sqlite.NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 41); err != nil {
		t.Fatalf("fresh install through schema 41: %v", err)
	}
	valid := []any{"scamalytics", "public-v1", 1, "", 3, 13, 127, 1700, 4321, "2026-12-02T00:00:00Z", "2026-12-02T01:00:00Z"}
	if _, err := db.ExecContext(ctx, publicRiskProviderInsert, valid...); err != nil {
		t.Fatalf("public source must accept an empty reference: %v", err)
	}
	if _, err := db.ExecContext(ctx, publicRiskProviderInsert, valid...); err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed") {
		t.Fatalf("composite provider primary key must remain enforced: %v", err)
	}
	var reference string
	if err := db.QueryRowContext(ctx, `SELECT secret_reference FROM ip_risk_provider_settings WHERE provider='scamalytics' AND schema_version='public-v1'`).Scan(&reference); err != nil || reference != "" {
		t.Fatalf("public source reference=%q err=%v", reference, err)
	}
	// Use an empty table for rejection cases, so the primary key cannot mask a
	// regression allowing plaintext, whitespace or NULL for the exact public pair.
	if _, err := db.ExecContext(ctx, `DELETE FROM ip_risk_provider_settings WHERE provider='scamalytics' AND schema_version='public-v1'`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		column int
		value  any
	}{
		{"other provider", 0, "other"},
		{"other version", 1, "public-v2"},
		{"legacy version", 1, "v1"},
		{"provider case", 0, "Scamalytics"},
		{"version case", 1, "PUBLIC-V1"},
		{"whitespace reference", 3, " "},
		{"plaintext reference", 3, "plaintext"},
		{"null reference", 3, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]any(nil), valid...)
			args[tc.column] = tc.value
			if _, err := db.ExecContext(ctx, publicRiskProviderInsert, args...); err == nil || (!strings.Contains(err.Error(), "CHECK constraint failed") && !strings.Contains(err.Error(), "NOT NULL constraint failed")) {
				t.Fatalf("expected credential constraint rejection: %v", err)
			}
		})
	}
	for _, tc := range []struct{ version, reference string }{
		{"secret-v1", "secret://fixture"},
		{"vault-v1", "vault://fixture"},
	} {
		args := append([]any(nil), valid...)
		args[0], args[1], args[3] = "credential-fixture", tc.version, tc.reference
		if _, err := db.ExecContext(ctx, publicRiskProviderInsert, args...); err != nil {
			t.Fatalf("existing credential reference %q rejected: %v", tc.reference, err)
		}
	}
	assertPublicRiskSchemaState(t, db, 41)
}

func TestPublicRiskProviderMigrationRollbackAndRetry(t *testing.T) {
	ctx := context.Background()
	original, err := fs.ReadFile(migrations.FS, publicRiskMigrationName)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{
		"DROP TABLE ip_risk_provider_settings;",                   // snapshot created, original still present
		"CREATE TABLE ip_risk_provider_settings (",                // parent dropped
		"INSERT INTO ip_risk_provider_settings (",                 // empty replacement created
		"DROP TABLE temp.ip_risk_provider_settings_snapshot_v41;", // exact data restored
		"CREATE INDEX idx_ip_risk_provider_settings_enabled",      // temporary snapshot removed
	} {
		t.Run(marker, func(t *testing.T) {
			db := seedPublicRiskSchema40(t) // An independent committed baseline per interruption.
			data := publicRiskDataSnapshot(t, db)
			schema := publicRiskQueryRows(t, db, `SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name`)
			if strings.Count(string(original), marker) != 1 {
				t.Fatal("migration interruption point missing or ambiguous")
			}
			interrupted := strings.Replace(string(original), marker, "SELECT * FROM public_risk_migration_interruption;\n"+marker, 1)
			faultFS := fstest.MapFS{publicRiskMigrationName: &fstest.MapFile{Data: []byte(interrupted)}}
			if err := sqlite.NewMigrationRunner(db, faultFS).Run(ctx); err == nil || !strings.Contains(err.Error(), "public_risk_migration_interruption") {
				t.Fatalf("expected injected failure at %s: %v", marker, err)
			}
			assertPublicRiskData(t, db, data)
			if got := publicRiskQueryRows(t, db, `SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name`); !reflect.DeepEqual(got, schema) {
				t.Fatal("failed migration did not restore exact schema")
			}
			assertPublicRiskSchemaState(t, db, 40)
			assertPublicRiskGuards(t, db)
			args := []any{"scamalytics", "public-v1", 1, "", 1, 1, 1, 100, 100, "created", "updated"}
			if _, err := db.ExecContext(ctx, publicRiskProviderInsert, args...); err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
				t.Fatalf("failed migration did not restore original credential CHECK: %v", err)
			}
			if err := sqlite.NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 41); err != nil {
				t.Fatalf("retry after rollback: %v", err)
			}
			assertPublicRiskData(t, db, data)
			assertPublicRiskSchemaState(t, db, 41)
			assertPublicRiskGuards(t, db)
		})
	}
}

func TestPublicRiskProviderMigrationCommitRejectsOrphan(t *testing.T) {
	ctx := context.Background()
	db := seedPublicRiskSchema40(t)
	data := publicRiskDataSnapshot(t, db)
	schema := publicRiskQueryRows(t, db, `SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name`)
	original, err := fs.ReadFile(migrations.FS, publicRiskMigrationName)
	if err != nil {
		t.Fatal(err)
	}
	// This statement succeeds with deferred checking, but the real runner must
	// fail COMMIT. A migration that disables checking would incorrectly succeed.
	badSQL := string(original) + `
INSERT INTO ip_risk_request_leases(id,provider,schema_version,expires_at_ms)
VALUES('orphan-at-commit','missing-provider','v1',999999);
`
	faultFS := fstest.MapFS{publicRiskMigrationName: &fstest.MapFile{Data: []byte(badSQL)}}
	if err := sqlite.NewMigrationRunner(db, faultFS).Run(ctx); err == nil || !strings.Contains(err.Error(), "failed to commit transaction") || !strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
		t.Fatalf("expected deferred FK failure specifically at COMMIT: %v", err)
	}
	assertPublicRiskData(t, db, data)
	if got := publicRiskQueryRows(t, db, `SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name`); !reflect.DeepEqual(got, schema) {
		t.Fatal("failed commit did not restore schema")
	}
	assertPublicRiskSchemaState(t, db, 40)
	assertPublicRiskGuards(t, db)
	if err := sqlite.NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 41); err != nil {
		t.Fatalf("retry after failed COMMIT: %v", err)
	}
	assertPublicRiskData(t, db, data)
	assertPublicRiskSchemaState(t, db, 41)
}

func seedPublicRiskSchema40(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	// Reuse the existing legacy fixture, including its immutable risk observation
	// with a non-null probe link, then upgrade through the real migrations to 40.
	db, _, _, _ := seedProbeItemsLegacyEvidence(t)
	if err := sqlite.NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 40); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, publicRiskProviderInsert, "scamalytics", "v1", 1, "vault://legacy-fixture", 3, 13, 127, 1700, 4321, "2026-12-02T00:00:00.123456789Z", "2026-12-02T01:00:00.987654321Z"); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`UPDATE ip_risk_provider_settings SET rowid=57 WHERE provider='scamalytics' AND schema_version='v1'`,
		`INSERT INTO ip_risk_observations(id,node_logical_id,exit_identity_digest,provider,provider_schema_version,
 observed_at,expires_at,status,score,confidence,network_class,anonymizer_traits,evidence_digest,redacted_summary,probe_observation_id)
 SELECT 'legacy-scamalytics',node_logical_id,exit_identity_digest,'scamalytics','v1',observed_at,expires_at,
 'available',37,82,'datacenter','["hosting"]',evidence_digest,'legacy synthetic summary',probe_observation_id
 FROM ip_risk_observations WHERE id='risk-linked'`,
		`INSERT INTO risk_policy_revisions(id,fusion_mode,max_observation_age_seconds,minimum_confidence,
 unknown_action,conflict_action,review_action,active,created_at)
 VALUES('legacy-risk-policy','highest_risk',86400,25,'review','block','review',1,'2026-12-02T00:00:00Z')`,
		`INSERT INTO risk_policy_providers(revision_id,provider,schema_version,position)
 VALUES('legacy-risk-policy','synthetic','v1',0),('legacy-risk-policy','scamalytics','v1',1)`,
		`INSERT INTO ip_risk_request_counters(provider,schema_version,minute_window,minute_used,day_window,day_used)
 VALUES('synthetic','v1',123,7,44,93),('scamalytics','v1',456,11,55,117)`,
		`INSERT INTO ip_risk_request_leases(id,provider,schema_version,expires_at_ms)
 VALUES('legacy-synthetic-lease','synthetic','v1',123456789),('legacy-scamalytics-lease','scamalytics','v1',987654321)`,
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatalf("seed schema-40 dependents: %v", err)
		}
	}
	assertPublicRiskSchemaState(t, db, 40)
	return db
}

func publicRiskDataSnapshot(t *testing.T, db *sql.DB) map[string][][]any {
	t.Helper()
	data := make(map[string][][]any)
	for _, table := range []string{"ip_risk_provider_settings", "ip_risk_observations", "risk_policy_providers", "risk_policy_revisions", "ip_risk_request_counters", "ip_risk_request_leases", "nodes", "probe_observations"} {
		data[table] = publicRiskQueryRows(t, db, "SELECT rowid,* FROM "+table+" ORDER BY rowid")
		if len(data[table]) == 0 {
			t.Fatalf("nonempty regression fixture missing %s", table)
		}
	}
	return data
}

func assertPublicRiskData(t *testing.T, db *sql.DB, want map[string][][]any) {
	t.Helper()
	for table, got := range publicRiskDataSnapshot(t, db) {
		if !reflect.DeepEqual(got, want[table]) {
			t.Fatalf("migration changed legacy rows in %s", table)
		}
	}
}

func publicRiskQueryRows(t *testing.T, db *sql.DB, query string) [][]any {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var result [][]any
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		result = append(result, values)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func assertPublicRiskSchemaState(t *testing.T, db *sql.DB, version int) {
	t.Helper()
	ctx := context.Background()
	if got, err := sqlite.NewMigrationRunner(db, migrations.FS).LatestVersion(ctx); err != nil || got != version {
		t.Fatalf("schema version=%d want=%d err=%v", got, version, err)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`PRAGMA foreign_keys`, 1}, {`PRAGMA defer_foreign_keys`, 0},
		{`SELECT COUNT(*) FROM pragma_foreign_key_check`, 0},
		{`SELECT COUNT(*) FROM sqlite_temp_schema WHERE name='ip_risk_provider_settings_snapshot_v41'`, 0},
		{`SELECT COUNT(*) FROM sqlite_schema WHERE name='ip_risk_provider_settings_snapshot_v41'`, 0},
	} {
		var got int
		if err := db.QueryRowContext(ctx, tc.query).Scan(&got); err != nil || got != tc.want {
			t.Fatalf("%s: got=%d want=%d err=%v", tc.query, got, tc.want, err)
		}
	}
}

func assertPublicRiskGuards(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	assertProbeMigrationRiskEvidence(t, db) // Existing real append-only and link guards.
	for _, query := range []string{
		`UPDATE ip_risk_provider_settings SET provider='renamed-provider' WHERE provider='scamalytics' AND schema_version='v1'`,
		`DELETE FROM ip_risk_provider_settings WHERE provider='scamalytics' AND schema_version='v1'`,
		`INSERT INTO ip_risk_observations(id,node_logical_id,exit_identity_digest,provider,provider_schema_version,
 observed_at,expires_at,status,network_class,evidence_digest)
 VALUES('orphan-risk','risk-item-node','synthetic','missing-provider','v1','observed','expires','unknown','unknown','synthetic')`,
		`INSERT INTO risk_policy_providers(revision_id,provider,schema_version,position)
 VALUES('legacy-risk-policy','missing-provider','v1',2)`,
		`INSERT INTO ip_risk_request_counters(provider,schema_version,minute_window,minute_used,day_window,day_used)
 VALUES('missing-provider','v1',1,0,1,0)`,
		`INSERT INTO ip_risk_request_leases(id,provider,schema_version,expires_at_ms)
 VALUES('orphan-lease','missing-provider','v1',1)`,
	} {
		if _, err := db.ExecContext(ctx, query); err == nil || !strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
			t.Fatalf("expected intact provider FK for %s: %v", query, err)
		}
	}
}
