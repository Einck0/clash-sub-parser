package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/migrations"
)

func setupTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(DefaultConfig(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewMigrationRunner(db, migrations.FS).Run(context.Background()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
func resetExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("fixture SQL: %v", err)
	}
}
func resetCount(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + quoteCompactionIdentifier(table)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Current sealed schema, exact effective credentials, explicit applied/attempt
// pointers and publication evidence (not the retired payload-pin schema).
func populateSampleData(t *testing.T, db *sql.DB) (string, string) {
	t.Helper()
	ctx := context.Background()
	now := domain.NowUTC()
	sub := domain.Subscription{ID: "reset-sub", Name: "Synthetic", SourceURLSecretRef: "https://synthetic.invalid/sub", Enabled: true, Revision: "rev1", CreatedAt: now, UpdatedAt: now}
	if err := NewSubscriptionRepository(db).Create(ctx, &sub); err != nil {
		t.Fatal(err)
	}
	node := domain.Node{LogicalID: "reset-node", Protocol: domain.ProtocolSS, DisplayName: "Synthetic", Server: "192.0.2.1", Port: 443, Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "synthetic-only", Transport: map[string]string{"network": "ws", "path": "/one"}}, Active: true, ConnectionRevision: 1, CreatedAt: now, UpdatedAt: now}
	if err := NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	stamp := now.Format(time.RFC3339Nano)
	for _, id := range []string{"reset-fetch", "orphan-fetch"} {
		resetExec(t, db, `INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,nodes_parsed,nodes_valid) VALUES (?,?,?,?,'success',7,5)`, id, sub.ID, stamp, stamp)
	}
	resetExec(t, db, `INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES ('reset-payload',?,'reset-fetch','synthetic-digest',X'',?)`, sub.ID, stamp)
	resetExec(t, db, `INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,raw_name,protocol,entry_kind,node_logical_id,created_at) VALUES ('reset-entry','reset-payload',?,0,'key','Synthetic','ss','proxy',?,?)`, sub.ID, node.LogicalID, stamp)
	resetExec(t, db, `UPDATE node_connection_versions SET source_entry_id='reset-entry' WHERE node_logical_id=?`, node.LogicalID)
	resetExec(t, db, `INSERT INTO subscription_current_state(subscription_id,source_revision,applied_payload_id,applied_fetch_id,last_attempt_fetch_id,last_attempt_status,attempt_sequence,applied_at) VALUES (?,'rev1','reset-payload','reset-fetch','reset-fetch','success',9,?)`, sub.ID, stamp)
	resetExec(t, db, `INSERT INTO subscription_original_configs(subscription_id,source_revision,fetch_id,body_blob,content_digest,fetched_at) VALUES (?,'rev1','reset-fetch',?,'synthetic-digest',?)`, sub.ID, []byte("synthetic original"), stamp)
	resetExec(t, db, `INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES (?,?,'reset-fetch')`, node.LogicalID, sub.ID)
	resetExec(t, db, `INSERT INTO node_source_observations(node_logical_id,source_identity,subscription_id,raw_name,protocol,source_key) VALUES (?,'sub:reset-sub',?,'Synthetic','ss','key')`, node.LogicalID, sub.ID)
	resetExec(t, db, `INSERT INTO subscription_refresh_receipts(request_key,subscription_id,admission_id,created_at,result_json) VALUES ('reset-key',?,'admission',?,'{"synthetic":"old result"}')`, sub.ID, now.Unix())
	resetExec(t, db, `INSERT INTO node_groups(id,name,group_type,created_at,updated_at) VALUES ('reset-group','Synthetic','select',?,?)`, stamp, stamp)
	resetExec(t, db, `INSERT INTO node_groups(id,name,group_type,created_at,updated_at) VALUES ('child-group','Child','select',?,?)`, stamp, stamp)
	resetExec(t, db, `INSERT INTO group_edges(id,parent_group_id,node_logical_id,position) VALUES ('node-edge','reset-group',?,0)`, node.LogicalID)
	resetExec(t, db, `INSERT INTO group_edges(id,parent_group_id,child_group_id,position) VALUES ('group-edge','reset-group','child-group',1)`)
	resetExec(t, db, `INSERT INTO policy_group_sources(id,group_id,kind,node_logical_id,position) VALUES ('node-source','reset-group','manual_node',?,0)`, node.LogicalID)
	resetExec(t, db, `INSERT INTO policy_group_sources(id,group_id,kind,target_group_id,position) VALUES ('group-source','reset-group','group_ref','child-group',1)`)
	resetExec(t, db, `INSERT INTO probe_runs(id,actor_scope,idempotency_key,state,deadline_at,created_at,updated_at) VALUES ('reset-run','default','reset-probe','succeeded',?,?,?)`, stamp, stamp, stamp)
	resetExec(t, db, `INSERT INTO probe_observations(id,probe_run_id,node_logical_id,kind,verdict,observed_at,connection_revision) VALUES ('reset-observation','reset-run',?,'baseline','healthy',?,1)`, node.LogicalID, stamp)
	resetExec(t, db, `INSERT INTO node_overrides(node_logical_id,field_path,override_value_json,created_at,updated_at) VALUES (?,'port','443',?,?)`, node.LogicalID, stamp, stamp)
	resetExec(t, db, `INSERT INTO subscription_payload_evidence(payload_id,subscription_id,source_identity,fetch_id,content_digest,original_created_at,captured_at,http_status,evidence_kind,quality,pinned) VALUES ('reset-payload','reset-sub','sub:reset-sub','reset-fetch','synthetic-digest',?,?,200,'payload_origin','observed',1)`, stamp, stamp)
	resetExec(t, db, `INSERT INTO node_connection_provenance(node_logical_id,connection_revision,origin_payload_id,created_at) VALUES (?,1,'reset-payload',?)`, node.LogicalID, stamp)
	resetExec(t, db, `INSERT INTO node_source_history(id,node_logical_id,subscription_id,source_identity,source_label,relation_state,cause,evidence_kind,created_at) VALUES ('reset-history',?,'reset-sub','sub:reset-sub','Synthetic','verified','manual_confirmed','synthetic',?)`, node.LogicalID, stamp)
	resetExec(t, db, `INSERT INTO probe_run_plans(run_id,source,kinds,target_node_count) VALUES ('reset-run','manual','["baseline"]',1)`)
	resetExec(t, db, `INSERT INTO probe_run_items(id,run_id,node_logical_id,kind,connection_revision,state,created_at,updated_at,observation_id,verdict) VALUES ('reset-item','reset-run',?,'baseline',1,'completed',?,?,'reset-observation','healthy')`, node.LogicalID, stamp, stamp)
	resetExec(t, db, `INSERT INTO probe_periodic_activity(node_logical_id,kind,id,run_id,connection_revision,state,updated_at,finished_at,activity_at) VALUES (?,'baseline','reset-item','reset-run',1,'completed',?,?,?)`, node.LogicalID, stamp, stamp, stamp)
	resetExec(t, db, `INSERT INTO probe_batches(id,window_at,generation,state,created_at,updated_at) VALUES ('reset-batch',?,1,'succeeded',?,?)`, stamp, stamp, stamp)
	resetExec(t, db, `INSERT INTO probe_batch_runs(batch_id,probe_run_id) VALUES ('reset-batch','reset-run')`)
	resetExec(t, db, `INSERT INTO probe_run_receipts(id,actor_scope,idempotency_key,request_fingerprint,config_revision,state,deadline_at,created_at,updated_at,failure_reason) VALUES ('retired-run','default','retired-key','synthetic','','succeeded',?,?,?,'')`, stamp, stamp, stamp)
	if err := NewIPRiskProviderSettingsRepository(db).Upsert(ctx, &domain.IPRiskProviderSettings{
		Provider: "synthetic", SchemaVersion: "v1", Enabled: true, SecretReference: "secret://synthetic-provider",
		MaxConcurrency: 1, RequestsPerMinute: 60, DailyRequestBudget: 100,
		PerRequestTimeout: time.Second, MaxResponseBytes: 1024,
	}); err != nil {
		t.Fatal(err)
	}
	resetExec(t, db, `INSERT INTO ip_risk_observations(id,node_logical_id,exit_identity_digest,provider,provider_schema_version,observed_at,expires_at,status,network_class,evidence_digest,probe_observation_id) VALUES ('reset-risk',?,'synthetic','synthetic','v1',?,?,'unknown','unknown','synthetic','reset-observation')`, node.LogicalID, stamp, now.Add(time.Hour).Format(time.RFC3339Nano))
	return sub.ID, node.LogicalID
}

func TestNodeResetRepository_CurrentClosure(t *testing.T) {
	db := setupTestDB(t)
	subID, nodeID := populateSampleData(t, db)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	t.Setenv("CSP_MAINTENANCE_DIR", dir)
	node, err := NewNodeRepository(db).GetByLogicalID(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := NewNodeResetRepository(db).ExecuteReset(ctx, false)
	if err != nil {
		t.Fatalf("reset: %v (%+v)", err, report)
	}
	for _, table := range append(append([]string{}, nodeDerivedTables...), "subscription_entries", "subscription_payloads") {
		if n := resetCount(t, db, table); n != 0 {
			t.Errorf("%s=%d", table, n)
		}
	}
	if !report.PreservedAssetsUntouched || report.PreservedRefreshReceipts != 1 || report.ImpactedBindingsCount != 2 {
		t.Fatalf("report: %+v", report)
	}
	for _, p := range report.RebindPlan {
		if p.ExactConnectionID != connectionIdentity(*node) {
			t.Fatalf("identity was not full effective connection: %+v", p)
		}
	}
	for _, table := range []string{"subscriptions", "group_edges", "policy_group_sources", "subscription_original_configs", "subscription_refresh_receipts", "subscription_fetches"} {
		if n := resetCount(t, db, table); n != 1 {
			t.Errorf("preserved %s=%d", table, n)
		}
	}
	var payload, fetch, appliedAt sql.NullString
	var seq, parsed, valid int
	var raw []byte
	var receipt string
	if err := db.QueryRow(`SELECT applied_payload_id,applied_fetch_id,applied_at,attempt_sequence FROM subscription_current_state WHERE subscription_id=?`, subID).Scan(&payload, &fetch, &appliedAt, &seq); err != nil {
		t.Fatal(err)
	}
	if payload.Valid || fetch.Valid || appliedAt.Valid || seq != 10 {
		t.Fatalf("reset did not fence/clear applied: %v %v %v %d", payload, fetch, appliedAt, seq)
	}
	if err := db.QueryRow(`SELECT nodes_parsed,nodes_valid FROM subscription_fetches`).Scan(&parsed, &valid); err != nil || parsed != 7 || valid != 5 {
		t.Fatalf("historical counts changed: %d/%d %v", parsed, valid, err)
	}
	if err := db.QueryRow(`SELECT body_blob FROM subscription_original_configs`).Scan(&raw); err != nil || string(raw) != "synthetic original" {
		t.Fatalf("raw changed %v", err)
	}
	if err := db.QueryRow(`SELECT result_json FROM subscription_refresh_receipts`).Scan(&receipt); err != nil || receipt != `{"synthetic":"old result"}` {
		t.Fatalf("receipt changed %v", err)
	}
	for path, want := range map[string]os.FileMode{dir: 0700, report.RebindManifestPath: 0600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("private path permission: %s %v", path, err)
		}
	}
	data, err := os.ReadFile(report.RebindManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "synthetic-only") {
		t.Fatal("credential exposed in manifest")
	}
	report, err = NewNodeResetRepository(db).ExecuteReset(ctx, false)
	if err != nil || !report.PreservedAssetsUntouched {
		t.Fatalf("idempotent reset: %+v %v", report, err)
	}
	if err := db.QueryRow(`SELECT attempt_sequence FROM subscription_current_state`).Scan(&seq); err != nil || seq != 11 {
		t.Fatalf("repeat fence: %d %v", seq, err)
	}
}

func TestNodeResetRepository_DryRunSnapshotAndMissingState(t *testing.T) {
	db := setupTestDB(t)
	populateSampleData(t, db)
	ctx := context.Background()
	resetExec(t, db, `DELETE FROM subscription_current_state`)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	_, before, err := digestCompactionTable(ctx, tx, "nodes")
	tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	report, err := NewNodeResetRepository(db).ExecuteReset(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if report.PostCounts["nodes"] != 0 || report.DeletedCounts["nodes"] != 1 || report.RebindManifestPath != "" {
		t.Fatalf("dry plan %+v", report)
	}
	if resetCount(t, db, "subscription_current_state") != 0 || resetCount(t, db, "nodes") != 1 {
		t.Fatal("dryrun wrote")
	}
	tx, err = db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	_, after, err := digestCompactionTable(ctx, tx, "nodes")
	tx.Rollback()
	if err != nil || before != after {
		t.Fatalf("dryrun changed bytes: %v", err)
	}
	t.Setenv("CSP_MAINTENANCE_DIR", filepath.Join(t.TempDir(), "private"))
	if _, err := NewNodeResetRepository(db).ExecuteReset(ctx, false); err != nil {
		t.Fatal(err)
	}
	var applied sql.NullString
	var lastAttempt string
	var seq int
	if err := db.QueryRow(`SELECT applied_fetch_id,attempt_sequence,last_attempt_fetch_id FROM subscription_current_state`).Scan(&applied, &seq, &lastAttempt); err != nil || applied.Valid || seq != 1 || lastAttempt != "orphan-fetch" {
		t.Fatalf("missing-state fallback not fenced, or terminal attempt lost: %v %d %s %v", applied, seq, lastAttempt, err)
	}
	if resetCount(t, db, "subscription_fetches") != 2 {
		t.Fatal("missing-state reset lost latest attempt or raw fetch history")
	}
}

func TestNodeResetRepository_FailClosed(t *testing.T) {
	for _, tc := range []struct{ name, sql string }{
		{"unclosed", `UPDATE subscription_storage_readiness SET consumers_closed=0`},
		{"expired_version_lease", `INSERT INTO node_connection_version_leases VALUES ('synthetic','consumer','reset-node',1,'owner','fence','2000-01-01','2000-01-01')`},
		{"active_probe", `UPDATE probe_runs SET state='running'`},
		{"missing_head", `DELETE FROM node_connection_heads`},
		{"incomplete_effective_connection", `INSERT INTO node_connection_versions(node_logical_id,connection_revision,effective_config_json,config_fingerprint,created_at) VALUES ('reset-node',2,'{"server":"192.0.2.1","port":443,"credentials":{"method":"aes-128-gcm"}}','incomplete','2026-12-01'); UPDATE node_connection_heads SET connection_revision=2 WHERE logical_id='reset-node'`},
		{"exhausted_fence", `UPDATE subscription_current_state SET attempt_sequence=9223372036854775807`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			populateSampleData(t, db)
			resetExec(t, db, tc.sql)
			_, err := NewNodeResetRepository(db).ExecuteReset(context.Background(), false)
			if err == nil {
				t.Fatal("expected reset refusal")
			}
			if resetCount(t, db, "nodes") != 1 || resetCount(t, db, "subscription_entries") != 1 {
				t.Fatal("refused reset deleted data")
			}
		})
	}
}

func TestNodeResetRepository_ManifestFailureAndRollback(t *testing.T) {
	for _, mode := range []string{"manifest_file", "public_directory", "db_failure"} {
		t.Run(mode, func(t *testing.T) {
			db := setupTestDB(t)
			populateSampleData(t, db)
			dir := filepath.Join(t.TempDir(), "private")
			switch mode {
			case "manifest_file":
				if err := os.WriteFile(dir, []byte("not a directory"), 0600); err != nil {
					t.Fatal(err)
				}
			case "public_directory":
				if err := os.Mkdir(dir, 0755); err != nil {
					t.Fatal(err)
				}
			case "db_failure":
				resetExec(t, db, `CREATE TRIGGER fail_reset BEFORE DELETE ON nodes BEGIN SELECT RAISE(ABORT,'injected reset failure'); END`)
			}
			t.Setenv("CSP_MAINTENANCE_DIR", dir)
			report, err := NewNodeResetRepository(db).ExecuteReset(context.Background(), false)
			if err == nil {
				t.Fatal("expected failure")
			}
			if resetCount(t, db, "nodes") != 1 || resetCount(t, db, "subscription_payloads") != 1 || resetCount(t, db, "probe_observations") != 1 {
				t.Fatal("failed reset partially committed")
			}
			var seq int
			if err := db.QueryRow(`SELECT attempt_sequence FROM subscription_current_state`).Scan(&seq); err != nil || seq != 9 {
				t.Fatalf("fence partially committed: %d %v", seq, err)
			}
			if mode == "db_failure" && (report == nil || report.FailurePhase != "database_transaction_rolled_back" || report.RebindManifestPath == "") {
				t.Fatalf("lost prepared manifest/rollback phase: %+v", report)
			}
		})
	}
}

func TestNodeResetRepository_DirtyFKBlocksBothModes(t *testing.T) {
	db := setupTestDB(t)
	populateSampleData(t, db)
	resetExec(t, db, `PRAGMA foreign_keys=OFF`)
	resetExec(t, db, `INSERT INTO group_edges(id,parent_group_id,node_logical_id) VALUES ('dirty-edge','reset-group','missing-node')`)
	resetExec(t, db, `PRAGMA foreign_keys=ON`)
	for _, dry := range []bool{true, false} {
		if _, err := NewNodeResetRepository(db).ExecuteReset(context.Background(), dry); err == nil {
			t.Fatalf("dirty FK accepted dry=%v", dry)
		}
	}
	if resetCount(t, db, "nodes") != 1 {
		t.Fatal("dirty FK reset wrote")
	}
}

func TestNodeResetRepository_PublicationPreservation(t *testing.T) {
	db := setupTestDB(t)
	populateSampleData(t, db)
	ctx := context.Background()
	t.Setenv("CSP_MAINTENANCE_DIR", filepath.Join(t.TempDir(), "private"))
	stamp := domain.NowUTC().Format(time.RFC3339Nano)
	resetExec(t, db, `INSERT INTO configuration_revisions(id,state,content_digest,created_at) VALUES ('reset-revision','active','synthetic-revision-digest',?)`, stamp)
	resetExec(t, db, `INSERT INTO publications(id,target,snapshot_digest,token_hash,state,manifest_json,created_at,content) VALUES ('reset-publication','clash','synthetic-snapshot','synthetic-hash','active','{"frozen":true}',?,'frozen bytes')`, stamp)
	resetExec(t, db, `INSERT INTO publication_payload_refs(publication_id,payload_id) VALUES ('reset-publication','reset-payload')`)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	_, before, err := digestCompactionTable(ctx, tx, "publications")
	tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	report, err := NewNodeResetRepository(db).ExecuteReset(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	tx, err = db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	_, after, err := digestCompactionTable(ctx, tx, "publications")
	tx.Rollback()
	if err != nil || before != after {
		t.Fatalf("publication mutated: %v", err)
	}
	if !report.PreservedAssetsUntouched || resetCount(t, db, "publication_payload_refs") != 1 || resetCount(t, db, "subscription_payload_evidence") != 1 || resetCount(t, db, "subscription_payloads") != 0 {
		t.Fatalf("publication pin kept parsed payload or lost evidence: %+v", report)
	}
}

func TestResetExactConnectionIdentityIncludesCredentialsAndTransport(t *testing.T) {
	base := domain.Node{Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 443, Credentials: domain.InboundProtocolCredential{Password: "synthetic-A", Method: "aes-128-gcm", Transport: map[string]string{"path": "/a", "network": "ws"}}}
	other := base
	other.Credentials.Password = "synthetic-B"
	if connectionIdentity(base) == connectionIdentity(other) {
		t.Fatal("credentials collapsed")
	}
	other = base
	other.Credentials.Transport = map[string]string{"path": "/b", "network": "ws"}
	if connectionIdentity(base) == connectionIdentity(other) {
		t.Fatal("transport collapsed")
	}
	raw, _ := json.Marshal(base.Credentials)
	var reordered domain.InboundProtocolCredential
	if err := json.Unmarshal(raw, &reordered); err != nil {
		t.Fatal(err)
	}
	other = base
	other.Credentials = reordered
	if connectionIdentity(base) != connectionIdentity(other) {
		t.Fatal("equivalent credentials not canonical")
	}
}
