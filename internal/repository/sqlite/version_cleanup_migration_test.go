package sqlite_test

import (
	"bytes"
	"context"
	"database/sql"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestMigration43DropsFixedMarkersAndPreservesStoredFacts(t *testing.T) {
	ctx := context.Background()
	db, _ := setupEmptyTestDB(t)
	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 42); err != nil {
		t.Fatal(err)
	}

	now := domain.NowUTC().Truncate(time.Second)
	sub := &domain.Subscription{ID: "migration-43-sub", Name: "Migration fixture", SourceURLSecretRef: "secret://synthetic", Enabled: true, Revision: "source-r1", CreatedAt: now, UpdatedAt: now}
	if err := sqlite.NewSubscriptionRepository(db).Create(ctx, sub); err != nil {
		t.Fatal(err)
	}
	insertTestFetch(t, db, "migration-43-fetch", sub.ID, now.Format(time.RFC3339), now.Format(time.RFC3339), "success")

	payload := &domain.SubscriptionPayload{ID: "migration-43-payload", SubscriptionID: sub.ID, FetchID: "migration-43-fetch", ContentDigest: "sha256:fixture-payload", HTTPStatus: 200, HeadersJSON: "{}", CreatedAt: now}
	if err := sqlite.NewSubscriptionPayloadRepository(db).Save(ctx, payload); err != nil {
		t.Fatal(err)
	}
	entryID := "migration-43-entry"
	entry := domain.SubscriptionEntry{
		ID: entryID, PayloadID: payload.ID, SubscriptionID: sub.ID, Ordinal: 0,
		SourceKey: "fixture-source-key", RawName: "fixture-node", Protocol: domain.ProtocolVMess,
		Server: "198.51.100.11", Port: 443, EntryKind: domain.EntryKindProxy,
		ClassificationReason: "verified fixture", ClassificationVersion: "classifier-rule-fixture",
		SourceProvenanceJSON: `{"source":"fixture"}`, ParsedConfigJSON: `{"server":"198.51.100.11","port":443}`,
		WarningsJSON: "[]", CreatedAt: now,
	}
	if err := sqlite.NewSubscriptionEntryRepository(db).SaveBatch(ctx, []domain.SubscriptionEntry{entry}); err != nil {
		t.Fatal(err)
	}

	nodeID := "migration-43-node"
	node := domain.Node{
		LogicalID: nodeID, Protocol: domain.ProtocolVMess, DisplayName: "Fixture node",
		Server: "198.51.100.11", Port: 443,
		Credentials: domain.InboundProtocolCredential{UUID: "11111111-1111-4111-8111-111111111111"},
		Active:      true, CreatedAt: now, UpdatedAt: now,
	}
	nodeRepo := sqlite.NewNodeRepository(db)
	if err := nodeRepo.UpsertBatch(ctx, []domain.Node{node}); err != nil {
		t.Fatal(err)
	}
	versionRepo := sqlite.NewNodeConnectionVersionRepository(db)
	entryRef := entryID
	version := &domain.NodeConnectionVersion{
		NodeLogicalID: nodeID, ConnectionRevision: 2,
		EffectiveConfigJSON: `{"server":"198.51.100.11","port":443,"credentials":{"uuid":"11111111-1111-4111-8111-111111111111"}}`,
		ConfigFingerprint:   "sha256:fixture-connection", SourceEntryID: &entryRef, CreatedAt: now,
	}
	if err := versionRepo.Save(ctx, version); err != nil {
		t.Fatal(err)
	}
	if err := versionRepo.SetHead(ctx, nodeID, 2, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO node_sources (node_logical_id,subscription_id,last_seen_fetch_id) VALUES (?, ?, ?)`, nodeID, sub.ID, "migration-43-fetch"); err != nil {
		t.Fatal(err)
	}

	manifest := `{"target":"mihomo","node_count":1,"excluded_count":0,"included":[{"node_id":"migration-43-node","connection_revision":2}],"excluded":[],"target_engine_version":"1.0.0","mapping_version":"1.0.0"}`
	publicationContent := []byte("frozen synthetic publication")
	for _, publication := range []struct {
		id, tokenHash, state string
		revokedAt            sql.NullString
	}{
		{id: "migration-43-active", tokenHash: "synthetic-token-active", state: "active"},
		{id: "migration-43-revoked", tokenHash: "synthetic-token-revoked", state: "revoked", revokedAt: sql.NullString{String: now.Format(time.RFC3339), Valid: true}},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO publications (id,target,snapshot_digest,compiler_version,token_hash,state,created_at,revoked_at,revision_id,content_digest,content_type,filename,content,manifest_json) VALUES (?, 'mihomo', ?, '1.0.0', ?, ?, ?, ?, 'revision-fixture', ?, 'application/yaml', 'fixture.yaml', ?, ?)`, publication.id, "sha256:"+publication.id, publication.tokenHash, publication.state, now.Format(time.RFC3339), publication.revokedAt, "sha256:content-"+publication.id, publicationContent, manifest); err != nil {
			t.Fatal(err)
		}
	}

	if err := runner.RunUpTo(ctx, 43); err != nil {
		t.Fatal(err)
	}
	if version, err := runner.LatestVersion(ctx); err != nil || version != 43 {
		t.Fatalf("migration version = %d, %v; want 43", version, err)
	}

	for _, tableColumn := range [][2]string{{"publications", "compiler_version"}, {"subscription_entries", "parser_version"}, {"node_connection_versions", "schema_version"}} {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, tableColumn[0], tableColumn[1]).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("%s.%s still exists after migration", tableColumn[0], tableColumn[1])
		}
	}

	for _, publication := range []struct {
		id, tokenHash, state, contentDigest string
		revokedAt                           sql.NullString
	}{
		{id: "migration-43-active", tokenHash: "synthetic-token-active", state: "active", contentDigest: "sha256:content-migration-43-active"},
		{id: "migration-43-revoked", tokenHash: "synthetic-token-revoked", state: "revoked", contentDigest: "sha256:content-migration-43-revoked", revokedAt: sql.NullString{String: now.Format(time.RFC3339), Valid: true}},
	} {
		var snapshotDigest, tokenHash, state, contentDigest, contentManifest string
		var revokedAt sql.NullString
		var content []byte
		if err := db.QueryRowContext(ctx, `SELECT snapshot_digest,token_hash,state,revoked_at,content_digest,manifest_json,content FROM publications WHERE id=?`, publication.id).Scan(&snapshotDigest, &tokenHash, &state, &revokedAt, &contentDigest, &contentManifest, &content); err != nil {
			t.Fatal(err)
		}
		if tokenHash != publication.tokenHash || state != publication.state || revokedAt != publication.revokedAt || contentDigest != publication.contentDigest || contentManifest != manifest || !bytes.Equal(content, publicationContent) || snapshotDigest != "sha256:"+publication.id {
			t.Errorf("frozen publication %s changed across migration: token=%q state=%q revoked=%+v contentDigest=%q manifest=%q bytes=%q snapshot=%q", publication.id, tokenHash, state, revokedAt, contentDigest, contentManifest, content, snapshotDigest)
		}
	}

	entries, err := sqlite.NewSubscriptionEntryRepository(db).ListByPayload(ctx, payload.ID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("retained entries = %d, %v; want 1", len(entries), err)
	}
	if entries[0].ClassificationVersion != "classifier-rule-fixture" || entries[0].SourceKey != entry.SourceKey {
		t.Fatalf("classifier provenance/source identity changed: %+v", entries[0])
	}
	head, err := versionRepo.GetHead(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if head.ConnectionRevision != 2 || head.SourceEntryID == nil || *head.SourceEntryID != entryID || head.ConfigFingerprint != version.ConfigFingerprint || head.EffectiveConfigJSON != version.EffectiveConfigJSON {
		t.Fatalf("connection head changed across migration: %+v", head)
	}
	loadedNode, err := nodeRepo.GetByLogicalID(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if loadedNode.ConnectionRevision != 2 || loadedNode.Credentials.UUID != node.Credentials.UUID || loadedNode.Server != node.Server {
		t.Fatalf("node connection facts changed across migration: %+v", loadedNode)
	}
	var sourceCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_sources WHERE node_logical_id=? AND subscription_id=? AND last_seen_fetch_id=?`, nodeID, sub.ID, "migration-43-fetch").Scan(&sourceCount); err != nil || sourceCount != 1 {
		t.Fatalf("node source facts count = %d, %v; want 1", sourceCount, err)
	}
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		var table, rowid, parent, fk any
		if err := rows.Scan(&table, &rowid, &parent, &fk); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("foreign key violation after migration: table=%v rowid=%v parent=%v fk=%v", table, rowid, parent, fk)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
