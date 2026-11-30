package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
	"clash-sub-parser/migrations"
)

func TestProbeHTTPUpgradedPlansExplainMissingExecutionOwnerWithoutInventingHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := sqlite.Open(sqlite.DefaultConfig(filepath.Join(t.TempDir(), "schema34.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	migrator := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := migrator.RunUpTo(ctx, 34); err != nil {
		t.Fatal(err)
	}
	if version, err := migrator.LatestVersion(ctx); err != nil || version != 34 {
		t.Fatalf("fixture must begin at schema34: version=%d error=%v", version, err)
	}
	now := time.Now().UTC()
	deadline := now.Add(time.Hour)
	cases := []struct {
		id        string
		state     domain.ProbeRunState
		itemState string
		progress  *domain.ProbeProgress
	}{
		{"planned-queued", domain.ProbeRunStateQueued, "pending", &domain.ProbeProgress{Total: 1, Pending: 1}},
		{"planned-running", domain.ProbeRunStateRunning, "running", &domain.ProbeProgress{Total: 1, Running: 1}},
		{"unplanned-queued", domain.ProbeRunStateQueued, "", nil},
		{"unplanned-running", domain.ProbeRunStateRunning, "", nil},
		{"planned-terminal", domain.ProbeRunStateSucceeded, "skipped", &domain.ProbeProgress{Total: 1, Skipped: 1}},
	}
	// These records predate request_fingerprint and the new execution diagnosis.
	// A plan/item is genuine persisted evidence; unplanned history stays absent.
	for _, tc := range cases {
		if _, err := db.ExecContext(ctx, `INSERT INTO probe_runs
			(id,idempotency_key,actor_scope,state,deadline_at,created_at,updated_at)
			VALUES (?,?,'admin',?,?,?,?)`, tc.id, tc.id, tc.state, deadline.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		if tc.progress == nil {
			continue
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO probe_run_plans (run_id,source,kinds,target_node_count)
			VALUES (?,'manual','["baseline"]',1)`, tc.id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO probe_run_items
			(id,run_id,node_logical_id,kind,connection_revision,state,created_at,updated_at)
			VALUES (?,?,'accepted-before-upgrade','baseline',1,?,?,?)`, tc.id+"/item", tc.id, tc.itemState, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrator.RunUpTo(ctx, 35); err != nil {
		t.Fatal(err)
	}
	runs, observations := sqlite.NewProbeRunRepository(db), sqlite.NewProbeObservationRepository(db)
	// A new Service has no local controller or accepted connection snapshot.
	service := probe.NewService(runs)
	router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: probeTestAdminToken, ProbeService: service, ProbeRunRepository: runs, ProbeObservationRepository: observations})
	request := func(method, path, body, key string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Authorization", "Bearer "+probeTestAdminToken)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	check := func(got domain.ProbeRun) {
		t.Helper()
		for _, tc := range cases {
			if got.ID != tc.id {
				continue
			}
			wantNote := ""
			if tc.progress != nil && !tc.state.IsTerminal() {
				wantNote = "execution_owner_unconfirmed"
			}
			if got.State != tc.state || got.ExecutionNote != wantNote || !got.DeadlineAt.Equal(deadline) {
				t.Fatalf("read changed lifecycle or omitted local diagnosis: %+v, want state=%s note=%q", got, tc.state, wantNote)
			}
			if tc.progress == nil {
				if got.ProgressAvailable || got.Progress != nil || got.TargetNodeCount != 0 || len(got.Kinds) != 0 || got.Source != "unknown" {
					t.Fatalf("unplanned legacy run acquired invented history: %+v", got)
				}
			} else if !got.ProgressAvailable || got.Progress == nil || *got.Progress != *tc.progress || got.TargetNodeCount != 1 || got.Source != "manual" || len(got.Kinds) != 1 || got.Kinds[0] != domain.ProbeKindBaseline {
				t.Fatalf("upgraded plan/item facts were lost: %+v", got)
			}
			return
		}
		t.Fatalf("unexpected run %q", got.ID)
	}
	// Diagnosis is available on GET and list before a replay or deadline expiry.
	for _, tc := range cases {
		w := request(http.MethodGet, "/api/v1/probes/runs/"+tc.id, "", "")
		var response struct {
			Data domain.ProbeRun `json:"data"`
		}
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", tc.id, w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Data.ID != tc.id {
			t.Fatalf("GET returned wrong run: %+v", response.Data)
		}
		check(response.Data)
	}
	w := request(http.MethodGet, "/api/v1/probes/runs", "", "")
	var page struct {
		Data struct {
			Items []domain.ProbeRun `json:"items"`
			Total int               `json:"total"`
		} `json:"data"`
	}
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Data.Total != len(cases) || len(page.Data.Items) != len(cases) {
		t.Fatalf("list omitted upgraded runs: %+v", page)
	}
	for _, got := range page.Data.Items {
		check(got)
	}
	// Execution ownership is independent from payload comparison: an old key
	// still cannot prove it represents this new POST and must not be replayed.
	w = request(http.MethodPost, "/api/v1/probes/runs", `{"target":"selected","node_logical_ids":["accepted-before-upgrade"],"kinds":["baseline"]}`, "planned-queued")
	var conflict struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &conflict); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusConflict || conflict.Code != "idempotency_payload_unavailable" {
		t.Fatalf("legacy payload comparison was bypassed: %d %s", w.Code, w.Body.String())
	}
	for _, tc := range cases {
		saved, err := runs.GetByID(ctx, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if saved.State != tc.state || saved.RequestFingerprint != "" || saved.ExecutionNote != "" || saved.FailureReason != "" {
			t.Fatalf("read/replay mutated legacy run: %+v", saved)
		}
	}
	var runCount, planCount, itemCount int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM probe_runs),(SELECT COUNT(*) FROM probe_run_plans),(SELECT COUNT(*) FROM probe_run_items)`).Scan(&runCount, &planCount, &itemCount); err != nil {
		t.Fatal(err)
	}
	if runCount != len(cases) || planCount != 3 || itemCount != 3 {
		t.Fatalf("read/replay invented persisted history: runs/plans/items=%d/%d/%d", runCount, planCount, itemCount)
	}
}
