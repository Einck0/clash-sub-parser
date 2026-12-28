package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/migrations"
)

// Query through the real transaction while counting batch boundaries and
// failing a selected database read, not replacing the evidence-loading entry.
type countedEvidenceReader struct {
	tx      *sql.Tx
	calls   int
	failAt  int
	maxArgs int
}

func (r *countedEvidenceReader) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.calls++
	if len(args) > r.maxArgs {
		r.maxArgs = len(args)
	}
	if r.calls == r.failAt {
		return nil, errors.New("synthetic evidence query failure")
	}
	return r.tx.QueryContext(ctx, query, args...)
}

func seedEvidenceNodes(t *testing.T, db *sql.DB, count int) []domain.Node {
	t.Helper()
	ctx := context.Background()
	nodes := make([]domain.Node, 0, count)
	if err := WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		for i := range count {
			id, payload := fmt.Sprintf("node-%03d", i), fmt.Sprintf("origin-%03d", i)
			if _, err := tx.ExecContext(ctx, `INSERT INTO nodes(logical_id,protocol,display_name,server,port,config_json,active,connection_revision,created_at,updated_at)
				VALUES(?,'ss','Synthetic','192.0.2.1',8388,'{}',1,1,'2026-12-01T00:00:00Z','2026-12-01T00:00:00Z')`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_payload_evidence
				(payload_id,subscription_id,source_identity,fetch_id,content_digest,original_created_at,captured_at,http_status,evidence_kind,quality,pinned)
				VALUES (?,NULL,'deleted:synthetic','synthetic-fetch','synthetic-digest','2026-12-01T00:00:00Z','2026-12-02T00:00:00Z',200,'payload_origin','observed',0)`, payload); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO node_connection_provenance VALUES(?,1,?,'2026-12-01T00:00:00Z')`, id, payload); err != nil {
				return err
			}
			nodes = append(nodes, domain.Node{LogicalID: id, ConnectionRevision: 1})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return nodes
}

func TestNodePayloadEvidenceBatchBoundariesDuplicatesAndErrors(t *testing.T) {
	db := newRefreshReceiptTestDB(t)
	nodes := seedEvidenceNodes(t, db, evidenceBatchSize+1)
	ctx := context.Background()
	for _, size := range []int{0, 1, evidenceBatchSize, evidenceBatchSize + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			reader := &countedEvidenceReader{tx: tx}
			// Duplicate the full input across a batch boundary.
			input := append(append([]domain.Node{}, nodes[:size]...), nodes[:size]...)
			got, err := loadNodePayloadEvidence(ctx, reader, input)
			if err != nil || len(got) != size || reader.calls != (size+evidenceBatchSize-1)/evidenceBatchSize || reader.maxArgs > evidenceBatchSize*2 {
				t.Fatalf("size=%d origins=%d calls=%d args=%d err=%v", size, len(got), reader.calls, reader.maxArgs, err)
			}
			for _, node := range nodes[:size] {
				if len(got[node.LogicalID]) != 1 || got[node.LogicalID][0].SubscriptionID != "" {
					t.Fatalf("duplicate or lost deleted-source origin: %+v", got[node.LogicalID])
				}
			}
		})
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	reader := &countedEvidenceReader{tx: tx, failAt: 2}
	if got, err := loadNodePayloadEvidence(ctx, reader, nodes); err == nil || got != nil || reader.calls != 2 {
		t.Fatalf("second batch error exposed partial evidence: got=%v calls=%d err=%v", got, reader.calls, err)
	}
}

func TestNodePayloadEvidenceCurrentOriginAndArchivedDuplicate(t *testing.T) {
	db := newRefreshReceiptTestDB(t)
	nodes := seedEvidenceNodes(t, db, 1)
	seedReceiptSubscription(t, db, "source")
	// Revision one has both an archived origin and an entry pointer to the
	// same payload. Revision two has only the current-entry origin.
	for _, query := range []string{
		`INSERT INTO subscription_fetches(id,subscription_id,started_at,outcome,nodes_parsed,nodes_valid) VALUES('fetch','source','2026-12-01T00:00:00Z','success',1,1)`,
		`INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES('origin-000','source','fetch','synthetic-digest',x'','2026-12-01T00:00:00Z')`,
		`INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,raw_name,protocol,entry_kind,node_logical_id,created_at) VALUES('entry','origin-000','source',0,'key','Synthetic','ss','proxy','node-000','2026-12-01T00:00:00Z')`,
		`INSERT INTO node_connection_versions(node_logical_id,connection_revision,effective_config_json,config_fingerprint,source_entry_id,created_at) VALUES('node-000',1,'{}','fp','entry','2026-12-01T00:00:00Z'),('node-000',2,'{}','fp2','entry','2026-12-01T00:00:00Z')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	got, err := loadNodePayloadEvidence(ctx, tx, nodes)
	if err != nil || len(got["node-000"]) != 1 || got["node-000"][0].CapturedAt != "2026-12-02T00:00:00Z" {
		t.Fatalf("duplicate origin lost original captured evidence: %+v %v", got, err)
	}
	got, err = loadNodePayloadEvidence(ctx, tx, []domain.Node{{LogicalID: "node-000", ConnectionRevision: 2}})
	if err != nil || len(got["node-000"]) != 1 || got["node-000"][0].SubscriptionID != "source" || got["node-000"][0].CapturedAt != "2026-12-01T00:00:00Z" {
		t.Fatalf("current-entry origin missing: %+v %v", got, err)
	}
}

func TestNodePayloadEvidenceUsesExactRevisionAndOneSnapshot(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig(filepath.Join(t.TempDir(), "evidence.db"))
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := NewMigrationRunner(db, migrations.FS).Run(ctx); err != nil {
		t.Fatal(err)
	}
	nodes := seedEvidenceNodes(t, db, 1)
	writer, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Loading the node establishes the same WAL snapshot used by evidence.
	var node domain.Node
	if err := tx.QueryRowContext(ctx, `SELECT logical_id,connection_revision FROM nodes WHERE logical_id=?`, nodes[0].LogicalID).Scan(&node.LogicalID, &node.ConnectionRevision); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.ExecContext(ctx, `UPDATE nodes SET connection_revision=2; UPDATE subscription_payload_evidence SET quality='unknown'`); err != nil {
		t.Fatal(err)
	}
	got, err := loadNodePayloadEvidence(ctx, tx, []domain.Node{node})
	if err != nil || len(got[node.LogicalID]) != 1 || got[node.LogicalID][0].Quality != "observed" {
		t.Fatalf("evidence crossed the node snapshot: %+v %v", got, err)
	}
	// A newer revision with no real origin must remain unknown, not inherit
	// either the previous revision's origin or a latest current entry.
	got, err = loadNodePayloadEvidence(ctx, tx, []domain.Node{{LogicalID: node.LogicalID, ConnectionRevision: 2}})
	if err != nil || len(got) != 0 {
		t.Fatalf("missing origin was fabricated from an older revision: %+v %v", got, err)
	}
}
