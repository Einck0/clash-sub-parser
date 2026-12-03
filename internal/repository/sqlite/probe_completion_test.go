package sqlite

import (
	"context"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestProbeCompletionCapturesExactFactsBeforePruneAndDiscardsRollback(t *testing.T) {
	for _, failPrune := range []bool{false, true} {
		t.Run(map[bool]string{false: "committed", true: "rollback"}[failPrune], func(t *testing.T) {
			ctx := context.Background()
			db, _ := retentionDB(t)
			node := retentionNode(t, db, "completion")
			now := time.Now().UTC()
			seedRetentionProvider(t, db, now)
			runs := NewProbeRunRepository(db)
			run := &domain.ProbeRun{ID: "completion-old", IdempotencyKey: "completion-old", ActorScope: "maintenance", State: domain.ProbeRunStateQueued, CreatedAt: now.Add(-2 * time.Hour), DeadlineAt: now.Add(time.Hour)}
			kinds := []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindIPRisk, domain.ProbeKindGeo}
			if err := runs.(domain.ProbePlannedRunRepository).CreatePlanned(ctx, run, []domain.Node{node}, kinds); err != nil {
				t.Fatal(err)
			}
			ledger := runs.(domain.ProbeItemRepository)
			for _, kind := range kinds[:2] {
				id := domain.ProbeItemID(run.ID, node.LogicalID, kind)
				for _, state := range []string{"queued", "running"} {
					if err := ledger.TransitionItem(ctx, id, state, ""); err != nil {
						t.Fatal(err)
					}
				}
				obs := &domain.ProbeObservation{ID: string(kind), ProbeRunID: run.ID, NodeLogicalID: node.LogicalID, Kind: kind, Verdict: domain.VerdictAvailable, ConnectionRevision: &node.ConnectionRevision, ObservedAt: now, Attempt: &domain.ProbeAttemptEvidence{Executed: true, BodyBytes: 123, Category: "success"}}
				if err := NewProbeObservationRepository(db).Create(ctx, obs); err != nil {
					t.Fatal(err)
				}
				if kind == domain.ProbeKindIPRisk {
					seedRetentionRisk(t, db, "source", node.LogicalID, obs.ID, now)
				}
			}
			if err := ledger.TransitionItem(ctx, domain.ProbeItemID(run.ID, node.LogicalID, domain.ProbeKindGeo), "skipped", "budget_not_executed"); err != nil {
				t.Fatal(err)
			}
			if err := runs.(domain.ProbeItemResultErrorRepository).RecordItemResultError(ctx, domain.ProbeItemID(run.ID, node.LogicalID, domain.ProbeKindIPRisk), "risk_result_save_failed"); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 10; i++ {
				id := string(rune('a' + i))
				if err := runs.Create(ctx, &domain.ProbeRun{ID: id, IdempotencyKey: id, State: domain.ProbeRunStateSucceeded, CreatedAt: now.Add(-time.Hour), UpdatedAt: now, DeadlineAt: now.Add(time.Hour)}); err != nil {
					t.Fatal(err)
				}
			}
			if failPrune {
				if _, err := db.Exec(`CREATE TRIGGER fail_completion_prune BEFORE DELETE ON probe_runs WHEN OLD.id='completion-old' BEGIN SELECT RAISE(ABORT,'completion fixture rollback'); END`); err != nil {
					t.Fatal(err)
				}
			}
			completion, captureErr, persistErr := runs.(domain.ProbeRunCompletionRepository).UpdateOutcomeWithCompletion(ctx, run.ID, domain.ProbeRunStateFailed, "risk_result_save_failed")
			if failPrune {
				if completion != nil || persistErr == nil || !strings.Contains(persistErr.Error(), "completion fixture rollback") {
					t.Fatalf("uncommitted snapshot escaped: %+v %v %v", completion, captureErr, persistErr)
				}
				current, err := runs.GetByID(ctx, run.ID)
				if err != nil || current.IsTerminal() {
					t.Fatalf("terminal write not rolled back: %+v %v", current, err)
				}
				return
			}
			if persistErr != nil || captureErr != nil || completion == nil || len(completion.Items) != 3 || len(completion.Observations) != 2 || completion.Run.State != domain.ProbeRunStateFailed {
				t.Fatalf("snapshot=%+v capture=%v persistence=%v", completion, captureErr, persistErr)
			}
			if _, err := runs.GetByID(ctx, run.ID); err == nil {
				t.Fatal("snapshot pinned full history")
			}
			for _, item := range completion.Items {
				if item.Kind == domain.ProbeKindIPRisk && (item.ResultError != "risk_result_save_failed" || item.State != "completed" || item.ObservationID == nil) {
					t.Fatalf("lost downstream failure: %+v", item)
				}
			}
			for _, obs := range completion.Observations {
				if obs.Kind == domain.ProbeKindIPRisk && (obs.RiskSource == nil || obs.RiskSource.Provider != "scamalytics") {
					t.Fatalf("lost canonical source: %+v", obs)
				}
			}
			completion, captureErr, persistErr = runs.(domain.ProbeRunCompletionRepository).UpdateOutcomeWithCompletion(ctx, run.ID, domain.ProbeRunStateFailed, "")
			if completion != nil || captureErr == nil || persistErr != nil {
				t.Fatalf("receipt pretended full report: %+v %v %v", completion, captureErr, persistErr)
			}
		})
	}
}
