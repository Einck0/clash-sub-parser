package sqlite_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestProbeRunTerminalStateCannotBeOverwritten(t *testing.T) {
	db, _ := setupTestDB(t)
	defer db.Close()
	repo := sqlite.NewProbeRunRepository(db)
	ctx := context.Background()
	for _, terminal := range []domain.ProbeRunState{domain.ProbeRunStateSucceeded, domain.ProbeRunStateFailed, domain.ProbeRunStateCancelled, domain.ProbeRunStateExpired} {
		t.Run(string(terminal), func(t *testing.T) {
			now := time.Now().UTC()
			run := &domain.ProbeRun{ID: domain.MustNewUUIDv7(), IdempotencyKey: string(terminal), ActorScope: "test", State: domain.ProbeRunStateRunning, CreatedAt: now, UpdatedAt: now, DeadlineAt: now.Add(time.Hour)}
			if err := repo.Create(ctx, run); err != nil {
				t.Fatal(err)
			}
			if err := repo.UpdateState(ctx, run.ID, terminal); err != nil {
				t.Fatal(err)
			}
			for _, late := range []domain.ProbeRunState{domain.ProbeRunStateRunning, domain.ProbeRunStateSucceeded, domain.ProbeRunStateCancelled} {
				err := repo.UpdateState(ctx, run.ID, late)
				if late == terminal && err != nil {
					t.Fatal(err)
				}
				if late != terminal && err == nil {
					t.Fatalf("late %s replaced %s", late, terminal)
				}
			}
			got, err := repo.GetByID(ctx, run.ID)
			if err != nil || got.State != terminal {
				t.Fatalf("persisted=%+v error=%v", got, err)
			}
		})
	}
}

func TestProbeHistoryRetentionNeverDeletesActiveWork(t *testing.T) {
	db, _ := setupTestDB(t)
	defer db.Close()
	runs := sqlite.NewProbeRunRepository(db)
	batches := sqlite.NewProbeScheduleRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	for i, state := range []domain.ProbeRunState{domain.ProbeRunStateQueued, domain.ProbeRunStateRunning, domain.ProbeRunStateSucceeded, domain.ProbeRunStateFailed} {
		stamp := now.Add(-48*time.Hour + time.Duration(i)*time.Second)
		id := "retention-" + string(state)
		run := &domain.ProbeRun{ID: id, IdempotencyKey: id, ActorScope: "test", State: state, CreatedAt: stamp, UpdatedAt: stamp, DeadlineAt: now.Add(time.Hour)}
		if err := runs.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
		batchState := domain.ProbeBatchState(state)
		if state == domain.ProbeRunStateQueued {
			batchState = domain.ProbeBatchStatePending
		}
		if err := batches.CreateBatch(ctx, &domain.ProbeBatch{ID: id, State: batchState, Generation: 1, WindowAt: stamp, CreatedAt: stamp, UpdatedAt: stamp, RunIDs: []string{id}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := runs.PruneHistory(ctx, 1); err != nil {
		t.Fatal(err)
	}
	for _, state := range []domain.ProbeRunState{domain.ProbeRunStateQueued, domain.ProbeRunStateRunning, domain.ProbeRunStateFailed} {
		id := "retention-" + string(state)
		if _, err := runs.GetByID(ctx, id); err != nil {
			t.Errorf("retained run %s: %v", id, err)
		}
		if _, err := batches.GetBatchByID(ctx, id); err != nil {
			t.Errorf("retained batch %s: %v", id, err)
		}
	}
	if _, err := runs.GetByID(ctx, "retention-succeeded"); err == nil {
		t.Fatal("old terminal run retained")
	}
	if _, err := batches.GetBatchByID(ctx, "retention-succeeded"); err == nil {
		t.Fatal("old terminal batch retained")
	}
}
