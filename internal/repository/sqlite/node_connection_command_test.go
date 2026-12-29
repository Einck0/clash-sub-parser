package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/migrations"
)

func connectionSnapshot(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	result := map[string]string{}
	for _, table := range []string{"nodes", "node_overrides", "node_connection_heads", "node_connection_versions", "node_connection_provenance", "subscription_payload_evidence", "audit_events", "group_edges"} {
		_, digest, err := digestCompactionTable(context.Background(), tx, table)
		if err != nil {
			t.Fatal(err)
		}
		result[table] = digest
	}
	return result
}
func assertConnectionSnapshot(t *testing.T, db *sql.DB, want map[string]string) {
	t.Helper()
	got := connectionSnapshot(t, db)
	for table, digest := range want {
		if got[table] != digest {
			t.Errorf("partial connection commit in %s", table)
		}
	}
}
func makeConnectionCommand(t *testing.T, db *sql.DB) domain.NodeConnectionCommand {
	t.Helper()
	base, err := NewNodeRepository(db).GetByLogicalID(context.Background(), "reset-node")
	if err != nil {
		t.Fatal(err)
	}
	candidate := *base
	candidate.Server = "192.0.2.2"
	return domain.NodeConnectionCommand{Expected: *base, Candidate: candidate, Overrides: map[string]string{"server": `"192.0.2.2"`}, Audit: &domain.AuditEvent{ID: "connection-audit", ActorKind: domain.ActorKindAdmin, RequestID: "synthetic", Action: "node.connection.update", Result: domain.AuditResultSuccess, RedactedSummary: "synthetic connection edit"}}
}

func TestNodeConnectionCommand_RollsBackEveryBoundary(t *testing.T) {
	for _, tc := range []struct{ name, ddl string }{
		{"override", `CREATE TRIGGER injected BEFORE INSERT ON node_overrides BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"version", `CREATE TRIGGER injected BEFORE INSERT ON node_connection_versions BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"head", `CREATE TRIGGER injected BEFORE UPDATE ON node_connection_heads WHEN NEW.connection_revision!=OLD.connection_revision BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"effective", `CREATE TRIGGER injected BEFORE UPDATE ON nodes BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"prune", `CREATE TRIGGER injected BEFORE DELETE ON node_connection_versions BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"audit", `CREATE TRIGGER injected BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT,'injected'); END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			populateSampleData(t, db)
			cmd := makeConnectionCommand(t, db)
			before := connectionSnapshot(t, db)
			resetExec(t, db, tc.ddl)
			if _, err := NewNodeConnectionCommandRepository(db).UpdateConnection(context.Background(), cmd); err == nil {
				t.Fatal("expected injected failure")
			}
			assertConnectionSnapshot(t, db, before)
		})
	}
}

func TestNodeConnectionCommand_CanonicalAndHealthRevision(t *testing.T) {
	db := setupTestDB(t)
	populateSampleData(t, db)
	ctx := context.Background()
	repo := NewNodeConnectionCommandRepository(db)
	cmd := makeConnectionCommand(t, db)
	cmd.Candidate = cmd.Expected
	cmd.Candidate.DisplayName = "Renamed"
	cmd.Candidate.Credentials.Transport = map[string]string{"path": "/one", "network": "ws"}
	cmd.Overrides = nil
	node, err := repo.UpdateConnection(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if node.ConnectionRevision != 1 {
		t.Fatalf("rename/JSON ordering bumped revision: %+v", node)
	}
	var revision int
	if err := db.QueryRow(`SELECT connection_revision FROM probe_observations`).Scan(&revision); err != nil || revision != 1 {
		t.Fatalf("rename lost valid observation: %d %v", revision, err)
	}
	// The same semantic base cannot overwrite a concurrent same-revision rename.
	if _, err := repo.UpdateConnection(ctx, cmd); err == nil {
		t.Fatal("stale name overwrote edit")
	} else if domainErr, ok := err.(*domain.DomainError); !ok || domainErr.Code != "node_connection_conflict" {
		t.Fatalf("stale rename returned %T %v; want node_connection_conflict", err, err)
	}
	current, err := NewNodeRepository(db).GetByLogicalID(ctx, "reset-node")
	if err != nil || current.DisplayName != "Renamed" || current.ConnectionRevision != 1 {
		t.Fatalf("stale rename mutated current node: %+v err=%v", current, err)
	}
	cmd = makeConnectionCommand(t, db)
	cmd.Audit.ID = "second-audit"
	node, err = repo.UpdateConnection(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if node.ConnectionRevision != 2 {
		t.Fatalf("real edit revision=%d", node.ConnectionRevision)
	}
	var head, nodesRevision, currentHealthy int
	if err := db.QueryRow(`SELECT h.connection_revision,n.connection_revision,(SELECT COUNT(*) FROM probe_observations o WHERE o.node_logical_id=n.logical_id AND o.connection_revision=h.connection_revision AND o.verdict='healthy') FROM nodes n JOIN node_connection_heads h ON h.logical_id=n.logical_id`).Scan(&head, &nodesRevision, &currentHealthy); err != nil {
		t.Fatal(err)
	}
	if head != 2 || nodesRevision != 2 || currentHealthy != 0 {
		t.Fatalf("head/health not current: %d/%d/%d", head, nodesRevision, currentHealthy)
	}
	if resetCount(t, db, "node_connection_versions") != 1 || resetCount(t, db, "group_edges") != 2 || resetCount(t, db, "probe_observations") != 1 {
		t.Fatal("retention, policy edges or observation audit changed")
	}
}

func TestNodeConnectionCommand_ExplicitSameValueOverride(t *testing.T) {
	db := setupTestDB(t)
	populateSampleData(t, db)
	cmd := makeConnectionCommand(t, db)
	cmd.Candidate = cmd.Expected
	cmd.Overrides = map[string]string{"server": `"192.0.2.1"`}
	node, err := NewNodeConnectionCommandRepository(db).UpdateConnection(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	var serverOverride string
	if err := db.QueryRow(`SELECT override_value_json FROM node_overrides WHERE node_logical_id='reset-node' AND field_path='server'`).Scan(&serverOverride); err != nil {
		t.Fatal(err)
	}
	if node.ConnectionRevision != 1 || serverOverride != `"192.0.2.1"` {
		t.Fatalf("same-value explicit override: %+v", node)
	}
}

func TestNodeConnectionCommand_CrossInstanceSameBase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "synthetic.db")
	db1, err := Open(DefaultConfig(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db1.Close()
	if err := NewMigrationRunner(db1, migrations.FS).Run(ctx); err != nil {
		t.Fatal(err)
	}
	populateSampleData(t, db1)
	db2, err := Open(DefaultConfig(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	a := makeConnectionCommand(t, db1)
	b := makeConnectionCommand(t, db2)
	b.Candidate.Server = "192.0.2.3"
	b.Overrides = map[string]string{"server": `"192.0.2.3"`}
	b.Audit.ID = "other-audit"
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, job := range []struct {
		db  *sql.DB
		cmd domain.NodeConnectionCommand
	}{{db1, a}, {db2, b}} {
		go func(db *sql.DB, cmd domain.NodeConnectionCommand) {
			<-start
			_, err := NewNodeConnectionCommandRepository(db).UpdateConnection(ctx, cmd)
			results <- err
		}(job.db, job.cmd)
	}
	close(start)
	successes, conflicts := 0, 0
	for i := 0; i < 2; i++ {
		err := <-results
		if err == nil {
			successes++
		} else if e, ok := err.(*domain.DomainError); ok && e.Code == "node_connection_conflict" {
			conflicts++
		} else {
			t.Fatalf("unexpected concurrent result: %T %v", err, err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("winners/conflicts %d/%d", successes, conflicts)
	}
	if resetCount(t, db1, "audit_events") != 1 || resetCount(t, db1, "node_connection_versions") != 1 {
		t.Fatal("losing transaction persisted state")
	}
}
