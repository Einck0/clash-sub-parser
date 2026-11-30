package sqlite_test

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestProbeSubmissionPlanFailureRollsBackEntireAcceptance(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	runs := sqlite.NewProbeRunRepository(db)
	creator := runs.(domain.ProbePlannedRunRepository)
	run := &domain.ProbeRun{ID: "atomic-submission", IdempotencyKey: "atomic-submission", ActorScope: "test", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute), RequestFingerprint: "fingerprint"}
	node := domain.Node{LogicalID: "duplicate-node", ConnectionRevision: 1}
	// The duplicate item fails after the run, plan marker and first item have
	// been inserted. None of them may escape the failed transaction.
	if err := creator.CreatePlanned(ctx, run, []domain.Node{node, node}, []domain.ProbeKind{domain.ProbeKindBaseline}); err == nil {
		t.Fatal("expected duplicate item to reject the transaction")
	}
	for _, table := range []string{"probe_runs", "probe_run_plans", "probe_run_items"} {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("partial acceptance in %s: count=%d err=%v", table, count, err)
		}
	}
	if run.ProgressAvailable || run.Progress != nil {
		t.Fatal("failed transaction advertised accepted progress")
	}
	if err := creator.CreatePlanned(ctx, run, []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline}); err != nil {
		t.Fatalf("failed transaction reserved the idempotency key: %v", err)
	}
	if !run.ProgressAvailable || run.Progress == nil || *run.Progress != (domain.ProbeProgress{Total: 1, Pending: 1}) {
		t.Fatalf("accepted response missing plan: %+v", run)
	}
	saved, err := runs.GetByIdempotencyKey(ctx, run.ActorScope, run.IdempotencyKey)
	if err != nil || saved.RequestFingerprint != run.RequestFingerprint || saved.Progress == nil || *saved.Progress != *run.Progress {
		t.Fatalf("durable submission does not match acceptance: %+v %v", saved, err)
	}
	// A losing concurrent insert must not append a second plan or its items.
	duplicate := *run
	duplicate.ID = "losing-submission"
	err = creator.CreatePlanned(ctx, &duplicate, []domain.Node{{LogicalID: "other-node"}}, []domain.ProbeKind{domain.ProbeKindGeo})
	if de, ok := domain.AsDomainError(err); !ok || de.Code != "probe_run_exists" {
		t.Fatalf("want typed idempotency conflict, got %v", err)
	}
	var runsCount, plansCount, itemsCount int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM probe_runs),(SELECT COUNT(*) FROM probe_run_plans),(SELECT COUNT(*) FROM probe_run_items)`).Scan(&runsCount, &plansCount, &itemsCount); err != nil || runsCount != 1 || plansCount != 1 || itemsCount != 1 {
		t.Fatalf("duplicate insert changed ledger: %d/%d/%d %v", runsCount, plansCount, itemsCount, err)
	}
}
