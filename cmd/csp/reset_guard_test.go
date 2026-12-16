package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

func copyResetBackup(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "synthetic-backup.db")
	if err := os.WriteFile(backup, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return backup
}

func TestResetApplyGuard_RequiresOfflineAndVerifiedMatchingBackup(t *testing.T) {
	for _, mode := range []string{"confirmation_only", "file_only", "missing_offline", "same_file", "hardlink", "symlink", "header_only", "sidecar", "different_snapshot", "valid"} {
		t.Run(mode, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "synthetic.db")
			createTestDBFile(t, target)
			backup := copyResetBackup(t, target)
			confirmed, offline := true, true
			switch mode {
			case "confirmation_only":
				backup = ""
			case "file_only":
				confirmed = false
			case "missing_offline":
				offline = false
			case "same_file":
				backup = target
			case "hardlink":
				backup = filepath.Join(t.TempDir(), "linked.db")
				if err := os.Link(target, backup); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				backup = filepath.Join(t.TempDir(), "linked.db")
				if err := os.Symlink(target, backup); err != nil {
					t.Fatal(err)
				}
			case "header_only":
				if err := os.WriteFile(backup, []byte("SQLite format 3\x00not a database"), 0600); err != nil {
					t.Fatal(err)
				}
			case "sidecar":
				if err := os.WriteFile(target+"-wal", nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "different_snapshot":
				db, err := sql.Open("sqlite", backup)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec(`UPDATE subscriptions SET name='Changed synthetic source'`)
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			err := validateResetApplyPrerequisites(context.Background(), target, backup, confirmed, offline)
			if mode == "valid" {
				if err != nil {
					t.Fatalf("valid SQLite backup refused: %v", err)
				}
			} else if err == nil {
				t.Fatal("unsafe reset accepted")
			}
		})
	}
}

func TestResetCLI_MissingArchiveDoesNotInventRepair(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic.db")
	createTestDBFile(t, path)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"reset-node-inventory", "--db", path, "--dry-run", "--restore-source-tokens"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "explicit --archive-db") {
		t.Fatalf("implicit archive accepted code=%d stderr=%s", code, stderr.String())
	}
}

func TestResetCLI_RepairFailureReportsCommittedReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic.db")
	createTestDBFile(t, path)
	backup := copyResetBackup(t, path)
	var stdout, stderr bytes.Buffer
	code := run([]string{"reset-node-inventory", "--db", path, "--apply", "--confirm-backup", "--backup-file", backup, "--confirm-offline", "--restore-source-tokens", "--archive-db", filepath.Join(t.TempDir(), "missing-archive.db")}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("repair failure exit=%d", code)
	}
	var report domain.NodeInventoryResetReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("committed reset report omitted: %v stderr=%s", err, stderr.String())
	}
	if report.FailurePhase != "source_token_repair_after_reset_commit" || report.PostCounts["nodes"] != 0 || report.SourceURLsRestored != nil {
		t.Fatalf("repair failure misreported: %+v", report)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var nodes int
	if err := db.QueryRow(`SELECT COUNT(*) FROM nodes`).Scan(&nodes); err != nil || nodes != 0 {
		t.Fatalf("reset state %d %v", nodes, err)
	}
}
