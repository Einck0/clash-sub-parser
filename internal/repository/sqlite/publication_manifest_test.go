package sqlite_test

import (
	"context"
	"testing"

	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestPublicationManifestMigrationPreservesHistoricPublication(t *testing.T) {
	ctx := context.Background()
	db, _ := setupEmptyTestDB(t)
	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 31); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO publications (id,target,snapshot_digest,compiler_version,token_hash,state,created_at,content) VALUES ('historic','clash','old-snapshot','old-compiler','old-token-hash','active','2026-11-01T00:00:00Z',?)`, []byte("historic immutable content")); err != nil {
		t.Fatal(err)
	}
	if err := runner.RunUpTo(ctx, 32); err != nil {
		t.Fatal(err)
	}
	var content []byte
	var digest, state, token, target, manifest string
	if err := db.QueryRowContext(ctx, `SELECT content,snapshot_digest,state,token_hash,target,manifest_json
		FROM publications WHERE id='historic'`).Scan(&content, &digest, &state, &token, &target, &manifest); err != nil {
		t.Fatal(err)
	}
	if string(content) != "historic immutable content" || digest != "old-snapshot" || state != "active" || token != "old-token-hash" || target != "clash" || manifest != "" {
		t.Fatal("migration 32 changed historical publication")
	}
}
