package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/parser"
)

type queryExecutor interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type nodeResetRepository struct{ db *sql.DB }

func NewNodeResetRepository(db *sql.DB) domain.NodeResetRepository {
	return &nodeResetRepository{db: db}
}
func (r *nodeResetRepository) CheckForeignKeyIntegrity(ctx context.Context) ([]string, error) {
	return checkFKIntegrity(ctx, r.db)
}

func checkFKIntegrity(ctx context.Context, q queryExecutor) ([]string, error) {
	rows, err := q.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	violations := []string{}
	for rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return nil, err
		}
		violations = append(violations, fmt.Sprintf("table %s (rowid %v) references parent %s (fkid %d)", table, rowid, parent, fkid))
	}
	return violations, rows.Err()
}

// These legacy inspection helpers are also used by payload maintenance. Reset
// itself uses strict queries: absent schema and query errors are never zero.
func tableExists(ctx context.Context, q queryExecutor, name string) bool {
	var count int
	_ = q.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name=?`, name).Scan(&count)
	return count > 0
}
func countTableSafe(ctx context.Context, q queryExecutor, name string) int {
	if !tableExists(ctx, q, name) {
		return 0
	}
	var count int
	_ = q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+quoteCompactionIdentifier(name)).Scan(&count)
	return count
}

// Explicit order respects RESTRICT FKs and append-only IP-risk maintenance.
var nodeDerivedTables = []string{
	"ip_risk_observations", "probe_run_items", "probe_run_plans", "probe_periodic_activity",
	"probe_observations", "probe_batch_runs", "probe_run_receipts", "probe_runs", "probe_batches",
	"node_connection_heads", "node_connection_provenance", "node_connection_versions", "node_overrides",
	"node_source_observations", "node_source_history", "node_sources", "nodes",
}
var preservedBusinessTables = []string{
	"subscriptions", "subscription_original_configs", "subscription_refresh_receipts", "subscription_entry_overrides",
	"subscription_payload_evidence", "node_groups", "policy_rules", "admission_rules", "global_node_filters", "group_node_filters",
	"probe_schedules", "publications", "publication_payload_refs", "settings", "configuration_revisions",
	"policy_revision_snapshots", "rule_categories", "dns_config", "proxy_chain_bindings", "audit_events",
	"schema_migrations", "subscription_storage_readiness", "node_connection_version_leases",
	"risk_policy_revisions", "risk_policy_providers", "risk_policy_score_bands", "risk_policy_trait_rules", "risk_policy_group_bindings",
	"ip_risk_provider_settings", "ip_risk_request_counters", "ip_risk_request_leases",
}

// Only a missing state may use the established diagnostic fallback. It selects
// a terminal attempt, never an adopted generation. Explicit NULL remains NULL.
const resetHistoricalAttemptIDs = `SELECT CASE WHEN c.subscription_id IS NOT NULL THEN c.last_attempt_fetch_id ELSE
 (SELECT f.id FROM subscription_fetches f WHERE f.subscription_id=s.id AND f.finished_at IS NOT NULL AND trim(f.finished_at)!=''
 ORDER BY julianday(f.started_at) DESC,f.rowid DESC LIMIT 1) END FROM subscriptions s LEFT JOIN subscription_current_state c ON c.subscription_id=s.id`

func computePreservedAssetFingerprint(ctx context.Context, tx *sql.Tx) (string, error) {
	h := sha256.New()
	for _, tbl := range preservedBusinessTables {
		_, digest, err := digestCompactionTable(ctx, tx, tbl)
		if err != nil {
			return "", fmt.Errorf("fingerprint %s: %w", tbl, err)
		}
		fmt.Fprintf(h, "%s:%s;", tbl, digest)
	}
	for _, part := range []struct{ name, source string }{
		{"group_edges", `(SELECT * FROM group_edges WHERE node_logical_id IS NULL OR trim(node_logical_id)='')`},
		{"policy_group_sources", `(SELECT * FROM policy_group_sources WHERE node_logical_id IS NULL OR trim(node_logical_id)='')`},
		{"subscription_fetches", `(SELECT * FROM subscription_fetches WHERE id IN (` + resetHistoricalAttemptIDs + `) OR id IN (SELECT fetch_id FROM subscription_original_configs))`},
	} {
		_, digest, err := digestCompactionSource(ctx, tx, part.name, part.source)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s:%s;", part.name, digest)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func resetCounts(ctx context.Context, tx *sql.Tx) (map[string]int, error) {
	counts := make(map[string]int)
	tables := append(append([]string{}, nodeDerivedTables...), preservedBusinessTables...)
	tables = append(tables, "subscription_entries", "subscription_payloads", "subscription_fetches", "subscription_current_state", "group_edges", "policy_group_sources")
	for _, tbl := range tables {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+quoteCompactionIdentifier(tbl)).Scan(&n); err != nil {
			return nil, fmt.Errorf("count reset table %s: %w", tbl, err)
		}
		counts[tbl] = n
	}
	return counts, nil
}

func resetPreflight(ctx context.Context, tx *sql.Tx) error {
	violations, err := checkFKIntegrity(ctx, tx)
	if err != nil {
		return err
	}
	if len(violations) > 0 {
		return fmt.Errorf("cannot reset: pre-flight foreign key violations: %s", strings.Join(violations, "; "))
	}
	if err := checkSubscriptionStorageReadyTx(ctx, tx); err != nil {
		return err
	}
	var closed int
	if err := tx.QueryRowContext(ctx, `SELECT consumers_closed FROM subscription_storage_readiness WHERE singleton=1`).Scan(&closed); err != nil {
		return err
	}
	if closed != 1 {
		return fmt.Errorf("cannot reset: version consumers not closed")
	}
	var exhausted int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM subscription_current_state WHERE attempt_sequence>=9223372036854775807 OR typeof(attempt_sequence)!='integer' OR attempt_sequence<0`).Scan(&exhausted); err != nil {
		return err
	}
	if exhausted != 0 {
		return fmt.Errorf("cannot reset: admission fence exhausted or invalid")
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM node_connection_version_leases`,
		`SELECT COUNT(*) FROM ip_risk_request_leases`,
		`SELECT COUNT(*) FROM probe_runs WHERE state NOT IN ('succeeded','failed','cancelled','expired')`,
		`SELECT COUNT(*) FROM probe_batches WHERE state NOT IN ('succeeded','failed','cancelled','expired')`,
		`SELECT COUNT(*) FROM probe_run_items WHERE state IN ('pending','queued','running')`,
	} {
		var count int
		if err := tx.QueryRowContext(ctx, q).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("cannot reset: active or unclosed probe/version consumer")
		}
	}
	return nil
}

func resetBindings(ctx context.Context, tx *sql.Tx) ([]domain.ImpactedBinding, []domain.RebindPlanItem, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,parent_group_id,node_logical_id,position,'group_edge' FROM group_edges WHERE node_logical_id IS NOT NULL AND trim(node_logical_id)!=''
 UNION ALL SELECT id,group_id,node_logical_id,position,'policy_group_source' FROM policy_group_sources WHERE node_logical_id IS NOT NULL AND trim(node_logical_id)!='' ORDER BY 5,1`)
	if err != nil {
		return nil, nil, err
	}
	bindings := []domain.ImpactedBinding{}
	for rows.Next() {
		var b domain.ImpactedBinding
		if err := rows.Scan(&b.EdgeID, &b.ParentGroupID, &b.NodeLogicalID, &b.Position, &b.BindingKind); err != nil {
			rows.Close()
			return nil, nil, err
		}
		b.TargetType = "node"
		bindings = append(bindings, b)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	plans := make([]domain.RebindPlanItem, 0, len(bindings))
	for _, b := range bindings {
		// Never manufacture an endpoint-only identity when the effective head is
		// unavailable or malformed. GetNodeByLogicalIDTx decodes real credentials.
		var head int64
		if err := tx.QueryRowContext(ctx, `SELECT h.connection_revision FROM node_connection_heads h JOIN node_connection_versions v ON v.node_logical_id=h.logical_id AND v.connection_revision=h.connection_revision WHERE h.logical_id=?`, b.NodeLogicalID).Scan(&head); err != nil {
			return nil, nil, fmt.Errorf("rebind requires available effective connection: %w", err)
		}
		node, err := GetNodeByLogicalIDTx(ctx, tx, b.NodeLogicalID)
		if err != nil {
			return nil, nil, err
		}
		if err := parser.ValidateNodeFormat(*node); err != nil {
			return nil, nil, fmt.Errorf("rebind requires valid complete connection: %w", err)
		}
		plans = append(plans, domain.RebindPlanItem{EdgeID: b.EdgeID, BindingKind: b.BindingKind, ParentGroupID: b.ParentGroupID, OldNodeLogicalID: b.NodeLogicalID, ExactConnectionID: connectionIdentity(*node), Protocol: node.Protocol, Server: node.Server, Port: node.Port, Position: b.Position, Status: "unbound_pending_fresh_match", DiagnosticMessage: "Explicit binding removed; only exact fresh connection identity may be rebound"})
	}
	return bindings, plans, nil
}

// persistRebindManifest completes file AND directory fsync before DB deletion.
// There is no public-temp fallback. A later DB rollback can leave a private
// prepared manifest; its filename and status do not claim a committed reset.
func persistRebindManifest(plans []domain.RebindPlanItem) (string, error) {
	dir := os.Getenv("CSP_MAINTENANCE_DIR")
	if dir == "" {
		dir = filepath.Join("data", "maintenance")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	// Reject existing symlink components instead of following a redirected
	// maintenance path into an untrusted location.
	current := string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(abs, string(filepath.Separator)), string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, e := os.Lstat(current)
		if os.IsNotExist(e) {
			if e = os.Mkdir(current, 0700); e != nil {
				return "", e
			}
			parent, err := os.Open(filepath.Dir(current))
			if err != nil {
				return "", err
			}
			syncErr := parent.Sync()
			closeErr := parent.Close()
			if syncErr != nil {
				return "", syncErr
			}
			if closeErr != nil {
				return "", closeErr
			}
			continue
		}
		if e != nil {
			return "", e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("unsafe maintenance directory")
		}
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	if info.Mode().Perm() != 0700 {
		return "", fmt.Errorf("maintenance directory must have mode 0700")
	}
	f, err := os.OpenFile(filepath.Join(abs, "rebind-prepared-"+domain.MustNewUUIDv7()+".json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	path := f.Name()
	cleanup := func(e error) (string, error) { _ = f.Close(); _ = os.Remove(path); return "", e }
	if err := f.Chmod(0600); err != nil {
		return cleanup(err)
	}
	if err := json.NewEncoder(f).Encode(struct {
		Status     string                  `json:"status"`
		RebindPlan []domain.RebindPlanItem `json:"rebind_plan"`
	}{"prepared_before_database_commit", plans}); err != nil {
		return cleanup(err)
	}
	if err := f.Sync(); err != nil {
		return cleanup(err)
	}
	if err := f.Close(); err != nil {
		return cleanup(err)
	}
	d, err := os.Open(abs)
	if err != nil {
		return cleanup(err)
	}
	err = d.Sync()
	closeErr := d.Close()
	if err != nil {
		return cleanup(err)
	}
	if closeErr != nil {
		return cleanup(closeErr)
	}
	return path, nil
}

func (r *nodeResetRepository) ExecuteReset(ctx context.Context, dryRun bool) (*domain.NodeInventoryResetReport, error) {
	if r.db == nil {
		return nil, fmt.Errorf("reset requires database")
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: dryRun})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if !dryRun {
		var fk int
		if err := tx.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
			return nil, err
		}
		if fk != 1 {
			return nil, fmt.Errorf("reset requires foreign key enforcement before transaction")
		}
		// Serialize admission, consumer/lease registration and the whole reset.
		if _, err := tx.ExecContext(ctx, `UPDATE subscription_storage_readiness SET consumers_closed=consumers_closed WHERE singleton=1`); err != nil {
			return nil, err
		}
	}
	if err := resetPreflight(ctx, tx); err != nil {
		return nil, err
	}
	pre, err := resetCounts(ctx, tx)
	if err != nil {
		return nil, err
	}
	fp, err := computePreservedAssetFingerprint(ctx, tx)
	if err != nil {
		return nil, err
	}
	bindings, plans, err := resetBindings(ctx, tx)
	if err != nil {
		return nil, err
	}
	report := &domain.NodeInventoryResetReport{DryRun: dryRun, PreCounts: pre, PostCounts: make(map[string]int), DeletedCounts: make(map[string]int), FKViolations: []string{}, PreservedPublications: pre["publications"], AssetFingerprint: fp, ImpactedBindingsCount: len(bindings), ImpactedBindings: bindings, RebindPlanCount: len(plans), RebindPlan: plans, ExecutedAt: domain.NowUTC(), PreservedRefreshReceipts: pre["subscription_refresh_receipts"]}
	if dryRun {
		for tbl, n := range pre {
			report.PostCounts[tbl] = n
		}
		for _, tbl := range append(append([]string{}, nodeDerivedTables...), "subscription_entries", "subscription_payloads") {
			report.DeletedCounts[tbl] = pre[tbl]
			report.PostCounts[tbl] = 0
		}
		for _, tbl := range []string{"group_edges", "policy_group_sources"} {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+tbl+` WHERE node_logical_id IS NOT NULL AND trim(node_logical_id)!=''`).Scan(&n); err != nil {
				return nil, err
			}
			report.DeletedCounts[tbl] = n
			report.PostCounts[tbl] = pre[tbl] - n
		}
		var keepFetch int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM subscription_fetches WHERE id IN (`+resetHistoricalAttemptIDs+`) OR id IN (SELECT fetch_id FROM subscription_original_configs)`).Scan(&keepFetch); err != nil {
			return nil, err
		}
		report.PostCounts["subscription_fetches"] = keepFetch
		report.DeletedCounts["subscription_fetches"] = pre["subscription_fetches"] - keepFetch
		report.PostCounts["subscription_current_state"] = pre["subscriptions"]
		report.PreservedAssetsUntouched = true
		return report, nil
	}
	if len(plans) > 0 {
		path, err := persistRebindManifest(plans)
		if err != nil {
			report.FailurePhase = "manifest_prepare_failed"
			return report, fmt.Errorf("prepare protected rebind manifest: %w", err)
		}
		report.RebindManifestPath = path
	}
	fail := func(err error) (*domain.NodeInventoryResetReport, error) {
		report.FailurePhase = "database_transaction_rolled_back"
		return report, err
	}
	// Explicit NULL state prevents the raw-slot recovery fallback from adopting
	// old bytes. Advancing sequence invalidates every pre-reset in-flight attempt.
	if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_current_state(subscription_id,source_revision,attempt_sequence,last_attempt_fetch_id,last_attempt_status)
 SELECT s.id,s.revision,1,f.id,COALESCE(f.outcome,'') FROM subscriptions s LEFT JOIN subscription_fetches f ON f.id=(
 SELECT candidate.id FROM subscription_fetches candidate WHERE candidate.subscription_id=s.id AND candidate.finished_at IS NOT NULL AND trim(candidate.finished_at)!=''
 ORDER BY julianday(candidate.started_at) DESC,candidate.rowid DESC LIMIT 1) WHERE true
 ON CONFLICT(subscription_id) DO UPDATE SET applied_payload_id=NULL,applied_fetch_id=NULL,applied_at=NULL,attempt_sequence=subscription_current_state.attempt_sequence+1`); err != nil {
		return fail(err)
	}
	if err := deleteIPRiskObservationsTx(ctx, tx, "1=1"); err != nil {
		return fail(err)
	}
	for _, tbl := range nodeDerivedTables {
		if tbl == "ip_risk_observations" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+quoteCompactionIdentifier(tbl)); err != nil {
			return fail(fmt.Errorf("clear %s: %w", tbl, err))
		}
	}
	// group_edges cascade when nodes are deleted; policy_group_sources is a
	// logical reference without a FK and therefore must be removed explicitly.
	if _, err := tx.ExecContext(ctx, `DELETE FROM policy_group_sources WHERE node_logical_id IS NOT NULL AND trim(node_logical_id)!=''`); err != nil {
		return fail(err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_entries`); err != nil {
		return fail(err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_payloads`); err != nil {
		return fail(err)
	}
	if _, err := PruneFetchSummariesTx(ctx, tx, ""); err != nil {
		return fail(err)
	}
	post, err := resetCounts(ctx, tx)
	if err != nil {
		return fail(err)
	}
	for _, tbl := range append(append([]string{}, nodeDerivedTables...), "subscription_entries", "subscription_payloads") {
		if post[tbl] != 0 {
			return fail(fmt.Errorf("reset left derived rows in %s", tbl))
		}
	}
	postFP, err := computePreservedAssetFingerprint(ctx, tx)
	if err != nil {
		return fail(err)
	}
	if postFP != fp {
		return fail(fmt.Errorf("reset changed protected business content"))
	}
	violations, err := checkFKIntegrity(ctx, tx)
	if err != nil {
		return fail(err)
	}
	if len(violations) > 0 {
		return fail(fmt.Errorf("reset foreign key check failed"))
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		report.FailurePhase = "database_commit_unconfirmed"
		return report, err
	}
	report.PostCounts = post
	for tbl, n := range pre {
		if n > post[tbl] {
			report.DeletedCounts[tbl] = n - post[tbl]
		}
	}
	report.PreservedAssetsUntouched = true
	return report, nil
}
