package inventory_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

// Insert after the real latest-attempt read and before the service's sample read,
// reproducing concurrent probe completion without timing-dependent goroutines.
type speedSampleAfterLatestReadRepository struct {
	domain.ProbeObservationRepository
	afterLatestRead func(context.Context) error
	sampleReads     int
}

func (r *speedSampleAfterLatestReadRepository) ListLatestUsableSpeedSamplesByNodes(ctx context.Context, ids []string) (map[string]domain.ProbeObservation, error) {
	r.sampleReads++
	return r.ProbeObservationRepository.ListLatestUsableSpeedSamplesByNodes(ctx, ids)
}

func (r *speedSampleAfterLatestReadRepository) ListLatestByNodes(ctx context.Context, nodeIDs []string, kinds []domain.ProbeKind) (map[string]map[domain.ProbeKind]domain.ProbeObservation, error) {
	latest, err := r.ProbeObservationRepository.ListLatestByNodes(ctx, nodeIDs, kinds)
	if err != nil {
		return nil, err
	}
	if insert := r.afterLatestRead; insert != nil {
		r.afterLatestRead = nil
		if err := insert(ctx); err != nil {
			return nil, err
		}
	}
	return latest, nil
}

func TestInventorySpeedSampleArrivingBetweenReads(t *testing.T) {
	for _, entry := range []string{"list", "detail"} {
		for _, initial := range []string{"no_observations", "baseline_only", "failed_speed"} {
			t.Run(entry+"/"+initial, func(t *testing.T) {
				ctx := context.Background()
				db, subs, fetches, nodes, sources := setupTestEnv(t)
				node := domain.Node{LogicalID: "arriving-speed", DisplayName: "Arriving speed", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true}
				if err := nodes.UpsertBatch(ctx, []domain.Node{node}); err != nil {
					t.Fatal(err)
				}
				saved, err := nodes.GetByLogicalID(ctx, node.LogicalID)
				if err != nil {
					t.Fatal(err)
				}
				observations := sqlite.NewProbeObservationRepository(db)
				at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
				throughput := 2048.0
				sample := domain.ProbeObservation{
					ID: "arriving-speed-result", ProbeRunID: "arriving-speed-run", NodeLogicalID: node.LogicalID,
					Kind: domain.ProbeKindSpeed, Verdict: domain.VerdictAvailable, ObservedAt: at,
					ConnectionRevision: &saved.ConnectionRevision, Throughput: &throughput,
				}
				initialAt := at.Add(time.Minute)
				if initial != "no_observations" {
					kind, verdict := domain.ProbeKindBaseline, domain.VerdictAvailable
					if initial == "failed_speed" {
						kind, verdict = domain.ProbeKindSpeed, domain.VerdictError
					}
					if err := observations.Create(ctx, &domain.ProbeObservation{
						ID: "initial-result", ProbeRunID: "initial-run", NodeLogicalID: node.LogicalID,
						Kind: kind, Verdict: verdict, ObservedAt: initialAt, ConnectionRevision: &saved.ConnectionRevision,
					}); err != nil {
						t.Fatal(err)
					}
				}
				repo := &speedSampleAfterLatestReadRepository{
					ProbeObservationRepository: observations,
					afterLatestRead: func(ctx context.Context) error {
						return observations.Create(ctx, &sample)
					},
				}
				svc := inventory.NewService(db, subs, fetches, nodes, sources, nil, inventory.WithProbeObservationRepository(repo))
				read := func() inventory.NodeView {
					t.Helper()
					if entry == "detail" {
						detail, err := svc.GetNodeDetailWithRisk(ctx, node.LogicalID, "")
						if err != nil {
							t.Fatal(err)
						}
						return detail.ToNodeView()
					}
					views, total, err := svc.ListNodesReadModel(ctx, domain.NodeFilter{Scope: domain.NodeScopeAllAssets, Pagination: domain.Pagination{Page: 1, PageSize: 10}})
					if err != nil || total != 1 || len(views) != 1 {
						t.Fatalf("list total=%d len=%d err=%v", total, len(views), err)
					}
					return views[0]
				}
				assertFailedWithHistory := func(view inventory.NodeView) {
					t.Helper()
					cap := view.Capabilities["speed"]
					if cap.Verdict != domain.VerdictError || cap.Throughput != nil || !cap.ObservedAt.Equal(initialAt) || cap.Stale {
						t.Fatalf("historical success replaced latest failure: %+v", cap)
					}
					previous := cap.PreviousSpeed
					if previous == nil || previous.Throughput != throughput || !previous.ObservedAt.Equal(at) || previous.ConnectionRevision == nil || *previous.ConnectionRevision != saved.ConnectionRevision || previous.StaleReason != "latest_attempt_not_usable" {
						t.Fatalf("historical value/currentness lost: %+v", previous)
					}
					if view.LastProbedAt == nil || !view.LastProbedAt.Equal(initialAt) {
						t.Fatalf("historical sample replaced latest attempt time: %v", view.LastProbedAt)
					}
				}

				view := read()
				if repo.afterLatestRead != nil {
					t.Fatal("read did not reach the repository seam")
				}
				if stored, err := observations.GetByID(ctx, sample.ID); err != nil || stored == nil {
					t.Fatalf("sample did not arrive between reads: stored=%+v err=%v", stored, err)
				}
				if initial == "failed_speed" {
					assertFailedWithHistory(view)
				} else {
					if cap, exists := view.Capabilities["speed"]; exists {
						t.Fatalf("sample invented a latest speed attempt: %+v", cap)
					}
					if initial == "no_observations" && (view.Capabilities != nil || !view.ProbeMissing || view.HealthStatus != "unknown" || view.LastProbedAt != nil) {
						t.Fatalf("empty latest snapshot was changed: %+v", view)
					}
					if initial == "baseline_only" && (view.ProbeMissing || view.Capabilities["baseline"].Verdict != domain.VerdictAvailable || view.LastProbedAt == nil || !view.LastProbedAt.Equal(initialAt)) {
						t.Fatalf("baseline projection was changed: %+v", view)
					}
				}

				// The next ordinary refresh reads the persisted result coherently.
				view = read()
				wantReads := 0
				if initial == "failed_speed" {
					wantReads = 2
				}
				if repo.sampleReads != wantReads {
					t.Fatalf("history reads=%d want=%d", repo.sampleReads, wantReads)
				}
				if initial == "failed_speed" {
					assertFailedWithHistory(view)
				} else {
					cap := view.Capabilities["speed"]
					if cap.Verdict != domain.VerdictAvailable || cap.Stale || cap.StaleReason != "" || cap.Throughput == nil || *cap.Throughput != throughput || !cap.ObservedAt.Equal(at) || cap.PreviousSpeed != nil || view.ProbeMissing {
						t.Fatalf("next refresh lost the actual sample: %+v", cap)
					}
				}
			})
		}
	}
}
