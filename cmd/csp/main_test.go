package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/platform"
	"clash-sub-parser/internal/repository/sqlite"

	_ "modernc.org/sqlite"
)

func TestMainRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{
			name:       "default run",
			args:       []string{},
			wantCode:   0,
			wantStdout: "Clash Sub Parser Control Plane",
		},
		{
			name:       "version flag",
			args:       []string{"--version"},
			wantCode:   0,
			wantStdout: platform.Version,
		},
		{
			name:       "version shorthand",
			args:       []string{"-v"},
			wantCode:   0,
			wantStdout: platform.Version,
		},
		{
			name:       "version subcommand",
			args:       []string{"version"},
			wantCode:   0,
			wantStdout: platform.Version,
		},
		{
			name:       "legacy-inspect rejected as unknown command",
			args:       []string{"legacy-inspect"},
			wantCode:   1,
			wantStderr: "unknown command: legacy-inspect",
		},
		{
			name:       "legacy-import rejected as unknown command",
			args:       []string{"legacy-import"},
			wantCode:   1,
			wantStderr: "unknown command: legacy-import",
		},
		{
			name:       "unknown command",
			args:       []string{"unknown-subcommand"},
			wantCode:   1,
			wantStderr: "unknown command: unknown-subcommand",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tc.args, &stdout, &stderr)

			if code != tc.wantCode {
				t.Fatalf("expected exit code %d, got %d. Stderr: %s", tc.wantCode, code, stderr.String())
			}

			if tc.wantStdout != "" && !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Errorf("expected stdout to contain %q, got %q", tc.wantStdout, stdout.String())
			}

			if tc.wantStderr != "" && !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("expected stderr to contain %q, got %q", tc.wantStderr, stderr.String())
			}
		})
	}
}

func TestVersionEntriesAgree(t *testing.T) {
	want := fmt.Sprintf("%s %s (commit: %s, built: %s)\n", appName, platform.Version, platform.Commit, platform.BuildDate)
	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 || stdout.String() != want || stderr.Len() != 0 {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q; want %q", args, code, stdout.String(), stderr.String(), want)
		}
	}
}

func TestServeCLI(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "serve_test.db")

	t.Run("serve help flag", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"serve", "--help"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("expected exit code 0 on --help, got %d", code)
		}
	})

	t.Run("serve starts up and responds to healthz and readyz with graceful shutdown", func(t *testing.T) {
		// Find an available local port
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("failed to find free port: %v", err)
		}
		addr := l.Addr().String()
		_ = l.Close()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var stdout, stderr bytes.Buffer
		serveDone := make(chan int, 1)

		go func() {
			exitCode := runServeWithContext(ctx, []string{"-addr", addr, "-db", dbPath}, &stdout, &stderr)
			serveDone <- exitCode
		}()

		baseURL := fmt.Sprintf("http://%s", addr)
		client := &http.Client{
			Timeout: 2 * time.Second,
			Transport: &http.Transport{
				DisableKeepAlives: true,
			},
		}

		// Poll until server is responding
		var healthzOK, readyzOK bool
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)

			// Check /healthz
			resp, err := client.Get(baseURL + "/healthz")
			if err != nil {
				continue
			}
			if resp.StatusCode == http.StatusOK {
				var body map[string]any
				if err := json.NewDecoder(resp.Body).Decode(&body); err == nil {
					data, ok := body["data"].(map[string]any)
					if ok && data["status"] == "ok" {
						healthzOK = true
					}
				}
			}
			_ = resp.Body.Close()

			// Check /readyz
			resp, err = client.Get(baseURL + "/readyz")
			if err == nil {
				if resp.StatusCode == http.StatusOK {
					var body map[string]any
					if err := json.NewDecoder(resp.Body).Decode(&body); err == nil {
						data, ok := body["data"].(map[string]any)
						if ok && data["ready"] == true {
							readyzOK = true
						}
					}
				}
				_ = resp.Body.Close()
			}

			if healthzOK && readyzOK {
				break
			}
		}

		if !healthzOK {
			t.Fatalf("/healthz check failed or timed out. Stdout: %s, Stderr: %s", stdout.String(), stderr.String())
		}
		if !readyzOK {
			t.Fatalf("/readyz check failed or timed out. Stdout: %s, Stderr: %s", stdout.String(), stderr.String())
		}

		// Verify initial active revision was bootstrapped on fresh DB startup
		revResp, err := client.Get(baseURL + "/api/v1/revisions/active")
		if err != nil {
			t.Fatalf("GET /api/v1/revisions/active failed: %v", err)
		}
		status := revResp.StatusCode
		_ = revResp.Body.Close()
		if status != http.StatusOK {
			t.Fatalf("expected 200 OK on /api/v1/revisions/active after fresh startup, got %d", status)
		}

		// Verify legacy endpoints return 410 Gone
		for _, legacyPath := range []string{"/yaml", "/script"} {
			lResp, lErr := client.Get(baseURL + legacyPath)
			if lErr != nil {
				t.Fatalf("GET %s failed: %v", legacyPath, lErr)
			}
			_ = lResp.Body.Close()
			if lResp.StatusCode != http.StatusGone {
				t.Fatalf("expected 410 Gone for %s, got %d", legacyPath, lResp.StatusCode)
			}
		}

		// Trigger graceful shutdown
		client.CloseIdleConnections()
		cancel()

		select {
		case code := <-serveDone:
			if code != 0 {
				t.Fatalf("expected graceful exit code 0, got %d. Stderr: %s", code, stderr.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("server shutdown timed out")
		}

		wantStartup := fmt.Sprintf("Starting %s control plane server listening on http://%s (db: %s)\n", buildInfo(), addr, dbPath)
		if !strings.Contains(stdout.String(), wantStartup) {
			t.Errorf("startup missing full build identity %q; got %q", wantStartup, stdout.String())
		}

		// Verify database was migrated and created on disk
		if _, err := os.Stat(dbPath); err != nil {
			t.Fatalf("expected db file to exist on disk: %v", err)
		}

		// Verify no credential master key warning is emitted
		if strings.Contains(stderr.String(), "node credential master key") {
			t.Errorf("did not expect credential master key warning, got stderr: %s", stderr.String())
		}
	})

	t.Run("serve accepts fetch-proxy flag and starts up cleanly", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("failed to find free port: %v", err)
		}
		addr := l.Addr().String()
		_ = l.Close()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var stdout, stderr bytes.Buffer
		serveDone := make(chan int, 1)

		dbP := filepath.Join(tempDir, "serve_proxy_test.db")
		go func() {
			exitCode := runServeWithContext(ctx, []string{
				"-addr", addr,
				"-db", dbP,
				"-fetch-proxy", "http://host.docker.internal:7890",
			}, &stdout, &stderr)
			serveDone <- exitCode
		}()

		baseURL := fmt.Sprintf("http://%s", addr)
		client := &http.Client{
			Timeout: 2 * time.Second,
			Transport: &http.Transport{
				DisableKeepAlives: true,
			},
		}

		var healthzOK bool
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
			resp, err := client.Get(baseURL + "/healthz")
			if err != nil {
				continue
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				healthzOK = true
				break
			}
		}

		if !healthzOK {
			t.Fatalf("/healthz check failed with fetch-proxy configured. Stdout: %s, Stderr: %s", stdout.String(), stderr.String())
		}

		client.CloseIdleConnections()
		cancel()
		select {
		case code := <-serveDone:
			if code != 0 {
				t.Fatalf("expected graceful exit code 0, got %d. Stderr: %s", code, stderr.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("server shutdown timed out")
		}
	})

	t.Run("serve operational readiness responds 200 on readyz even with foreign key violation", func(t *testing.T) {
		corruptDBPath := filepath.Join(tempDir, "serve_corrupt_fk_test.db")

		// Pre-initialize database and inject an orphaned row with FK disabled
		initCfg := sqlite.Config{Path: corruptDBPath, ForeignKeys: true}
		initDB, err := sqlite.OpenAndMigrate(context.Background(), initCfg)
		if err != nil {
			t.Fatalf("failed to initialize test database: %v", err)
		}
		if _, err := initDB.Exec("PRAGMA foreign_keys = OFF;"); err != nil {
			t.Fatalf("failed disabling foreign keys: %v", err)
		}
		if _, err := initDB.Exec("INSERT INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id) VALUES ('phantom-node-serve', 'sub-x', 'fetch-x');"); err != nil {
			t.Fatalf("failed inserting orphaned row: %v", err)
		}
		if _, err := initDB.Exec("PRAGMA foreign_keys = ON;"); err != nil {
			t.Fatalf("failed re-enabling foreign keys: %v", err)
		}

		// Verify deep CheckReadiness reports false on this database
		deepReport, err := sqlite.CheckReadiness(context.Background(), initDB)
		if err != nil || deepReport.Ready {
			t.Fatalf("expected deep CheckReadiness to fail on FK violation, got ready=%v, err=%v", deepReport.Ready, err)
		}
		_ = initDB.Close()

		// Start server with the corrupt database
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("failed to find free port: %v", err)
		}
		addr := l.Addr().String()
		_ = l.Close()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var stdout, stderr bytes.Buffer
		serveDone := make(chan int, 1)

		go func() {
			exitCode := runServeWithContext(ctx, []string{"-addr", addr, "-db", corruptDBPath}, &stdout, &stderr)
			serveDone <- exitCode
		}()

		baseURL := fmt.Sprintf("http://%s", addr)
		client := &http.Client{
			Timeout: 2 * time.Second,
			Transport: &http.Transport{
				DisableKeepAlives: true,
			},
		}

		var readyzOK bool
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)

			resp, err := client.Get(baseURL + "/readyz")
			if err != nil {
				continue
			}
			if resp.StatusCode == http.StatusOK {
				var body map[string]any
				if err := json.NewDecoder(resp.Body).Decode(&body); err == nil {
					data, ok := body["data"].(map[string]any)
					if ok && data["ready"] == true {
						readyzOK = true
					}
				}
			}
			_ = resp.Body.Close()

			if readyzOK {
				break
			}
		}

		if !readyzOK {
			t.Fatalf("/readyz check failed or timed out with operational readiness. Stdout: %s, Stderr: %s", stdout.String(), stderr.String())
		}

		client.CloseIdleConnections()
		cancel()
		select {
		case code := <-serveDone:
			if code != 0 {
				t.Fatalf("expected graceful exit code 0, got %d. Stderr: %s", code, stderr.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("server shutdown timed out")
		}
	})
}
