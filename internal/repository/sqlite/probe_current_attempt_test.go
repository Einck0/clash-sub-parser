package sqlite

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

// Actual SQLite ranking, canonical health and SQL filters must agree after
// failure, recovery and an unexecuted request. Late older work cannot win.
func TestCurrentBaselineFollowsAttemptNotCompletion(t *testing.T) {
	db := setupNodeProjectionDB(t)
	ctx := context.Background()
	nodes := NewNodeRepository(db)
	observations := NewProbeObservationRepository(db)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	revision := int64(1)
	const nodeID = "current-attempt-node"
	if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: nodeID, DisplayName: "Fixture", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, ConnectionRevision: revision, CreatedAt: base, UpdatedAt: base}}); err != nil {
		t.Fatal(err)
	}
	if err := NewProbeRunRepository(db).Create(ctx, &domain.ProbeRun{ID: "current-attempt-run", IdempotencyKey: "current-attempt-run", State: domain.ProbeRunStateSucceeded, DeadlineAt: base.Add(time.Hour), CreatedAt: base}); err != nil {
		t.Fatal(err)
	}
	all := []domain.ProbeObservation{}
	check := func(id string, health domain.BaselineHealth, latency bool) {
		t.Helper()
		latest, err := observations.ListLatestByNodes(ctx, []string{nodeID}, []domain.ProbeKind{domain.ProbeKindBaseline})
		if err != nil {
			t.Fatal(err)
		}
		got := latest[nodeID][domain.ProbeKindBaseline]
		if got.ID != id {
			t.Fatalf("latest=%s, want %s", got.ID, id)
		}
		actualHealth, actualLatency := domain.EvaluateBaselineHealth(&got, revision, base.Add(time.Hour), 0)
		if actualHealth != health || actualLatency != latency {
			t.Fatalf("current result %s: health=%s latency=%t", id, actualHealth, actualLatency)
		}
		if sliceHealth := domain.ClassifyNodeHealthFromSlice(all, revision, base.Add(time.Hour), 0); string(sliceHealth) != string(health) {
			t.Fatalf("domain slice health=%s, SQL-selected health=%s", sliceHealth, health)
		}
		_, count, err := nodes.List(ctx, domain.NodeFilter{LogicalIDs: []string{nodeID}, HealthStatuses: []string{string(health)}, Pagination: domain.Pagination{Page: 1, PageSize: 10}})
		if err != nil || count != 1 {
			t.Fatalf("SQL health filter divergence for %s: count=%d err=%v", health, count, err)
		}
	}
	add := func(id string, rev int64, started, finished time.Time, verdict domain.ProbeVerdict, executed bool) {
		t.Helper()
		category := "fail"
		if !executed {
			category = "environment"
		} else if verdict == domain.VerdictAvailable {
			category = "success"
		}
		obs := domain.ProbeObservation{ID: id, ProbeRunID: "current-attempt-run", NodeLogicalID: nodeID, Kind: domain.ProbeKindBaseline, Verdict: verdict, LatencyMS: 50, ConnectionRevision: &rev, ObservedAt: finished, Attempt: &domain.ProbeAttemptEvidence{Executed: executed, Category: category, StartedAt: started, FinishedAt: finished}}
		if err := observations.Create(ctx, &obs); err != nil {
			t.Fatal(err)
		}
		all = append(all, obs)
	}
	add("initial-success", revision, base, base.Add(time.Second), domain.VerdictAvailable, true)
	check("initial-success", domain.BaselineHealthy, true)
	add("new-failure", revision, base.Add(300*time.Millisecond), base.Add(2*time.Second), domain.VerdictError, true)
	check("new-failure", domain.BaselineUnhealthy, false)
	add("late-old-success", revision, base.Add(200*time.Millisecond), base.Add(3*time.Second), domain.VerdictAvailable, true)
	check("new-failure", domain.BaselineUnhealthy, false)
	add("recovery", revision, base.Add(4*time.Second), base.Add(5*time.Second), domain.VerdictAvailable, true)
	check("recovery", domain.BaselineHealthy, true)
	add("not-executed", revision, base.Add(6*time.Second), base.Add(7*time.Second), domain.VerdictSkipped, false)
	check("not-executed", domain.BaselineUnknown, false)
	add("late-old-connection", revision-1, base.Add(8*time.Second), base.Add(9*time.Second), domain.VerdictAvailable, true)
	check("not-executed", domain.BaselineUnknown, false)
}
