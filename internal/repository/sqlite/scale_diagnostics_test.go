package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/migrations"
)

// TestScaleDiagnostics keeps the historical query comparison separate from the
// sealed current-storage contract used by operational repository reads.
func TestScaleDiagnostics(t *testing.T) {
	t.Run("current_storage", func(t *testing.T) { runScaleDiagnostics(t, false) })
	t.Run("offline_retained_history", func(t *testing.T) { runScaleDiagnostics(t, true) })
}

func runScaleDiagnostics(t *testing.T, retainedHistory bool) {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	defer stop()
	started := time.Now()
	cfg := DefaultConfig(filepath.Join(t.TempDir(), "scale.db"))
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	runner := NewMigrationRunner(db, migrations.FS)
	if retainedHistory {
		// Offline preparation retains multiple generations without a readiness
		// seal. Migration 31 supplies the facts tables and global PASS setting.
		if err := runner.RunUpTo(ctx, 29); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		err = runner.Run(ctx)
	} else {
		// A fresh full migration installs the current columns, single-payload
		// constraint, evidence foreign keys, triggers and readiness seal.
		err = runner.Run(ctx)
	}
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if db != nil {
			_ = db.Close()
		}
	})
	var mode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" || db.Stats().MaxOpenConnections != 1 {
		t.Fatalf("expected file WAL/default single connection: mode=%q stats=%+v err=%v", mode, db.Stats(), err)
	}
	t.Logf("stage=open_and_migrate elapsed=%s", time.Since(started))
	started = time.Now()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	stamp := now.Format(time.RFC3339)
	for _, query := range []string{
		`INSERT INTO configuration_revisions (id,content_digest,state,created_at) VALUES ('scale-rev','synthetic-scale','active','2026-01-01T00:00:00Z')`,
		`INSERT INTO subscriptions (id,name,source_url_secret_ref,enabled,is_primary,revision,created_at,updated_at) VALUES ('scale','scale','synthetic',1,1,'1','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`,
		`INSERT INTO subscription_fetches (id,subscription_id,started_at,outcome,nodes_valid) VALUES ('current','scale','2026-01-01T00:00:00Z','success',1000)`,
		`INSERT INTO subscription_payloads (id,subscription_id,fetch_id,content_digest,body_blob,pinned,created_at) VALUES ('current-p','scale','current','current',X'',1,'2026-01-01T00:00:00Z')`,
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	nodes := make([]domain.Node, 1000)
	for i := range nodes {
		nodes[i] = domain.Node{LogicalID: fmt.Sprintf("scale-%04d", i), Protocol: domain.ProtocolSS, DisplayName: fmt.Sprintf("node-%04d", i), Server: "192.0.2.1", Port: 10000 + i, Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "synthetic"}, Active: true, ConnectionRevision: 1, CreatedAt: now.Add(time.Duration(i) * time.Second), UpdatedAt: now}
	}
	repo := NewNodeRepository(db)
	if err := repo.UpsertBatch(ctx, nodes); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range nodes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id,subscription_id,last_seen_fetch_id) VALUES (?,'scale','current')`, nodes[i].LogicalID); err != nil {
			t.Fatal(err)
		}
		kind := "proxy"
		if i == 0 {
			kind = "notice"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_entries (id,payload_id,subscription_id,ordinal,source_key,raw_name,protocol,entry_kind,node_logical_id,created_at) VALUES (?,'current-p','scale',?,?,?,'ss',?,?,?)`, fmt.Sprintf("current-%d", i), i, fmt.Sprintf("key-%d", i), nodes[i].DisplayName, kind, nodes[i].LogicalID, stamp); err != nil {
			t.Fatal(err)
		}
	}
	// Only the offline comparison retains full generations. Operational storage
	// has one current payload per subscription and no historical entry rows.
	historicalPayloads := 0
	if retainedHistory {
		historicalPayloads = 4
		if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_fetches (id,subscription_id,started_at,outcome,nodes_valid) VALUES ('old','scale','2025-01-01T00:00:00Z','success',1000);
			INSERT INTO subscription_payloads (id,subscription_id,fetch_id,content_digest,body_blob,pinned,created_at) VALUES ('old-p','scale','old','old',X'00',0,'2025-01-01T00:00:00Z')`); err != nil {
			t.Fatal(err)
		}
	}
	// Two additional sources carry current notice evidence for a shared node.
	// Offline, four older payloads per source hold a million historical rows;
	// every historical row references a real node but must not affect inventory.
	for source := 0; source < 2; source++ {
		subID := fmt.Sprintf("history-sub-%d", source)
		if _, err := tx.ExecContext(ctx, `INSERT INTO subscriptions (id,name,source_url_secret_ref,enabled,revision,created_at,updated_at) VALUES (?,?,'synthetic',1,'1',?,?)`, subID, subID, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		for payload := 0; payload < historicalPayloads; payload++ {
			id := fmt.Sprintf("history-%d-%d", source, payload)
			if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_fetches (id,subscription_id,started_at,outcome,nodes_valid) VALUES (?,?,?,'success',1000)`, id, subID, stamp); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_payloads (id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES (?,?,?,?,X'00',?)`, id, subID, id, id, stamp); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, `WITH RECURSIVE seq(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM seq WHERE n<124999)
				INSERT INTO subscription_entries (id,payload_id,subscription_id,ordinal,source_key,raw_name,protocol,entry_kind,node_logical_id,created_at)
				SELECT ? || '-' || n,?,?,n,printf('old-%d',n),'old','ss',CASE WHEN n%1000=0 THEN 'notice' ELSE 'proxy' END,printf('scale-%04d',n%1000),? FROM seq`, id, id, subID, stamp); err != nil {
				t.Fatal(err)
			}
		}
		// A newer useful payload makes every historical payload noncurrent.
		id := subID + "-current"
		if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_fetches (id,subscription_id,started_at,outcome,nodes_valid) VALUES (?,?,?,'success',1)`, id, subID, now.Add(time.Hour).Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_payloads (id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES (?,?,?,?,X'',?)`, id, subID, id, id, now.Add(time.Hour).Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id,subscription_id,last_seen_fetch_id) VALUES ('scale-0003',?,?)`, subID, id); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_entries (id,payload_id,subscription_id,ordinal,source_key,raw_name,protocol,entry_kind,node_logical_id,created_at) VALUES (?,?,?,0,'shared','shared','ss','notice','scale-0003',?)`, id, id, subID, stamp); err != nil {
			t.Fatal(err)
		}
	}
	// Explicit proxy rescue wins over another source's notice; explicit notice
	// hides an otherwise ordinary proxy. Exact IDs, not just counts, are checked.
	for _, override := range []struct{ anchor, kind string }{{"key-1", "notice"}, {"key-2", "proxy"}, {"key-3", "proxy"}} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_entry_overrides (subscription_id,override_anchor,user_kind_override,override_at) VALUES ('scale',?,?,?)`, override.anchor, override.kind, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscription_entries SET entry_kind='notice' WHERE id='current-2'`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_current_state
 (subscription_id,source_revision,applied_payload_id,applied_fetch_id,last_attempt_fetch_id,last_attempt_status,attempt_sequence,applied_at)
 SELECT s.id,s.revision,p.id,p.fetch_id,p.fetch_id,'success',1,p.created_at
 FROM subscriptions s JOIN subscription_payloads p ON p.subscription_id=s.id
 WHERE p.id='current-p' OR p.id LIKE 'history-sub-%-current'`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture_setup=%s nodes=%d historical_entries=%d", time.Since(started), len(nodes), 2*historicalPayloads*125000)

	filter := domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, ActiveOnly: true, ExcludeNotices: true}
	// Same database and exact projected results for the frozen 762d706 enabled
	// predicate versus the materialized implementation. Log actual enabled COUNT
	// and full paginated SELECT plans, not the unscoped legacy classifier's plan.
	compareEnabledDiagnosticQueries(t, ctx, db, filter)
	// Current subscription reads require the full operational schema. The
	// offline branch above measures historical predicates, not old-schema API compatibility.
	if !retainedHistory {
		subs := NewSubscriptionRepository(db)
		for _, stage := range []string{"get", "list"} {
			before := db.Stats()
			started := time.Now()
			readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			var err error
			if stage == "get" {
				var sub *domain.Subscription
				sub, err = subs.GetByID(readCtx, "scale")
				if err == nil && (sub == nil || sub.ID != "scale") {
					t.Fatal("unexpected subscription from get")
				}
			} else {
				var items []domain.Subscription
				var total int
				items, total, err = subs.List(readCtx, domain.SubscriptionFilter{})
				if err == nil && (total != 3 || len(items) != 3) {
					t.Fatalf("unexpected subscription list: total=%d items=%v", total, items)
				}
			}
			cancel()
			after := db.Stats()
			t.Logf("stage=%s elapsed=%s pool_waits=%d pool_wait_duration=%s error=%v", stage, time.Since(started), after.WaitCount-before.WaitCount, after.WaitDuration-before.WaitDuration, err)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	// List performs the production COUNT plus paginated SELECT on every page.
	// Unique created_at values make the coordinator's default ordering definite.
	var paginated []domain.Node
	for page := 1; page <= 11; page++ {
		pageFilter := filter
		pageFilter.Pagination = domain.Pagination{Page: page, PageSize: 100}
		before, started := db.Stats(), time.Now()
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		items, total, err := repo.List(readCtx, pageFilter)
		cancel()
		after := db.Stats()
		t.Logf("stage=list_count_page page=%d elapsed=%s pool_waits=%d pool_wait_duration=%s error=%v", page, time.Since(started), after.WaitCount-before.WaitCount, after.WaitDuration-before.WaitDuration, err)
		if err != nil || total != 998 {
			t.Fatalf("page %d total=%d error=%v", page, total, err)
		}
		wantLen := 100
		if page == 10 {
			wantLen = 98
		} else if page == 11 {
			wantLen = 0
		}
		if len(items) != wantLen {
			t.Fatalf("page %d length=%d want=%d", page, len(items), wantLen)
		}
		paginated = append(paginated, items...)
	}
	for i, node := range paginated {
		if want := fmt.Sprintf("scale-%04d", 999-i); node.LogicalID != want {
			t.Fatalf("paginated ID at %d=%s want=%s", i, node.LogicalID, want)
		}
	}
	for i := 0; i < 2; i++ {
		before := db.Stats()
		readStart := time.Now()
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		got, err := repo.ListAll(readCtx, filter)
		cancel()
		after := db.Stats()
		t.Logf("list_iteration=%d elapsed=%s pool_waits=%d pool_wait_duration=%s error=%v", i, time.Since(readStart), after.WaitCount-before.WaitCount, after.WaitDuration-before.WaitDuration, err)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(paginated) {
			t.Fatalf("ListAll count=%d paginated=%d", len(got), len(paginated))
		}
		for j, node := range got {
			if node.LogicalID != paginated[j].LogicalID {
				t.Fatalf("ListAll/pagination mismatch at %d: %s vs %s", j, node.LogicalID, paginated[j].LogicalID)
			}
		}
	}
	// Exercise the actual publication facts consumer, not just an equivalent
	// list predicate. A primary subscription forces source loading as well.
	loader := NewConsistentFactsLoader(db)
	for i := 0; i < 2; i++ {
		before := db.Stats()
		readStart := time.Now()
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		facts, err := loader.LoadConsistentFacts(readCtx, "scale-rev", domain.TargetSingBox, now)
		cancel()
		after := db.Stats()
		t.Logf("facts_iteration=%d elapsed=%s pool_waits=%d pool_wait_duration=%s error=%v", i, time.Since(readStart), after.WaitCount-before.WaitCount, after.WaitDuration-before.WaitDuration, err)
		if err != nil {
			t.Fatal(err)
		}
		if facts == nil || len(facts.Nodes) != 998 || len(facts.NodeSources) != 998 || len(facts.PrimaryNodeIDs) != 998 || facts.PrimarySubscriptionID != "scale" {
			t.Fatal("facts must contain 998 current proxies and their primary sources")
		}
		seen := make(map[string]bool)
		for _, node := range facts.Nodes {
			if node.LogicalID < "scale-0002" || node.LogicalID > "scale-0999" || seen[node.LogicalID] {
				t.Fatalf("unexpected or duplicate facts node %s", node.LogicalID)
			}
			seen[node.LogicalID] = true
			src := facts.NodeSources[node.LogicalID]
			wantSources := 1
			if node.LogicalID == "scale-0003" {
				wantSources = 3
			}
			if len(src) != wantSources {
				t.Fatalf("unexpected facts sources for %s: %+v", node.LogicalID, src)
			}
			foundPrimary := false
			for _, source := range src {
				if source.SubscriptionID == "scale" && source.LastSeenFetchID == "current" {
					foundPrimary = true
				}
			}
			if !foundPrimary {
				t.Fatalf("missing primary source for %s", node.LogicalID)
			}
			if node.Credentials.Method != "aes-128-gcm" || node.Credentials.Password != "synthetic" {
				t.Fatalf("facts credentials missing for %s", node.LogicalID)
			}
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repo.ListAll(cancelled, filter); err == nil {
		t.Fatal("cancelled list unexpectedly succeeded")
	}
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("database unavailable after cancellation: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	started = time.Now()
	if retainedHistory {
		db, err = Open(cfg)
	} else {
		db, err = OpenAndMigrate(ctx, cfg)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("stage=reopen retained_history=%t elapsed=%s", retainedHistory, time.Since(started))
	items, total, err := NewNodeRepository(db).List(ctx, domain.NodeFilter{
		Scope: domain.NodeScopeEnabledSubscriptions, ActiveOnly: true, ExcludeNotices: true,
		Pagination: domain.Pagination{Page: 10, PageSize: 100},
	})
	if err != nil || total != 998 || len(items) != 98 || items[97].LogicalID != "scale-0002" {
		t.Fatalf("reopened pagination: total=%d length=%d error=%v", total, len(items), err)
	}
}
