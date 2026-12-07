package sqlite_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

const historyFixtureNamespace = "CSP011-SYNTHETIC-PERSISTED-RENDERING-NOT-NETWORK-MEASUREMENTS"
const historyFixtureSourceID = "019b0000-0000-7000-8000-000000000001"
const historyFixtureFetchID = "019b0000-0000-7000-8000-000000000002"

// The generator is test-only: never linked into csp or usable as a live importer.
// CI opts in once, after the regular suite, to export a fresh isolated store.
func TestGeneratePersistedSyntheticHistoryFixture(t *testing.T) {
	dest := os.Getenv("CSP_HISTORY_FIXTURE_DIR")
	if dest == "" {
		t.Skip("cloud artifact generation requires CSP_HISTORY_FIXTURE_DIR")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Fatal("fixture export is restricted to GitHub Actions")
	}
	sha := os.Getenv("GITHUB_SHA")
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(sha) {
		t.Fatal("fixture export requires an actual 40-character CI source SHA")
	}
	generateSyntheticHistoryFixture(t, dest, sha, time.Now().UTC().Truncate(time.Second))
}

// This regular-suite test exercises the same generation, close/reopen and
// service/repository assertions without exporting an artifact or using network.
func TestPersistedSyntheticHistoryFixtureReadback(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "new-fixture")
	generateSyntheticHistoryFixture(t, dest, strings.Repeat("0", 40), time.Now().UTC().Truncate(time.Second))
	if err := validateNewHistoryFixtureDir(dest); err == nil {
		t.Fatal("a generated destination must never be reusable")
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name() != "manifest.json" || entries[1].Name() != "synthetic-history.sqlite" {
		t.Fatalf("export must contain only closed database and manifest: %v", entries)
	}
	b, err := os.ReadFile(filepath.Join(dest, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest historyFixtureManifest
	if err := json.Unmarshal(b, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Namespace != historyFixtureNamespace || len(manifest.Nodes) != 36 || len(manifest.Observations) != 5 || manifest.Readback.InventoryTotal != 36 {
		t.Fatalf("incomplete synthetic manifest: %+v", manifest)
	}
}

type historyFixtureNode struct {
	ID       string `json:"logical_id"`
	Name     string `json:"display_name"`
	Revision int64  `json:"connection_revision"`
	Active   bool   `json:"active"`
	Scenario string `json:"scenario"`
}

type historyFixtureObservation struct {
	ID         string              `json:"observation_id"`
	RunID      string              `json:"run_id"`
	NodeID     string              `json:"node_logical_id"`
	Revision   int64               `json:"connection_revision"`
	At         time.Time           `json:"observed_at"`
	Verdict    domain.ProbeVerdict `json:"verdict"`
	Throughput *float64            `json:"throughput_kib_s,omitempty"`
}

type historyFixtureReadback struct {
	InventoryTotal int                                     `json:"enabled_source_inventory_total"`
	ActiveTotal    int                                     `json:"active_candidate_total"`
	PageIDs        [][]string                              `json:"page_ids_size_20"`
	Assertions     []string                                `json:"assertions"`
	Capabilities   map[string]inventory.NodeCapabilityView `json:"scenario_capabilities"`
}

type historyFixtureManifest struct {
	Namespace      string                      `json:"namespace"`
	SourceSHA      string                      `json:"source_sha"`
	GeneratedAt    time.Time                   `json:"generated_at"`
	ReferenceTime  time.Time                   `json:"reference_time"`
	SourceID       string                      `json:"source_id"`
	SourceRevision string                      `json:"source_revision"`
	FetchID        string                      `json:"fetch_id"`
	Note           string                      `json:"note"`
	Nodes          []historyFixtureNode        `json:"nodes"`
	Observations   []historyFixtureObservation `json:"observations"`
	Readback       historyFixtureReadback      `json:"readback"`
}

func generateSyntheticHistoryFixture(t *testing.T, dest, sha string, now time.Time) {
	t.Helper()
	if err := validateNewHistoryFixtureDir(dest); err != nil {
		t.Fatal(err)
	}
	// Mkdir, not MkdirAll: destination must be new, under an existing real parent.
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dest, "synthetic-history.sqlite")
	file, err := os.OpenFile(dbPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := sqlite.OpenAndMigrate(ctx, sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	subs := sqlite.NewSubscriptionRepository(db)
	fetches := sqlite.NewSubscriptionFetchRepository(db)
	nodes := sqlite.NewNodeRepository(db)
	sources := sqlite.NewNodeSourceRepository(db)
	runs := sqlite.NewProbeRunRepository(db)
	observations := sqlite.NewProbeObservationRepository(db)
	created := now.Add(-8 * 24 * time.Hour)
	if domain.ValidateUUIDv7(historyFixtureSourceID) != nil || domain.ValidateUUIDv7(historyFixtureFetchID) != nil {
		t.Fatal("synthetic source/fetch IDs must satisfy API ID validation")
	}
	sub := &domain.Subscription{
		ID: historyFixtureSourceID, Name: "SYNTHETIC HISTORY FIXTURE - NO NETWORK",
		SourceURLSecretRef: "https://source.synthetic-fixture.test/inert", Enabled: true,
		Revision: "synthetic-source-revision-1", CreatedAt: created, UpdatedAt: created,
		// Keep enabled inventory membership without scheduling network work during
		// the acceptance window; instance networking must also be isolated.
		RefreshPolicy: domain.RefreshPolicy{IntervalSeconds: 31536000, TimeoutSeconds: 1, MaxResponseBytes: 1024},
		Config:        domain.SubscriptionConfig{ProbePolicy: &domain.SubscriptionProbePolicy{Mode: domain.ProbePolicyModeDisabled}},
	}
	if err := subs.Create(ctx, sub); err != nil {
		t.Fatal(err)
	}
	fetch := &domain.SubscriptionFetch{
		ID: historyFixtureFetchID, SubscriptionID: sub.ID, StartedAt: created, FinishedAt: &created,
		Outcome: domain.FetchOutcomeSuccess, NodesParsed: 36, NodesValid: 36,
		ContentDigest: "synthetic-persisted-fixture-not-a-fetch",
	}
	if err := fetches.Create(ctx, fetch); err != nil {
		t.Fatal(err)
	}
	manifest := historyFixtureManifest{
		Namespace: historyFixtureNamespace, SourceSHA: sha, ReferenceTime: now,
		SourceID: sub.ID, SourceRevision: sub.Revision, FetchID: fetch.ID,
		Note: "Synthetic persisted rendering facts, not produced probe/fetch successes. Terminal run headers intentionally have no execution item ledger; no real network operation occurred. Use only in a new owned isolated instance with external networking disabled. No refresh/probe controls should be activated against these inert .test endpoints.",
	}
	labels := []string{"old-positive-current-revision", "positive-before-connection-change", "positive-then-latest-failure", "explicitly-stale-positive", "unobserved"}
	allNodes := make([]domain.Node, 36)
	for i := range allNodes {
		scenario := "pagination-unobserved"
		if i < len(labels) {
			scenario = labels[i]
		}
		if i == 35 {
			scenario = "inactive-selectable-enabled-source"
		}
		server := fmt.Sprintf("node-%02d.synthetic-fixture.test", i+1)
		node := domain.Node{
			LogicalID: domain.ComputeNodeLogicalID(domain.ProtocolSS, server, 443, nil),
			Protocol:  domain.ProtocolSS, DisplayName: fmt.Sprintf("SYNTHETIC %02d %s", i+1, scenario),
			Server: server, Port: 443, Active: i != 35, CreatedAt: created, UpdatedAt: created,
			Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "INERT-SYNTHETIC-FIXTURE-NOT-A-SECRET"},
		}
		if !domain.IsValidLogicalID(node.LogicalID) {
			t.Fatal("synthetic node ID must satisfy API ID validation")
		}
		if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
			t.Fatal(err)
		}
		if err := sources.Upsert(ctx, &domain.NodeSource{NodeLogicalID: node.LogicalID, SubscriptionID: sub.ID, LastSeenFetchID: fetch.ID}); err != nil {
			t.Fatal(err)
		}
		saved, err := nodes.GetByLogicalID(ctx, node.LogicalID)
		if err != nil || saved == nil || saved.ConnectionRevision < 1 {
			t.Fatalf("repository assigned node revision: node=%+v err=%v", saved, err)
		}
		allNodes[i] = *saved
		manifest.Nodes = append(manifest.Nodes, historyFixtureNode{ID: node.LogicalID, Name: node.DisplayName, Revision: saved.ConnectionRevision, Active: node.Active, Scenario: scenario})
	}
	prior := now.Add(-7 * 24 * time.Hour)
	positive := 1536.0
	attempts := []struct {
		node    int
		at      time.Time
		verdict domain.ProbeVerdict
		value   *float64
	}{
		{0, prior, domain.VerdictAvailable, &positive},
		{1, prior, domain.VerdictAvailable, &positive},
		{2, prior, domain.VerdictAvailable, &positive},
		{2, now.Add(-5 * 24 * time.Hour), domain.VerdictError, nil},
		{3, prior, domain.VerdictStale, &positive},
	}
	for i, attempt := range attempts {
		runID := fmt.Sprintf("019b0000-0000-7000-8000-%012d", 100+i)
		obsID := fmt.Sprintf("019b0000-0000-7000-8000-%012d", 200+i)
		if domain.ValidateUUIDv7(runID) != nil || domain.ValidateUUIDv7(obsID) != nil {
			t.Fatal("synthetic run/observation IDs must satisfy API ID validation")
		}
		revision := allNodes[attempt.node].ConnectionRevision
		// Repository primitives permit importing immutable historical facts for
		// tests. Do not fabricate accepted/running item transitions at old times.
		run := &domain.ProbeRun{ID: runID, IdempotencyKey: runID, ActorScope: historyFixtureNamespace,
			State: domain.ProbeRunStateSucceeded, CreatedAt: attempt.at.Add(-time.Minute), UpdatedAt: attempt.at, DeadlineAt: attempt.at.Add(time.Minute)}
		if err := runs.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
		obs := &domain.ProbeObservation{ID: obsID, ProbeRunID: runID, NodeLogicalID: allNodes[attempt.node].LogicalID,
			Kind: domain.ProbeKindSpeed, Verdict: attempt.verdict, ObservedAt: attempt.at, ConnectionRevision: &revision,
			Throughput: attempt.value, RedactedSummary: historyFixtureNamespace}
		if err := observations.Create(ctx, obs); err != nil {
			t.Fatal(err)
		}
		stored, err := observations.GetByID(ctx, obsID)
		if err != nil || stored == nil || stored.ConnectionRevision == nil || *stored.ConnectionRevision != revision || stored.ProbeRunID != runID || stored.NodeLogicalID != obs.NodeLogicalID || stored.Verdict != attempt.verdict || !stored.ObservedAt.Equal(attempt.at) || !reflect.DeepEqual(stored.Throughput, attempt.value) {
			t.Fatalf("read back synthetic observation: %+v %v", stored, err)
		}
		storedRun, err := runs.GetByID(ctx, runID)
		if err != nil || storedRun == nil || storedRun.ProgressAvailable || !storedRun.IsTerminal() || !storedRun.CreatedAt.Before(attempt.at) || !storedRun.UpdatedAt.Equal(attempt.at) {
			t.Fatalf("synthetic terminal header chronology/ledger readback: %+v %v", storedRun, err)
		}
		manifest.Observations = append(manifest.Observations, historyFixtureObservation{
			ID: stored.ID, RunID: stored.ProbeRunID, NodeID: stored.NodeLogicalID, Revision: *stored.ConnectionRevision,
			At: stored.ObservedAt, Verdict: stored.Verdict, Throughput: stored.Throughput,
		})
	}
	// Credential-only connection change keeps the stable logical ID/server.
	changed := allNodes[1]
	changed.Credentials.Password = "INERT-SYNTHETIC-CHANGED-CREDENTIAL"
	changed.UpdatedAt = now.Add(-6 * 24 * time.Hour)
	if err := nodes.UpsertBatch(ctx, []domain.Node{changed}); err != nil {
		t.Fatal(err)
	}
	saved, err := nodes.GetByLogicalID(ctx, changed.LogicalID)
	if err != nil || saved == nil || saved.ConnectionRevision <= changed.ConnectionRevision {
		t.Fatalf("connection change did not advance revision: %+v err=%v", saved, err)
	}
	allNodes[1] = *saved
	manifest.Nodes[1].Revision = saved.ConnectionRevision

	// Checkpoint and close first, then reopen and assert through the real public
	// inventory projections. Artifact is not a copy of an open/live store.
	var busy, logFrames, checkpointed int
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil || busy != 0 || logFrames != 0 || checkpointed != 0 {
		t.Fatalf("fixture checkpoint busy=%d log=%d checkpointed=%d err=%v", busy, logFrames, checkpointed, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	readDB, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readDB.Close() })
	readSubs := sqlite.NewSubscriptionRepository(readDB)
	storedSource, err := readSubs.GetByID(ctx, sub.ID)
	if err != nil || storedSource == nil || !storedSource.Enabled || storedSource.ID != sub.ID || storedSource.Revision != sub.Revision || storedSource.Config.EffectiveProbePolicy().Mode != domain.ProbePolicyModeDisabled || storedSource.RefreshPolicy.IntervalSeconds != 31536000 {
		t.Fatalf("synthetic source safety policy not retained: %v", err)
	}
	schedule, err := sqlite.NewProbeScheduleRepository(readDB).Get(ctx)
	if err != nil || schedule == nil || schedule.Enabled {
		t.Fatalf("synthetic store must have periodic probing disabled: %v", err)
	}
	readSources := sqlite.NewNodeSourceRepository(readDB)
	svc := inventory.NewService(readDB, readSubs, sqlite.NewSubscriptionFetchRepository(readDB), sqlite.NewNodeRepository(readDB), readSources, nil,
		inventory.WithProbeObservationRepository(sqlite.NewProbeObservationRepository(readDB)))
	manifest.Readback = assertSyntheticHistoryReadback(t, ctx, svc, readSources, allNodes, prior, positive)
	if err := readDB.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(dbPath + suffix); !os.IsNotExist(err) {
			t.Fatalf("closed artifact retains sqlite sidecar %s (err=%v)", suffix, err)
		}
	}
	manifest.GeneratedAt = time.Now().UTC()
	f, err := os.OpenFile(filepath.Join(dest, "manifest.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(manifest); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertSyntheticHistoryReadback(t *testing.T, ctx context.Context, svc *inventory.Service, sources domain.NodeSourceRepository, nodes []domain.Node, prior time.Time, positive float64) historyFixtureReadback {
	t.Helper()
	r := historyFixtureReadback{Capabilities: make(map[string]inventory.NodeCapabilityView)}
	listed := make(map[string]inventory.NodeView)
	for page := 1; page <= 2; page++ {
		views, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, SortBy: "display_name", Pagination: domain.Pagination{Page: page, PageSize: 20}})
		want := 20
		if page == 2 {
			want = 16
		}
		if err != nil || total != 36 || len(views) != want {
			t.Fatalf("enabled-source inventory page=%d total=%d count=%d err=%v", page, total, len(views), err)
		}
		r.InventoryTotal = total
		ids := make([]string, 0, len(views))
		for _, view := range views {
			if _, duplicate := listed[view.LogicalID]; duplicate {
				t.Fatalf("page overlap for %s", view.LogicalID)
			}
			listed[view.LogicalID] = view
			ids = append(ids, view.LogicalID)
		}
		r.PageIDs = append(r.PageIDs, ids)
	}
	if len(listed) != 36 {
		t.Fatalf("pagination union=%d", len(listed))
	}
	_, activeTotal, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, ActiveOnly: true, Pagination: domain.Pagination{Page: 1, PageSize: 20}})
	if err != nil || activeTotal != 35 {
		t.Fatalf("active candidate total=%d err=%v", activeTotal, err)
	}
	r.ActiveTotal = activeTotal
	for i, node := range nodes {
		view, found := listed[node.LogicalID]
		if !found {
			t.Fatalf("inventory omitted %s", node.LogicalID)
		}
		links, err := sources.ListByNode(ctx, node.LogicalID)
		if err != nil || len(links) != 1 || links[0].SubscriptionID != historyFixtureSourceID || links[0].LastSeenFetchID != historyFixtureFetchID {
			t.Fatalf("source/fetch association=%+v err=%v", links, err)
		}
		detail, err := svc.GetNodeDetailWithRisk(ctx, node.LogicalID, "")
		if err != nil {
			t.Fatal(err)
		}
		detailView := detail.ToNodeView()
		if !reflect.DeepEqual(view.Capabilities, detailView.Capabilities) || view.ConnectionRevision != node.ConnectionRevision || detailView.ConnectionRevision != node.ConnectionRevision || view.ProbeEligibility != detailView.ProbeEligibility {
			t.Fatalf("list/detail/revision/eligibility mismatch for %s", node.LogicalID)
		}
		wantEligibility := inventory.NodeProbeEligibility{Eligible: true, Reason: "eligible"}
		if !node.Active {
			wantEligibility = inventory.NodeProbeEligibility{Reason: "inactive"}
		}
		if view.ProbeEligibility != wantEligibility {
			t.Fatalf("inventory admission for %s=%+v want %+v", node.LogicalID, view.ProbeEligibility, wantEligibility)
		}
		if i >= 4 {
			if !view.ProbeMissing || len(view.Capabilities) != 0 {
				t.Fatalf("unobserved node has invented evidence: %+v", view)
			}
			continue
		}
		cap := view.Capabilities["speed"]
		r.Capabilities[node.LogicalID] = cap
		switch i {
		case 0:
			if cap.Verdict != domain.VerdictAvailable || cap.Stale || cap.StaleReason != "" || cap.Throughput == nil || *cap.Throughput != positive || !cap.ObservedAt.Equal(prior) || cap.PreviousSpeed != nil {
				t.Fatalf("seven-day sample lost matching-revision currentness/value/time: %+v", cap)
			}
		case 1:
			if cap.Verdict != domain.VerdictAvailable || !cap.Stale || cap.StaleReason != "connection_revision_mismatch" || cap.Throughput == nil || *cap.Throughput != positive || !cap.ObservedAt.Equal(prior) {
				t.Fatalf("prior-revision sample lost value/time/reason: %+v", cap)
			}
		case 2:
			if cap.Verdict != domain.VerdictError || cap.Throughput != nil || cap.PreviousSpeed == nil || cap.PreviousSpeed.Throughput != positive || cap.PreviousSpeed.ConnectionRevision == nil || *cap.PreviousSpeed.ConnectionRevision != node.ConnectionRevision || !cap.PreviousSpeed.ObservedAt.Equal(prior) || cap.PreviousSpeed.StaleReason != "latest_attempt_not_usable" || !cap.ObservedAt.Equal(prior.Add(48*time.Hour)) {
				t.Fatalf("failure conflated with historical speed: %+v", cap)
			}
		case 3:
			if cap.Verdict != domain.VerdictStale || !cap.Stale || cap.StaleReason != "probe_marked_stale" || cap.Throughput == nil || *cap.Throughput != positive || !cap.ObservedAt.Equal(prior) {
				t.Fatalf("explicitly stale positive lost reason/value/time: %+v", cap)
			}
		}
	}
	inactive := listed[nodes[35].LogicalID]
	if inactive.Active {
		t.Fatal("inactive inventory node became active")
	}
	r.Assertions = []string{"closed/reopened DB readback", "periodic probes disabled; source probe policy disabled; one-year refresh interval", "enabled source/current fetch links for every node", "20+16 disjoint server pages", "35 active eligible candidates, 36 selectable inventory entries; inactive reason explicit", "list/detail capability and eligibility parity", "seven-day positive remains current at matching revision", "connection change retains old value/time and mismatch reason", "latest failure separate from previous positive/value/time", "explicit stale reason retained", "unobserved nodes have no invented observations"}
	return r
}

func validateNewHistoryFixtureDir(raw string) error {
	if strings.TrimSpace(raw) == "" || !filepath.IsAbs(raw) || filepath.Clean(raw) != raw || raw == string(filepath.Separator) {
		return fmt.Errorf("fixture destination must be a canonical absolute non-root NEW path")
	}
	for p := raw; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err == nil {
			if p == raw {
				return fmt.Errorf("fixture destination already exists")
			}
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("fixture ancestor must be a real directory")
			}
		} else if !os.IsNotExist(err) || p != raw {
			return fmt.Errorf("fixture destination parent must exist and be accessible")
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}

func TestPersistedSyntheticHistoryFixtureRefusesUnsafeDestinations(t *testing.T) {
	parent := t.TempDir()
	file := filepath.Join(parent, "existing-file")
	if err := os.WriteFile(file, []byte("must remain untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "symlink")
	if err := os.Symlink(parent, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(parent, "dangling")
	if err := os.Symlink(filepath.Join(parent, "absent"), dangling); err != nil {
		t.Fatal(err)
	}
	paths := []string{"", "   ", ".", "/", "relative/fixture", parent, file, link, dangling, filepath.Join(link, "child"), filepath.Join(dangling, "child"), filepath.Join(file, "child"), filepath.Join(parent, "missing-parent", "child"), parent + "/../unsafe"}
	for _, path := range paths {
		if err := validateNewHistoryFixtureDir(path); err == nil {
			t.Errorf("accepted unsafe fixture path %q", path)
		}
	}
	if err := validateNewHistoryFixtureDir(filepath.Join(parent, "new-fixture")); err != nil {
		t.Fatalf("refused safe NEW fixture path: %v", err)
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != "must remain untouched" {
		t.Fatalf("refusal modified preexisting data: %q %v", b, err)
	}
}
