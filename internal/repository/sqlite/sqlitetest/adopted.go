package sqlitetest

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// AdoptSourceFixture closes an explicitly chosen test generation. It does not
// select a latest fetch: the caller names the actual applied fetch. Existing
// notice entries are retained, missing proxy entries follow that fetch's source
// members, and the real one-payload/entry-ownership constraints stay enabled.
func AdoptSourceFixture(t testing.TB, db *sql.DB, subID, fetchID string) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var revision, stamp string
	if err = tx.QueryRowContext(ctx, `SELECT revision,created_at FROM subscriptions WHERE id=?`, subID).Scan(&revision, &stamp); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,nodes_parsed,nodes_valid,source_revision)
 VALUES(?,?,?,?,'success',0,0,?) ON CONFLICT(id) DO NOTHING`, fetchID, subID, stamp, stamp, revision); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err = tx.QueryRowContext(ctx, `SELECT subscription_id FROM subscription_fetches WHERE id=?`, fetchID).Scan(&owner); err != nil || owner != subID {
		t.Fatalf("fixture fetch belongs to another subscription: %v", err)
	}
	payloadID := "fixture-payload:" + subID
	err = tx.QueryRowContext(ctx, `SELECT id FROM subscription_payloads WHERE subscription_id=? AND fetch_id=?`, subID, fetchID).Scan(&payloadID)
	if err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	if err == sql.ErrNoRows {
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,created_at) VALUES(?,?,?,'synthetic',X'',?)`, payloadID, subID, fetchID, stamp); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.logical_id,n.protocol,n.display_name FROM node_sources ns JOIN nodes n ON n.logical_id=ns.node_logical_id
 WHERE ns.subscription_id=? AND ns.last_seen_fetch_id=? AND NOT EXISTS(SELECT 1 FROM subscription_entries e WHERE e.payload_id=? AND e.node_logical_id=n.logical_id) ORDER BY n.logical_id`, subID, fetchID, payloadID)
	if err != nil {
		t.Fatal(err)
	}
	type entry struct{ id, protocol, name string }
	var entries []entry
	for rows.Next() {
		var e entry
		if err = rows.Scan(&e.id, &e.protocol, &e.name); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, e)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	var ordinal int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal)+1,0) FROM subscription_entries WHERE payload_id=?`, payloadID).Scan(&ordinal); err != nil {
		t.Fatal(err)
	}
	for i, e := range entries {
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,raw_name,protocol,entry_kind,node_logical_id,created_at) VALUES(?,?,?,?,?,?,?,'proxy',?,?)`, fmt.Sprintf("fixture-entry:%s:%s", subID, e.id), payloadID, subID, ordinal+i, e.id, e.name, e.protocol, e.id, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_original_configs(subscription_id,source_revision,fetch_id,body_blob,content_digest) VALUES(?,?,?,X'01','synthetic')
 ON CONFLICT(subscription_id) DO UPDATE SET source_revision=excluded.source_revision,fetch_id=excluded.fetch_id`, subID, revision, fetchID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_current_state(subscription_id,source_revision,applied_fetch_id,applied_payload_id,last_attempt_fetch_id,last_attempt_status,attempt_sequence,applied_at)
 VALUES(?,?,?,?,?,'success',1,?) ON CONFLICT(subscription_id) DO UPDATE SET source_revision=excluded.source_revision,applied_fetch_id=excluded.applied_fetch_id,applied_payload_id=excluded.applied_payload_id,last_attempt_fetch_id=excluded.last_attempt_fetch_id,last_attempt_status=excluded.last_attempt_status,applied_at=excluded.applied_at`, subID, revision, fetchID, payloadID, fetchID, stamp); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
