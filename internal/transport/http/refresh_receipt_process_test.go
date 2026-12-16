package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

type processReceiptResult struct {
	Status int
	Body   string
	Hits   int32
}

type exitingReceiptFetcher struct{}

func (exitingReceiptFetcher) Fetch(context.Context, fetch.Options) (*fetch.Response, error) {
	// This is a test-only abrupt process exit AFTER the durable admission,
	// not a clean cancellation or a reconstructed object in the same process.
	os.Exit(23)
	return nil, nil
}

func TestRefreshReceiptProcessWorker(t *testing.T) {
	if os.Getenv("CSP_RECEIPT_PROCESS_WORKER") != "1" {
		return
	}
	db, err := sqlite.OpenAndMigrate(context.Background(), sqlite.DefaultConfig(os.Getenv("CSP_RECEIPT_PROCESS_DB")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := &receiptFetcher{fail: os.Getenv("CSP_RECEIPT_PROCESS_MODE") == "fail"}
	var fetcher fetch.Fetcher = client
	if os.Getenv("CSP_RECEIPT_PROCESS_MODE") == "crash" {
		fetcher = exitingReceiptFetcher{}
	}
	manager := subscription.NewService(sqlite.NewSubscriptionRepository(db), sqlite.NewAuditRepository(db))
	inv := inventory.NewService(db, sqlite.NewSubscriptionRepository(db), sqlite.NewSubscriptionFetchRepository(db), sqlite.NewNodeRepository(db), sqlite.NewNodeSourceRepository(db), fetcher)
	manager.SetReconciler(inv)
	router := setupOriginalConfigRouter(t, manager, inv, false)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+os.Getenv("CSP_RECEIPT_PROCESS_SUB")+"/refresh", nil)
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	req.Header.Set("Idempotency-Key", os.Getenv("CSP_RECEIPT_PROCESS_KEY"))
	req.Header.Set("X-Request-ID", domain.MustNewUUIDv7())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	raw, err := json.Marshal(processReceiptResult{Status: rec.Code, Body: rec.Body.String(), Hits: client.hits.Load()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("CSP_RECEIPT_PROCESS_RESULT"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshReceiptPersistsAcrossRealProcessExitAndRestart(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "receipt.db")
	db, err := sqlite.OpenAndMigrate(context.Background(), sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	manager := subscription.NewService(sqlite.NewSubscriptionRepository(db), sqlite.NewAuditRepository(db))
	id := seedTestSubscription(t, manager, "Synthetic process source", "https://fixture.invalid/feed")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	run := func(key, mode string, crash bool) processReceiptResult {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resultPath := filepath.Join(dir, domain.MustNewUUIDv7()+".json")
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRefreshReceiptProcessWorker$", "-test.count=1")
		cmd.Env = append(os.Environ(), "CSP_RECEIPT_PROCESS_WORKER=1", "CSP_RECEIPT_PROCESS_DB="+dbPath, "CSP_RECEIPT_PROCESS_SUB="+id, "CSP_RECEIPT_PROCESS_KEY="+key, "CSP_RECEIPT_PROCESS_MODE="+mode, "CSP_RECEIPT_PROCESS_RESULT="+resultPath)
		output, err := cmd.CombinedOutput()
		if crash {
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 23 {
				t.Fatalf("wanted abrupt admitted exit 23: %v %s", err, output)
			}
			return processReceiptResult{}
		}
		if err != nil {
			t.Fatalf("receipt subprocess: %v %s", err, output)
		}
		raw, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatal(err)
		}
		var result processReceiptResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := run("successful", "success", false)
	replay := run("successful", "fail", false)
	if first.Status != 200 || first.Hits != 1 || replay.Status != 200 || replay.Hits != 0 || first.Body != replay.Body {
		t.Fatalf("success did not persist across process restart: first=%+v replay=%+v", first, replay)
	}
	failed := run("failed", "fail", false)
	failedReplay := run("failed", "success", false)
	var a, b struct {
		Code    string
		Details map[string]any
	}
	if err := json.Unmarshal([]byte(failed.Body), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(failedReplay.Body), &b); err != nil {
		t.Fatal(err)
	}
	if failed.Status != 500 || failed.Hits != 1 || failedReplay.Status != 500 || failedReplay.Hits != 0 || a.Code != b.Code || b.Details["http_status"] != float64(400) {
		t.Fatalf("failure did not persist across process restart: first=%+v replay=%+v", failed, failedReplay)
	}
	run("interrupted", "crash", true)
	unknown := run("interrupted", "success", false)
	if unknown.Status != 409 || unknown.Hits != 0 {
		t.Fatalf("abruptly interrupted reservation refetched: %+v", unknown)
	}
	db, err = sqlite.OpenAndMigrate(context.Background(), sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var audits, receipts, unknowns, payloads, nodes int
	var appliedID, attemptStatus string
	if err := db.QueryRow(`SELECT applied_fetch_id,last_attempt_status FROM subscription_current_state WHERE subscription_id=?`, id).Scan(&appliedID, &attemptStatus); err != nil || appliedID == "" || attemptStatus != "failed" {
		t.Fatalf("restart lost adopted generation/failed attempt distinction: applied=%q status=%q %v", appliedID, attemptStatus, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM subscription_payloads WHERE subscription_id=?`, id).Scan(&payloads); err != nil || payloads != 1 {
		t.Fatalf("restart changed adopted payload: %d %v", payloads, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM node_sources WHERE subscription_id=?`, id).Scan(&nodes); err != nil || nodes != 1 {
		t.Fatalf("failed/interrupted process changed membership: %d %v", nodes, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='subscription.refresh'`).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("process replay duplicated terminal audits: %d %v", audits, err)
	}
	if err := db.QueryRow(`SELECT count(*),sum(result_json IS NULL) FROM subscription_refresh_receipts`).Scan(&receipts, &unknowns); err != nil || receipts != 3 || unknowns != 1 {
		t.Fatalf("process restart changed durable receipts: total=%d unknown=%d %v", receipts, unknowns, err)
	}
}
