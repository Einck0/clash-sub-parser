package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestMaintenanceCLIRejectsRemovedPublicationFlagsBeforeDatabaseEffects(t *testing.T) {
	for _, args := range [][]string{
		{"--operation", "publish", "--delete-rule-id", "legacy-rule"},
		{"--snapshot-id", "retired-id"},
		{"--snapshot-publish"},
		{"--delete-rule-id", "first", "--delete-rule-id", "second"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "must-not-be-created.sqlite")
			argv := append([]string{"maintain-inventory", "--db", dbPath}, args...)
			var stdout, stderr bytes.Buffer
			code := run(argv, &stdout, &stderr)
			if code != 2 {
				t.Fatalf("removed argument should exit with usage code 2; got %d; stdout=%s stderr=%s", code, &stdout, &stderr)
			}
			if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected argument had database side effects: stat err=%v", err)
			}
		})
	}
}

// Exercise run -> runMaintainInventory -> the real orchestrator and SQLite
// repositories. Empty inventory and unsupported URL schemes avoid network I/O.
func setupMaintenanceExitDB(t *testing.T) (string, *sql.DB) {
	t.Helper()
	for _, key := range []string{"CSP_FETCH_PROXY", "FETCH_PROXY", "CSP_PROBE_DNS_ALLOWED_ENDPOINTS", "CSP_PROBE_DNS_DISABLE_PUBLIC_FALLBACK"} {
		t.Setenv(key, "")
	}
	path, db := setupTestMaintainDB(t)
	t.Cleanup(func() { _ = db.Close() })
	policies := policy.NewService(sqlite.NewPolicyRepository(db), sqlite.NewRevisionRepository(db), sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db), sqlite.NewNodeFilterRepository(db))
	if _, err := policies.EnsureActiveRevision(context.Background(), policy.WithDefaultRulesSeed()); err != nil {
		t.Fatal(err)
	}
	return path, db
}

func decodeMaintenanceExitReport(t *testing.T, data []byte) inventory.MaintenanceReport {
	t.Helper()
	var report inventory.MaintenanceReport
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("invalid report: %v; stdout=%s", err, data)
	}
	return report
}

func TestMaintenanceCLIExecutionFailuresExitNonzeroWithReport(t *testing.T) {
	for _, scenario := range []struct {
		name, operation, brokenTable string
		previewFailed                bool
	}{
		{"preview", "preview", "proxy_chain_bindings", true},
		{"validate-preview", "validate", "proxy_chain_bindings", true},
		{"refresh-list", "refresh", "subscriptions", false},
		{"validate-probe-list", "validate", "nodes", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			dbPath, db := setupMaintenanceExitDB(t)
			// Only a disposable migrated database is damaged. This fails a real
			// repository read, not the CLI or orchestrator entry itself.
			if _, err := db.Exec("DROP TABLE " + scenario.brokenTable); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := run([]string{"maintain-inventory", "--db", dbPath, "--operation", scenario.operation, "--report-dir", t.TempDir(), "--allow-concurrent-service"}, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("execution failure exited %d; stderr=%s; stdout=%s", code, &stderr, &stdout)
			}
			report := decodeMaintenanceExitReport(t, stdout.Bytes())
			if report.Status != "FAILED" || !strings.Contains(stderr.String(), "execution failed") {
				t.Fatalf("missing failure evidence: %+v; stderr=%s", report, &stderr)
			}
			if scenario.previewFailed && (report.Preview == nil || report.Preview.Status != "failed") {
				t.Fatalf("preview diagnostics lost: %+v", report)
			}
			if scenario.name == "validate-preview" && (report.Refresh == nil || report.Probe == nil) {
				t.Fatal("validate did not traverse refresh and probe before preview")
			}
			data, err := os.ReadFile(report.ReportFilePath)
			if err != nil {
				t.Fatal(err)
			}
			saved := decodeMaintenanceExitReport(t, data)
			if saved.RunID != report.RunID || saved.Status != report.Status {
				t.Fatalf("stdout and saved report differ: stdout=%+v saved=%+v", report, saved)
			}
		})
	}
}

func TestMaintenanceCLIRefreshPartialFailureExitsNonzero(t *testing.T) {
	for _, operation := range []string{"refresh", "validate"} {
		t.Run(operation, func(t *testing.T) {
			dbPath, db := setupMaintenanceExitDB(t)
			now := domain.NowUTC()
			// fetch rejects ftp before DNS or dialing. The URL token is synthetic
			// and must not escape through the saved report or stdout/stderr.
			const secret = "synthetic-exit-secret"
			if err := sqlite.NewSubscriptionRepository(db).Create(context.Background(), &domain.Subscription{ID: "exit-failed-source", Name: "Synthetic", SourceURLSecretRef: "ftp://synthetic.invalid/feed?token=" + secret, Enabled: true, Revision: "v1", CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			_ = db.Close()
			var stdout, stderr bytes.Buffer
			// In particular, validate without --snapshot-publish must not hide
			// the refresh failure just because no activation was requested.
			code := run([]string{"maintain-inventory", "--db", dbPath, "--operation", operation, "--report-dir", t.TempDir(), "--allow-concurrent-service"}, &stdout, &stderr)
			report := decodeMaintenanceExitReport(t, stdout.Bytes())
			if code != 1 || report.Status == "PASS" || report.Refresh == nil || report.Refresh.FailedSources != 1 {
				t.Fatalf("failed source reported success: code=%d report=%+v stderr=%s", code, report, &stderr)
			}
			if operation == "refresh" && report.Status != "PARTIAL" {
				t.Fatalf("expected partial execution failure: %+v", report)
			}
			data, err := os.ReadFile(report.ReportFilePath)
			if err != nil {
				t.Fatal(err)
			}
			for _, output := range []string{stdout.String(), stderr.String(), string(data)} {
				if strings.Contains(output, secret) {
					t.Fatal("maintenance output leaked synthetic URL token")
				}
			}
		})
	}
}

func TestMaintenanceCLIReportSaveErrorExitsNonzeroWithPartialReport(t *testing.T) {
	for _, operation := range []string{"refresh", "preview"} {
		t.Run(operation, func(t *testing.T) {
			dbPath, db := setupMaintenanceExitDB(t)
			if operation == "preview" {
				if _, err := db.Exec("DROP TABLE proxy_chain_bindings"); err != nil {
					t.Fatal(err)
				}
			}
			_ = db.Close()
			badDir := filepath.Join(t.TempDir(), "not-a-directory")
			if err := os.WriteFile(badDir, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := run([]string{"maintain-inventory", "--db", dbPath, "--operation", operation, "--report-dir", badDir, "--allow-concurrent-service"}, &stdout, &stderr)
			report := decodeMaintenanceExitReport(t, stdout.Bytes())
			if code != 1 || report.ReportFilePath != "" || !strings.Contains(stderr.String(), "failed to save report file") {
				t.Fatalf("save failure ignored: code=%d report=%+v stderr=%s", code, report, &stderr)
			}
			if operation == "refresh" && (report.Status != "PASS" || report.Refresh == nil) {
				t.Fatal("successful operation's report lost on save failure")
			}
			if operation == "preview" && (report.Preview == nil || report.Preview.Status != "failed" || !strings.Contains(stderr.String(), "preview generation failed")) {
				t.Fatal("execution error lost when saving also failed")
			}
		})
	}
}

type maintenanceFailWriter struct{}

func (maintenanceFailWriter) Write([]byte) (int, error) {
	return 0, errors.New("synthetic write failure")
}

func TestMaintenanceCLISuccessAndStdoutFailure(t *testing.T) {
	for _, scenario := range []struct {
		name string
		out  io.Writer
		code int
	}{
		{"success", io.Discard, 0},
		{"stdout-failed", maintenanceFailWriter{}, 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			dbPath, db := setupMaintenanceExitDB(t)
			_ = db.Close()
			dir := t.TempDir()
			var stderr bytes.Buffer
			code := run([]string{"maintain-inventory", "--db", dbPath, "--operation", "refresh", "--dry-run", "--report-dir", dir}, scenario.out, &stderr)
			if code != scenario.code {
				t.Fatalf("exit=%d want=%d stderr=%s", code, scenario.code, &stderr)
			}
			files, err := filepath.Glob(filepath.Join(dir, "maintenance-report-*.json"))
			if err != nil || len(files) != 1 {
				t.Fatalf("saved report missing after stdout handling: %v %v", files, err)
			}
		})
	}
}
