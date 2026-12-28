package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func setupTestMaintainDB(t *testing.T) (string, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test-maintain.db")

	dbCfg := sqlite.DefaultConfig(dbPath)
	db, err := sqlite.Open(dbCfg)
	if err != nil {
		t.Fatalf("failed to open sqlite database: %v", err)
	}

	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.Run(context.Background()); err != nil {
		t.Fatalf("failed to run migrations: %v", err)
	}

	return dbPath, db
}

func TestMaintainInventoryRejectsRemovedFlagsBeforeDatabaseEffects(t *testing.T) {
	for _, args := range [][]string{
		{"--operation", "publish", "--delete-rule-id", "legacy-rule"},
		{"--snapshot-id", "retired-id"},
		{"--snapshot-publish"},
		{"--snapshot-publish", "--snapshot-publish"},
	} {
		t.Run(filepath.Base(args[0])+"_"+args[len(args)-1], func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "must-not-be-created.sqlite")
			argv := append([]string{"maintain-inventory", "--db", dbPath}, args...)
			var stdout, stderr bytes.Buffer
			if code := run(argv, &stdout, &stderr); code != 2 {
				t.Fatalf("removed flag should be rejected as usage error (code 2), got %d; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected argument had database side effects: stat err=%v", err)
			}
		})
	}
}
