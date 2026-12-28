package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"clash-sub-parser/migrations"
)

func migration48Count(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()
	var got int
	if err := db.QueryRow(query).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%q = %d, want %d", query, got, want)
	}
}

func migration48Healthy(t *testing.T, db *sql.DB) {
	t.Helper()
	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity_check = %q, err = %v", integrity, err)
	}
	migration48Count(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
}

func seedMigration47(t *testing.T, cfg Config) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 47); err != nil {
		t.Fatal(err)
	}
	seedReceiptSubscription(t, db, "source")
	if _, err := db.Exec(`
		INSERT INTO subscription_fetches(id,subscription_id,started_at,outcome,nodes_parsed,nodes_valid)
		VALUES('fetch','source','2026-12-01T00:00:00Z','success',1,1);
		INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at)
		VALUES('current','source','fetch','digest-current',x'','2026-12-01T00:00:00Z');
		INSERT INTO nodes(logical_id,protocol,display_name,server,port,config_json,active,connection_revision,created_at,updated_at)
		VALUES('node','ss','Synthetic','192.0.2.1',8388,'{}',1,1,'2026-12-01T00:00:00Z','2026-12-01T00:00:00Z');
		INSERT INTO subscription_links(id,target,token,token_hash,state,created_at,updated_at)
		VALUES('live','mihomo','live-token','live-hash','active','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z');
		INSERT INTO publications(id,target,snapshot_digest,token_hash,state,created_at,content,manifest_json) VALUES
		('pub-active','mihomo','snap-a','hash-a','active','2026-12-01T00:00:00Z',x'7b7d','{}'),
		('pub-draft','mihomo','snap-b','draft:pub-draft','draft','2026-12-01T00:00:00Z',x'','{}'),
		('pub-failed','mihomo','snap-c','draft_failed:pub-failed','draft','2026-12-01T00:00:00Z',x'','{}'),
		('pub-revoked','mihomo','snap-d','hash-d','revoked','2026-12-01T00:00:00Z',x'','{}')`); err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		id, kind    string
		pinned, ref bool
	}{
		{"pub-only", "publication", false, false},
		{"exclusive", "payload_origin", false, true},
		{"pinned", "publication", true, true},
		{"current", "publication", false, true},
		{"provenance", "payload_origin", false, true},
		{"unknown", "legacy", false, true},
		{"unrelated", "payload_origin", false, false},
	}
	for _, row := range rows {
		if _, err := db.Exec(`INSERT INTO subscription_payload_evidence
			(payload_id,subscription_id,source_identity,fetch_id,content_digest,original_created_at,captured_at,http_status,evidence_kind,quality,pinned)
			VALUES(?,'source','sub:source','fetch',?,'2026-12-01T00:00:00Z','2026-12-01T00:00:00Z',200,?,'observed',?)`, row.id, "digest-"+row.id, row.kind, row.pinned); err != nil {
			t.Fatal(err)
		}
		if row.ref {
			if _, err := db.Exec(`INSERT INTO publication_payload_refs(publication_id,payload_id) VALUES('pub-active',?)`, row.id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.Exec(`INSERT INTO node_connection_provenance(node_logical_id,connection_revision,origin_payload_id,created_at) VALUES('node',1,'provenance','2026-12-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
}

const migration48Objects = `SELECT COUNT(*) FROM sqlite_schema WHERE name IN ('publications','publication_payload_refs','idx_publications_target','idx_publications_state','idx_pub_payload_refs_payload')`

func migration48AssertRetained(t *testing.T, db *sql.DB) {
	t.Helper()
	migration48Count(t, db, `SELECT COUNT(*) FROM subscriptions WHERE id='source'`, 1)
	migration48Count(t, db, `SELECT COUNT(*) FROM subscription_fetches WHERE id='fetch'`, 1)
	migration48Count(t, db, `SELECT COUNT(*) FROM subscription_payloads WHERE id='current'`, 1)
	migration48Count(t, db, `SELECT COUNT(*) FROM nodes WHERE logical_id='node'`, 1)
	migration48Count(t, db, `SELECT COUNT(*) FROM subscription_links WHERE id='live' AND state='active' AND token='live-token' AND token_hash='live-hash'`, 1)
	migration48Count(t, db, `SELECT COUNT(*) FROM node_connection_provenance WHERE origin_payload_id='provenance'`, 1)
	migration48Count(t, db, `SELECT COUNT(*) FROM subscription_payload_evidence`, 5)
	migration48Count(t, db, `SELECT COUNT(*) FROM subscription_payload_evidence WHERE payload_id IN ('pub-only','exclusive')`, 0)
	migration48Count(t, db, `SELECT COUNT(*) FROM subscription_payload_evidence WHERE payload_id='pinned' AND pinned=1 AND evidence_kind='publication'`, 1)
	migration48Count(t, db, `SELECT COUNT(*) FROM subscription_payload_evidence WHERE payload_id='unknown' AND evidence_kind='legacy'`, 1)
}

func TestMigration48FreshAndUpgradeReopen(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		seed bool
	}{
		{"blank", false},
		{"upgrade47", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig(filepath.Join(t.TempDir(), "store.db"))
			if tc.seed {
				seedMigration47(t, cfg)
			}
			for pass := range 2 {
				db, err := OpenAndMigrate(ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				if err := CheckSubscriptionStorageReady(ctx, db); err != nil {
					t.Fatal(err)
				}
				migration48Count(t, db, migration48Objects, 0)
				migration48Count(t, db, `SELECT MAX(version) FROM schema_migrations`, 48)
				migration48Healthy(t, db)
				if tc.seed {
					migration48AssertRetained(t, db)
				} else {
					migration48Count(t, db, `SELECT COUNT(*) FROM subscription_payload_evidence`, 0)
				}
				if pass == 0 {
					if _, err := db.Exec(`UPDATE schema_migrations SET applied_at='sentinel' WHERE version=48`); err != nil {
						t.Fatal(err)
					}
				} else {
					migration48Count(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=48 AND applied_at='sentinel'`, 1)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestMigration48Rollback(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig(filepath.Join(t.TempDir(), "store.db"))
	seedMigration47(t, cfg)
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER migration48_fail BEFORE INSERT ON schema_migrations WHEN NEW.version=48 BEGIN SELECT RAISE(ABORT,'forced version failure'); END`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	failed, err := OpenAndMigrate(ctx, cfg)
	if failed != nil {
		_ = failed.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "forced version failure") {
		t.Fatalf("OpenAndMigrate error = %v", err)
	}
	db, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migration48Count(t, db, `SELECT MAX(version) FROM schema_migrations`, 47)
	migration48Count(t, db, migration48Objects, 5)
	migration48Count(t, db, `SELECT COUNT(*) FROM publications`, 4)
	migration48Count(t, db, `SELECT COUNT(*) FROM publication_payload_refs`, 5)
	migration48Count(t, db, `SELECT COUNT(*) FROM subscription_payload_evidence`, 7)
	migration48Healthy(t, db)
}

func TestMigration48RejectsResidualSchemaAndFutureVersion(t *testing.T) {
	for _, version := range []int{48, 49} {
		cfg := DefaultConfig(filepath.Join(t.TempDir(), "store.db"))
		seedMigration47(t, cfg)
		db, err := Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations(version,name,applied_at) VALUES(?,'forced','2026-12-01T00:00:00Z')`, version); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db, err = OpenAndMigrate(context.Background(), cfg)
		if db != nil {
			_ = db.Close()
		}
		if err == nil {
			t.Fatalf("invalid schema %d was accepted", version)
		}
	}
}
