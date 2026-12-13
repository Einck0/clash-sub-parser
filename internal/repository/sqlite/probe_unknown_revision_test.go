package sqlite

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

// Missing attribution must not resurrect an old success, including after its
// run expires. Use a head different from the base row and a one-nanosecond
// boundary around a raw whole-second timestamp with no attempted_at.
func TestCurrentBaselineUnknownRevisionSurvivesRetentionAndRecovers(t *testing.T) {
	db := setupNodeProjectionDB(t)
	ctx := context.Background()
	nodes := NewNodeRepository(db)
	runs := NewProbeRunRepository(db)
	observations := NewProbeObservationRepository(db)
	versions := NewNodeConnectionVersionRepository(db)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	const nodeID = "unknown-revision-current"
	if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, CreatedAt: base, UpdatedAt: base}}); err != nil {
		t.Fatal(err)
	}
	if err := versions.Save(ctx, &domain.NodeConnectionVersion{NodeLogicalID: nodeID, ConnectionRevision: 2, EffectiveConfigJSON: `{"server":"192.0.2.2","port":8388,"credentials":{}}`, ConfigFingerprint: "synthetic-head-2", CreatedAt: base}); err != nil {
		t.Fatal(err)
	}
	if err := versions.SetHead(ctx, nodeID, 2, base); err != nil {
		t.Fatal(err)
	}
	var baseRevision int64
	if err := db.QueryRow(`SELECT connection_revision FROM nodes WHERE logical_id=?`, nodeID).Scan(&baseRevision); err != nil || baseRevision != 1 {
		t.Fatalf("fixture must retain base1/head2: base=%d err=%v", baseRevision, err)
	}
	for _, fixture := range []struct {
		id string
		at time.Time
	}{{"expired-attempts", base}, {"retained-keeper", base.Add(time.Hour)}} {
		if err := runs.Create(ctx, &domain.ProbeRun{ID: fixture.id, IdempotencyKey: fixture.id, State: domain.ProbeRunStateSucceeded, CreatedAt: fixture.at, DeadlineAt: fixture.at.Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	all := []domain.ProbeObservation{}
	add := func(id, runID string, revision int64, start, finish time.Time) {
		t.Helper()
		obs := domain.ProbeObservation{ID: id, ProbeRunID: runID, NodeLogicalID: nodeID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ConnectionRevision: &revision, LatencyMS: 50, ObservedAt: finish, Attempt: &domain.ProbeAttemptEvidence{Executed: true, Category: "success", StartedAt: start, FinishedAt: finish}}
		if err := observations.Create(ctx, &obs); err != nil {
			t.Fatal(err)
		}
		all = append(all, obs)
	}
	check := func(id string, want domain.BaselineHealth) {
		t.Helper()
		latest, err := observations.ListLatestByNodes(ctx, []string{nodeID}, []domain.ProbeKind{domain.ProbeKindBaseline})
		if err != nil {
			t.Fatal(err)
		}
		got := latest[nodeID][domain.ProbeKindBaseline]
		health, latency := domain.EvaluateBaselineHealth(&got, 2, base.Add(time.Hour), 0)
		if got.ID != id || health != want || latency != (want == domain.BaselineHealthy) || (want == domain.BaselineUnknown && got.ConnectionRevision != nil) {
			t.Fatalf("selection/attribution/health changed: obs=%+v health=%s latency=%t want=%s/%s", got, health, latency, id, want)
		}
		for _, order := range [][]domain.ProbeObservation{all, reverseObservations(all)} {
			if gotHealth := domain.ClassifyNodeHealthFromSlice(order, 2, base.Add(time.Hour), 0); string(gotHealth) != string(want) {
				t.Fatalf("domain/SQLite selection divergence: got=%s want=%s", gotHealth, want)
			}
		}
		for _, status := range []string{"healthy", "unhealthy", "unknown"} {
			_, count, err := nodes.List(ctx, domain.NodeFilter{LogicalIDs: []string{nodeID}, HealthStatuses: []string{status}, Pagination: domain.Pagination{Page: 1, PageSize: 10}})
			wantCount := 0
			if status == string(want) {
				wantCount = 1
			}
			if err != nil || count != wantCount {
				t.Fatalf("filter %s count=%d want=%d err=%v", status, count, wantCount, err)
			}
		}
	}
	add("known-head-success", "expired-attempts", 2, base.Add(time.Second-time.Nanosecond), base.Add(4*time.Second))
	check("known-head-success", domain.BaselineHealthy)
	// Preserve original NULL attribution and let attempted_at's empty default
	// exercise the exact observed-time fallback, rather than repository writes.
	if _, err := db.Exec(`INSERT INTO probe_observations(id,probe_run_id,node_logical_id,kind,verdict,connection_revision,observed_at,latency_ms,redacted_summary) VALUES (?,'expired-attempts',?,'baseline','available',NULL,?,55,'synthetic unattributed result')`, "new-unattributed", nodeID, base.Add(time.Second).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	all = append(all, domain.ProbeObservation{ID: "new-unattributed", NodeLogicalID: nodeID, Kind: domain.ProbeKindBaseline, Verdict: domain.VerdictAvailable, ObservedAt: base.Add(time.Second), LatencyMS: 55})
	add("late-old-connection", "expired-attempts", 1, base.Add(5*time.Second), base.Add(6*time.Second))
	check("new-unattributed", domain.BaselineUnknown)
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := db.QueryRow(`SELECT COUNT(*) FROM probe_runs WHERE id='expired-attempts'`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("old run not actually pruned count=%d err=%v", remaining, err)
	}
	check("new-unattributed", domain.BaselineUnknown)
	// One nanosecond after the raw whole-second result must recover even though
	// an unpadded trailing Z would otherwise sort after the fractional time.
	add("current-head-recovery", "retained-keeper", 2, base.Add(time.Second+time.Nanosecond), base.Add(8*time.Second))
	check("current-head-recovery", domain.BaselineHealthy)
}

func reverseObservations(in []domain.ProbeObservation) []domain.ProbeObservation {
	out := append([]domain.ProbeObservation(nil), in...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
