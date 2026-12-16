package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func snapshotExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// Current schema, FK-on, one pooled connection. Fetch A is retained audit only;
// only B has a payload/entries/raw slot. Dates deliberately make retained A look
// newer, so a timestamp-based reader would select the wrong fetch.
func seedAdoptedSnapshotFixture(t *testing.T) *sql.DB {
	t.Helper()
	db := setupNodeProjectionDB(t)
	snapshotExec(t, db, `INSERT INTO subscriptions(id,name,source_url_secret_ref,enabled,revision,created_at,updated_at)
 VALUES('s','Before','secret://synthetic',1,'original','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z');
 INSERT INTO configuration_revisions(id,content_digest,state,created_at) VALUES('revision','synthetic','active','2026-12-01T00:00:00Z');`)
	for _, id := range []string{"a", "b"} {
		if err := NewNodeRepository(db).UpsertBatch(context.Background(), []domain.Node{{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
			t.Fatal(err)
		}
	}
	snapshotExec(t, db, `INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,nodes_parsed,nodes_valid,source_revision,reason_code,http_status)
 VALUES('fa','s','2026-12-03T00:00:00Z','2026-12-03T00:00:01Z','success',2,1,'original','',NULL),
 ('fb','s','2026-12-02T00:00:00Z','2026-12-02T00:00:01Z','partial',3,1,'original','',NULL),
 ('failed','s','2026-12-01T00:00:00Z','2026-12-01T00:00:01Z','failed',0,0,'original','http_error',502);
 INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at)
 VALUES('pb','s','fb','synthetic-b',X'','2026-12-02T00:00:00Z');
 INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,override_anchor,raw_name,protocol,entry_kind,node_logical_id,created_at)
 VALUES('eb','pb','s',0,'b','b','b','ss','proxy','b','2026-12-02T00:00:00Z'),
 ('eb-duplicate','pb','s',1,'b2','b2','b duplicate','ss','proxy','b','2026-12-02T00:00:00Z');
 INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES('b','s','fb');
 INSERT INTO subscription_current_state(subscription_id,source_revision,applied_payload_id,applied_fetch_id,last_attempt_fetch_id,last_attempt_status,attempt_sequence,applied_at)
 VALUES('s','original','pb','fb','failed','failed',3,'2026-12-02T00:00:01Z');
 INSERT INTO subscription_original_configs(subscription_id,source_revision,fetch_id,body_blob,content_digest)
 VALUES('s','original','fb',X'01','synthetic-b');`)
	if err := CheckSubscriptionStorageReady(context.Background(), db); err != nil {
		t.Fatalf("normal fixture lost sealed production constraints: %v", err)
	}
	requireAppliedFixtureRelations(t, db)
	return db
}

// Replace one sealed generation with another inside a real writer transaction.
// Never remove the unique index or entry ownership triggers for normal paths.
func replaceSnapshotFixtureWithA(t *testing.T, db *sql.DB, bothNodes bool) {
	t.Helper()
	if err := WithTx(context.Background(), db, func(ctx context.Context, tx *sql.Tx) error {
		if err := ReplaceCurrentPayloadTx(ctx, tx, "s"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES('pa','s','fa','synthetic-a',X'','2026-12-03T00:00:00Z');
 INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,override_anchor,raw_name,protocol,entry_kind,node_logical_id,created_at)
 VALUES('ea','pa','s',0,'a','a','a','ss','proxy','a','2026-12-03T00:00:00Z');
 DELETE FROM node_sources WHERE subscription_id='s';
 INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES('a','s','fa');
 UPDATE subscription_current_state SET applied_fetch_id='fa',applied_payload_id='pa',last_attempt_fetch_id='fa',last_attempt_status='success',attempt_sequence=attempt_sequence+1,applied_at='2026-12-03T00:00:01Z';
 UPDATE subscription_original_configs SET fetch_id='fa',content_digest='synthetic-a';`); err != nil {
			return err
		}
		if bothNodes {
			_, err := tx.ExecContext(ctx, `INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,override_anchor,raw_name,protocol,entry_kind,node_logical_id,created_at)
 VALUES('ea-b','pa','s',1,'b','b','b','ss','proxy','b','2026-12-03T00:00:00Z');
 INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES('b','s','fa');`)
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	requireAppliedFixtureRelations(t, db)
}

// Verify fixture legitimacy at the deciding boundary rather than relying on
// nodes.active or a successful fetch alone to stand in for applied membership.
func requireAppliedFixtureRelations(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, query := range []string{
		`SELECT COUNT(*) FROM subscription_current_state c
 LEFT JOIN subscription_fetches f ON f.id=c.applied_fetch_id AND f.subscription_id=c.subscription_id
 LEFT JOIN subscription_payloads p ON p.id=c.applied_payload_id AND p.subscription_id=c.subscription_id AND p.fetch_id=f.id
 LEFT JOIN subscription_original_configs o ON o.subscription_id=c.subscription_id AND o.fetch_id=f.id AND o.source_revision=c.source_revision
 WHERE c.applied_fetch_id IS NOT NULL AND (f.id IS NULL OR p.id IS NULL OR o.subscription_id IS NULL OR f.source_revision!=c.source_revision)`,
		`SELECT COUNT(*) FROM node_sources ns WHERE NOT EXISTS (
 SELECT 1 FROM subscription_current_state c JOIN subscription_entries e ON e.payload_id=c.applied_payload_id AND e.subscription_id=c.subscription_id
 WHERE c.subscription_id=ns.subscription_id AND c.applied_fetch_id=ns.last_seen_fetch_id AND e.node_logical_id=ns.node_logical_id)`,
		`SELECT COUNT(*) FROM subscription_current_state c JOIN subscription_entries e ON e.payload_id=c.applied_payload_id AND e.subscription_id=c.subscription_id
 WHERE e.entry_kind='proxy' AND e.node_logical_id IS NOT NULL AND NOT EXISTS (
 SELECT 1 FROM node_sources ns WHERE ns.subscription_id=c.subscription_id AND ns.last_seen_fetch_id=c.applied_fetch_id AND ns.node_logical_id=e.node_logical_id)`,
	} {
		var invalid int
		if err := db.QueryRow(query).Scan(&invalid); err != nil || invalid != 0 {
			t.Fatalf("invalid applied fixture relationships: count=%d err=%v", invalid, err)
		}
	}
}

func snapshotNodeIDs(nodes []domain.Node) []string {
	ids := make([]string, len(nodes))
	for i := range nodes {
		ids[i] = nodes[i].LogicalID
	}
	sort.Strings(ids)
	return ids
}

func assertSnapshotProjection(t *testing.T, db *sql.DB, adopted string, want []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	filter := domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, ActiveOnly: true}
	nodes, total, err := NewNodeRepository(db).List(ctx, filter)
	if err != nil || total != len(want) || !reflect.DeepEqual(snapshotNodeIDs(nodes), want) {
		t.Fatalf("nodes=%v total=%d want=%v err=%v", snapshotNodeIDs(nodes), total, want, err)
	}
	models, modelTotal, err := NewNodeRepository(db).ListReadModel(ctx, filter)
	if err != nil || modelTotal != total || len(models) != len(nodes) {
		t.Fatalf("readmodel count=%d/%d err=%v", len(models), modelTotal, err)
	}
	for i := range nodes {
		if models[i].Node.LogicalID != nodes[i].LogicalID {
			t.Fatal("readmodel and ordinary list disagree")
		}
	}
	sub, err := NewSubscriptionRepository(db).GetByID(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	if sub.AppliedSnapshot != nil {
		got = sub.AppliedSnapshot.FetchID
		if sub.AppliedSnapshot.SourceRevision == nil || *sub.AppliedSnapshot.SourceRevision != "original" {
			t.Fatalf("adopted revision was replaced by editable revision: %+v", sub.AppliedSnapshot)
		}
	}
	if got != adopted || sub.NodeCount != len(want) || sub.SourceNodeCount != len(want) {
		t.Fatalf("adopted=%s counts=%d/%d want=%s/%d", got, sub.NodeCount, sub.SourceNodeCount, adopted, len(want))
	}
	facts, err := NewConsistentFactsLoader(db).LoadConsistentFacts(ctx, "", domain.TargetMihomo, time.Now().UTC())
	if err != nil || !reflect.DeepEqual(snapshotNodeIDs(factsNodes(facts)), want) {
		t.Fatalf("facts nodes=%v err=%v", snapshotNodeIDs(factsNodes(facts)), err)
	}
}

func factsNodes(f *domain.ConsistentFacts) []domain.Node {
	if f == nil {
		return nil
	}
	return f.Nodes
}

func TestAdoptedNormalFixtureRetainsSealedConstraints(t *testing.T) {
	db := seedAdoptedSnapshotFixture(t)
	if _, err := db.Exec(`INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES('forbidden-second','s','fa','synthetic',X'','now')`); err == nil {
		t.Fatal("normal fixture accepted a second payload for one subscription")
	}
	snapshotExec(t, db, `INSERT INTO subscriptions(id,name,source_url_secret_ref,revision,created_at,updated_at) VALUES('other','Other','secret://synthetic','original','now','now')`)
	if _, err := db.Exec(`UPDATE subscription_entries SET subscription_id='other' WHERE id='eb'`); err == nil {
		t.Fatal("normal fixture disabled entry ownership trigger")
	}
	if err := CheckSubscriptionStorageReady(context.Background(), db); err != nil {
		t.Fatalf("normal fixture is not sealed: %v", err)
	}
}

func TestAdoptedSnapshotPointersAndRestrictedRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, mutation, adopted string
		want                    []string
	}{
		{"partial ignores newer history", "", "fb", []string{"b"}},
		{"success survives failure and source edit", `UPDATE subscriptions SET revision='edited'; UPDATE subscription_fetches SET source_revision='edited' WHERE id='failed'; UPDATE subscription_current_state SET last_attempt_fetch_id='failed',last_attempt_status='failed'; DELETE FROM subscription_original_configs`, "fa", []string{"a"}},
		{"pending admission is not last persisted result", `UPDATE subscription_current_state SET attempt_sequence=attempt_sequence+1`, "fb", []string{"b"}},
		{"same second still selects pointer", `UPDATE subscription_fetches SET started_at='2026-12-01T00:00:00Z'; UPDATE subscription_payloads SET created_at='2026-12-01T00:00:00Z'`, "fb", []string{"b"}},
		{"explicit empty state cannot recover raw", `UPDATE subscription_current_state SET applied_fetch_id=NULL,applied_payload_id=NULL,applied_at=NULL,attempt_sequence=attempt_sequence+1; DELETE FROM node_sources; DELETE FROM subscription_payloads`, "", []string{}},
		{"absent state matched original", `DELETE FROM subscription_current_state`, "fb", []string{"b"}},
		{"absent state wrong source original", `DELETE FROM subscription_current_state; UPDATE subscriptions SET revision='edited'`, "", []string{}},
		{"absent state without original cannot infer success", `DELETE FROM subscription_current_state; DELETE FROM subscription_original_configs`, "", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := seedAdoptedSnapshotFixture(t)
			if tc.adopted == "fa" {
				replaceSnapshotFixtureWithA(t, db, false)
			}
			if tc.mutation != "" {
				snapshotExec(t, db, tc.mutation)
			}
			assertSnapshotProjection(t, db, tc.adopted, tc.want)
			if tc.name == "partial ignores newer history" || tc.name == "pending admission is not last persisted result" {
				sub, err := NewSubscriptionRepository(db).GetByID(context.Background(), "s")
				if err != nil || sub.LastAttempt == nil || sub.LastAttempt.FetchID != "failed" || sub.LastAttempt.HTTPStatus != 502 || sub.LastAttempt.ReasonCode != "http_error" || sub.LastRefreshOutcome == nil || *sub.LastRefreshOutcome != domain.FetchOutcomeFailed {
					t.Fatalf("persisted last-attempt pointer lost to timestamps: %+v err=%v", sub, err)
				}
			}
		})
	}
}

func TestAdoptedSnapshotCorruptionIsDiagnosedWithoutRepair(t *testing.T) {
	for _, mutation := range []string{
		`UPDATE subscription_current_state SET applied_payload_id=NULL`,
		`UPDATE subscription_current_state SET applied_fetch_id=NULL`,
		`UPDATE subscription_current_state SET applied_fetch_id='missing'`,
		`UPDATE subscription_current_state SET applied_fetch_id='failed'`,
		`UPDATE subscription_current_state SET last_attempt_fetch_id='missing'`,
		`UPDATE subscription_payloads SET fetch_id='fa' WHERE id='pb'`,
		`UPDATE subscription_fetches SET source_revision='foreign' WHERE id='fb'`,
		`UPDATE subscription_payloads SET subscription_id='other' WHERE id='pb'`,
		`UPDATE subscription_fetches SET subscription_id='other' WHERE id='fb'`,
		`UPDATE subscription_fetches SET subscription_id='other' WHERE id='failed'`,
		`UPDATE node_sources SET last_seen_fetch_id='failed' WHERE node_logical_id='b'; UPDATE subscription_fetches SET subscription_id='other' WHERE id='failed'; UPDATE subscription_current_state SET last_attempt_fetch_id=NULL`,
		`UPDATE subscription_entries SET subscription_id='other' WHERE id='eb'`,
		`DELETE FROM subscription_current_state; INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES('ambiguous','s','fb','synthetic',X'','now')`,
	} {
		t.Run(mutation, func(t *testing.T) {
			db := seedAdoptedSnapshotFixture(t)
			snapshotExec(t, db, `INSERT INTO subscriptions(id,name,source_url_secret_ref,revision,created_at,updated_at) VALUES('other','Other','secret://synthetic','foreign','now','now')`)
			// Broken-schema/storage probes are isolated from all normal sealed
			// fixtures. FK OFF alone does not disable ownership triggers.
			if strings.Contains(mutation, "UPDATE subscription_entries SET subscription_id") {
				snapshotExec(t, db, `DROP TRIGGER subscription_entry_current_source_update`)
			}
			if strings.Contains(mutation, "'ambiguous'") {
				snapshotExec(t, db, `DROP INDEX idx_subscription_single_payload`)
			}
			snapshotExec(t, db, `PRAGMA foreign_keys=OFF`)
			snapshotExec(t, db, mutation)
			snapshotExec(t, db, `PRAGMA foreign_keys=ON`)
			for _, read := range []func() error{
				func() error { _, err := NewSubscriptionRepository(db).GetByID(context.Background(), "s"); return err },
				func() error {
					_, _, err := NewSubscriptionRepository(db).List(context.Background(), domain.SubscriptionFilter{})
					return err
				},
				func() error {
					_, _, err := NewNodeRepository(db).List(context.Background(), domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions})
					return err
				},
				func() error {
					_, err := NewConsistentFactsLoader(db).LoadConsistentFacts(context.Background(), "", domain.TargetMihomo, time.Now())
					return err
				},
			} {
				err := read()
				de, ok := domain.AsDomainError(err)
				if !ok || de.Code != "subscription_snapshot_inconsistent" || de.Details["subscription_id"] != "s" || de.Details["reference"] == "" {
					t.Fatalf("corruption returned no located diagnostic: %v", err)
				}
			}
			// The bad pointer must survive read failure; never read-time cleanup.
			var exists int
			if err := db.QueryRow(`SELECT COUNT(*) FROM subscriptions WHERE id='s'`).Scan(&exists); err != nil || exists != 1 {
				t.Fatal("read mutated subscription")
			}
		})
	}
}

func TestAdoptedSnapshotDisabledClassificationAndManualMembership(t *testing.T) {
	db := seedAdoptedSnapshotFixture(t)
	snapshotExec(t, db, `INSERT INTO subscriptions(id,name,source_url_secret_ref,enabled,revision,created_at,updated_at) VALUES('disabled','Disabled','secret://synthetic',0,'original','now','now');
 INSERT INTO subscription_fetches(id,subscription_id,started_at,outcome,nodes_parsed,nodes_valid) VALUES('fd','disabled','now','success',1,1);
 INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES('pd','disabled','fd','synthetic',X'','now');
 INSERT INTO subscription_current_state(subscription_id,source_revision,applied_fetch_id,applied_payload_id) VALUES('disabled','original','fd','pd');
 INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES('b','disabled','fd');
 INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,override_anchor,raw_name,protocol,entry_kind,node_logical_id,created_at)
 VALUES('ed','pd','disabled',0,'d','d','b','ss','notice','b','now');`)
	// A disabled notice cannot exclude an enabled proxy.
	assertSnapshotProjection(t, db, "fb", []string{"b"})
	snapshotExec(t, db, `UPDATE subscription_entries SET entry_kind='notice' WHERE payload_id='pb';
 INSERT INTO subscription_entry_overrides(subscription_id,override_anchor,user_kind_override,override_reason,override_at,actor_ref) VALUES('disabled','d','proxy','synthetic','2026-12-03T00:00:00Z','test');`)
	// Nor can a disabled explicit proxy rescue an enabled notice.
	assertSnapshotProjection(t, db, "fb", []string{})
	snapshotExec(t, db, `INSERT INTO node_source_history(id,node_logical_id,source_identity,source_label,connection_revision,relation_state,cause,evidence_kind,evidence_key,created_at)
 VALUES('manual','a','manual:a','Manual',1,'verified','manual_confirmed','manual','manual','now')`)
	nodes, _, err := NewNodeRepository(db).List(context.Background(), domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions})
	if err != nil || !reflect.DeepEqual(snapshotNodeIDs(nodes), []string{"a"}) {
		t.Fatalf("manual membership lost: %v %v", snapshotNodeIDs(nodes), err)
	}
	sub, err := NewSubscriptionRepository(db).GetByID(context.Background(), "disabled")
	if err != nil || sub.NodeCount != 0 || sub.SourceNodeCount != 1 {
		t.Fatalf("disabled source vs enabled count: %+v err=%v", sub, err)
	}
}

// A barrier inside a real constituent query, never replacing the list/facts
// entry. The initial COUNT/revision Scan pins the WAL snapshot before a writer
// changes generation, row count and metadata on a separate connection pool.
type snapshotBarrierReader struct {
	readQuery
	once        sync.Once
	write       func()
	sourceReads int
	probeReads  int
}

func (r *snapshotBarrierReader) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if r.write != nil {
		r.once.Do(r.write)
	}
	if strings.Contains(query, "SELECT ns.node_logical_id, ns.subscription_id, ns.last_seen_fetch_id") {
		r.sourceReads++
	}
	if strings.Contains(query, "FROM probe_observations po") {
		r.probeReads++
	}
	return r.readQuery.QueryContext(ctx, query, args...)
}

func openSnapshotWriter(t *testing.T, db *sql.DB) *sql.DB {
	t.Helper()
	var seq int
	var name, path string
	if err := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	writer, err := Open(DefaultConfig(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writer.Close() })
	return writer
}

func TestSubscriptionListMetadataUsesCountSnapshot(t *testing.T) {
	db := seedAdoptedSnapshotFixture(t)
	writer := openSnapshotWriter(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	reader := &snapshotBarrierReader{readQuery: tx, write: func() {
		replaceSnapshotFixtureWithA(t, writer, false)
		snapshotExec(t, writer, `UPDATE subscriptions SET name='After';
 INSERT INTO subscriptions(id,name,source_url_secret_ref,revision,created_at,updated_at) VALUES('late','Late','secret://synthetic','new','now','now')`)
	}}
	items, total, err := listSubscriptionsInSnapshot(ctx, reader, domain.SubscriptionFilter{})
	if err != nil || total != 1 || len(items) != 1 || items[0].Name != "Before" || items[0].AppliedSnapshot.FetchID != "fb" || items[0].LastAttempt.FetchID != "failed" || items[0].NodeCount != 1 {
		t.Fatalf("mixed subscription snapshot: total=%d items=%+v err=%v", total, items, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	items, total, err = NewSubscriptionRepository(db).List(ctx, domain.SubscriptionFilter{})
	if err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("next read did not see writer: total=%d err=%v", total, err)
	}
	for _, sub := range items {
		if sub.ID == "s" && (sub.Name != "After" || sub.AppliedSnapshot.FetchID != "fa" || sub.LastAttempt.FetchID != "fa") {
			t.Fatalf("new generation metadata not visible: %+v", sub)
		}
	}
}

func TestNodePageUsesCountSnapshot(t *testing.T) {
	db := seedAdoptedSnapshotFixture(t)
	writer := openSnapshotWriter(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := beginInventoryRead(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	reader := &snapshotBarrierReader{readQuery: tx, write: func() {
		replaceSnapshotFixtureWithA(t, writer, true)
	}}
	filter := domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions}
	nodes, total, err := listNodePageWith(ctx, reader, filter)
	if err != nil || total != 1 || !reflect.DeepEqual(snapshotNodeIDs(nodes), []string{"b"}) {
		t.Fatalf("mixed count/page: nodes=%v total=%d err=%v", snapshotNodeIDs(nodes), total, err)
	}
	tx.Rollback()
	nodes, total, err = NewNodeRepository(db).List(ctx, filter)
	if err != nil || total != 2 || !reflect.DeepEqual(snapshotNodeIDs(nodes), []string{"a", "b"}) {
		t.Fatalf("new page invisible: nodes=%v total=%d err=%v", snapshotNodeIDs(nodes), total, err)
	}
}

func TestPreviewFactsCompleteBatchedDependenciesAndSnapshot(t *testing.T) {
	db := seedAdoptedSnapshotFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	for i := range 100 {
		id := fmt.Sprintf("extra-%03d", i)
		if err := NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}}); err != nil {
			t.Fatal(err)
		}
		snapshotExec(t, db, `INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES(?,'s','fb')`, id)
		snapshotExec(t, db, `INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,override_anchor,raw_name,protocol,entry_kind,node_logical_id,created_at)
 VALUES(?,'pb','s',?,?,?,?,'ss','proxy',?,'2026-12-02T00:00:00Z')`, "entry-"+id, i+2, id, id, id, id)
	}
	snapshotExec(t, db, `UPDATE subscription_fetches SET nodes_parsed=103,nodes_valid=101 WHERE id='fb'`)
	requireAppliedFixtureRelations(t, db)
	if err := NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: "preview-probe", IdempotencyKey: "preview-probe", State: domain.ProbeRunStateSucceeded, DeadlineAt: now}); err != nil {
		t.Fatal(err)
	}
	revision := int64(1)
	if err := NewProbeObservationRepository(db).Create(ctx, &domain.ProbeObservation{ID: "preview-obs", ProbeRunID: "preview-probe", NodeLogicalID: "b", Kind: domain.ProbeKindSpeed, Verdict: domain.VerdictAvailable, ConnectionRevision: &revision, ObservedAt: now}); err != nil {
		t.Fatal(err)
	}
	loader := NewConsistentFactsLoader(db)
	previewLoader, ok := loader.(domain.PreviewFactsLoader)
	if !ok {
		t.Fatal("SQLite loader does not implement PreviewFactsLoader")
	}
	live, err := loader.LoadConsistentFacts(ctx, "", domain.TargetMihomo, now)
	if err != nil || len(live.NodeSources) != 0 || len(live.LatestObservations) != 0 {
		t.Fatalf("live unconditionally loaded draft dependencies: %+v err=%v", live, err)
	}
	preview, err := previewLoader.LoadPreviewFacts(ctx, "", domain.TargetMihomo, now)
	if err != nil || len(preview.NodeSources) != 101 || preview.LatestObservations["b"][domain.ProbeKindSpeed].ID != "preview-obs" {
		t.Fatalf("public preview incomplete: err=%v", err)
	}
	writer := openSnapshotWriter(t, db)
	tx, err := beginInventoryRead(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	reader := &snapshotBarrierReader{readQuery: tx, write: func() {
		replaceSnapshotFixtureWithA(t, writer, false)
		snapshotExec(t, writer, `UPDATE probe_observations SET verdict='error' WHERE id='preview-obs'`)
	}}
	facts, err := loadFactsInSnapshot(ctx, reader, "", domain.TargetMihomo, now, true)
	if err != nil || len(factsNodes(facts)) != 101 || len(facts.NodeSources) != 101 || facts.NodeSources["b"][0].LastSeenFetchID != "fb" || facts.LatestObservations["b"][domain.ProbeKindSpeed].Verdict != domain.VerdictAvailable || reader.sourceReads != 2 || reader.probeReads != 2 {
		t.Fatalf("mixed/N+1 preview snapshot: sourceReads=%d probeReads=%d err=%v", reader.sourceReads, reader.probeReads, err)
	}
	tx.Rollback()
	requireAppliedFixtureRelations(t, db)
	next, err := previewLoader.LoadPreviewFacts(ctx, "", domain.TargetMihomo, now)
	if err != nil || !reflect.DeepEqual(snapshotNodeIDs(factsNodes(next)), []string{"a"}) || len(next.NodeSources["a"]) != 1 || next.NodeSources["a"][0].LastSeenFetchID != "fa" {
		t.Fatalf("next preview did not read complete new generation: err=%v", err)
	}
}

func TestFetchDiagnosticFieldsRoundTripAndUnknown(t *testing.T) {
	db := seedAdoptedSnapshotFixture(t)
	ctx := context.Background()
	started := time.Date(2026, 12, 5, 0, 0, 0, 123, time.UTC)
	finished := started.Add(time.Second)
	count := 0
	sourceRevision := "recorded-source-revision"
	fetch := &domain.SubscriptionFetch{ID: "roundtrip", SubscriptionID: "s", SourceRevision: &sourceRevision, StartedAt: started, FinishedAt: &finished, Outcome: domain.FetchOutcomeFailed, ReasonCode: "http_error", HTTPStatus: 503, NodesRejected: &count, NodesFiltered: &count, NodesNotices: &count, NodesConflicts: &count}
	repo := NewSubscriptionFetchRepository(db)
	if err := repo.Create(ctx, fetch); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByID(ctx, fetch.ID)
	if err != nil || got.SourceRevision == nil || *got.SourceRevision != sourceRevision || got.ReasonCode != fetch.ReasonCode || got.HTTPStatus != 503 || !got.StartedAt.Equal(started) || got.NodesRejected == nil || *got.NodesRejected != 0 {
		t.Fatalf("Get roundtrip=%+v err=%v", got, err)
	}
	items, err := repo.ListBySubscription(ctx, "s", 1)
	if err != nil || len(items) != 1 || items[0].ID != fetch.ID || items[0].SourceRevision == nil || *items[0].SourceRevision != sourceRevision || items[0].ReasonCode != "http_error" || items[0].HTTPStatus != 503 {
		t.Fatalf("List roundtrip=%+v err=%v", items, err)
	}
	rawJSON, err := json.Marshal(got)
	if err != nil || strings.Contains(string(rawJSON), "source_revision") || strings.Contains(string(rawJSON), sourceRevision) {
		t.Fatalf("internal source revision exposed in fetch JSON: err=%v", err)
	}
	var storedSourceRevision sql.NullString
	if err := db.QueryRow(`SELECT source_revision FROM subscription_fetches WHERE id='roundtrip'`).Scan(&storedSourceRevision); err != nil || !storedSourceRevision.Valid || storedSourceRevision.String != sourceRevision {
		t.Fatalf("Create did not persist source revision: %+v err=%v", storedSourceRevision, err)
	}
	unknownStarted := started.AddDate(0, 0, 1)
	unknownFinished := unknownStarted.Add(time.Second)
	if err := repo.Create(ctx, &domain.SubscriptionFetch{ID: "unknown", SubscriptionID: "s", StartedAt: unknownStarted, FinishedAt: &unknownFinished, Outcome: domain.FetchOutcomeFailed}); err != nil {
		t.Fatal(err)
	}
	snapshotExec(t, db, `UPDATE subscription_current_state SET last_attempt_fetch_id='unknown'`)
	if err := db.QueryRow(`SELECT source_revision FROM subscription_fetches WHERE id='unknown'`).Scan(&storedSourceRevision); err != nil || storedSourceRevision.Valid {
		t.Fatalf("nil source revision was not SQL NULL: %+v err=%v", storedSourceRevision, err)
	}
	got, err = repo.GetByID(ctx, "unknown")
	if err != nil || got.SourceRevision != nil || got.NodesRejected != nil || got.NodesFiltered != nil || got.NodesNotices != nil || got.NodesConflicts != nil || got.ReasonCode != "" || got.HTTPStatus != 0 {
		t.Fatalf("unknown facts were fabricated: %+v err=%v", got, err)
	}
	items, err = repo.ListBySubscription(ctx, "s", 1)
	if err != nil || len(items) != 1 || items[0].ID != "unknown" || items[0].SourceRevision != nil {
		t.Fatalf("List fabricated unknown source revision: %+v err=%v", items, err)
	}
	sub, err := NewSubscriptionRepository(db).GetByID(ctx, "s")
	if err != nil || sub.LastAttempt == nil || sub.LastAttempt.SourceRevision != nil {
		t.Fatalf("unknown source revision fabricated: %+v err=%v", sub, err)
	}
}
