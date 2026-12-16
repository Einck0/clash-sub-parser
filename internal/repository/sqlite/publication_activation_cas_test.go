package sqlite_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func TestPublicationActivationCASPreservesWinnerAndRevocation(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	repo := sqlite.NewPublicationRepository(db)
	original := &domain.Publication{ID: "cas-draft", Target: domain.TargetSingBox, SnapshotDigest: "snapshot-A", ContentDigest: "digest-A", Content: []byte(`{"outbounds":[]}`), TokenHash: "draft:cas-draft", State: domain.PublicationStateDraft, CreatedAt: domain.NowUTC()}
	if err := repo.Create(ctx, original); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			<-start
			results <- repo.Activate(ctx, original.ID, fmt.Sprintf("winner-%d", i))
		}(i)
	}
	close(start)
	workers.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if de, ok := domain.AsDomainError(err); ok && de.Category == domain.CategoryConflict {
			conflicts++
		} else {
			t.Fatalf("unexpected activation error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("activation transitions: success=%d conflicts=%d", successes, conflicts)
	}
	active, err := repo.GetByID(ctx, original.ID)
	if err != nil {
		t.Fatal(err)
	}
	token := active.TokenHash
	if active.State != domain.PublicationStateActive || string(active.Content) != string(original.Content) || active.ContentDigest != original.ContentDigest || active.SnapshotDigest != original.SnapshotDigest {
		t.Fatal("activation changed frozen artifact")
	}
	if err := repo.Activate(ctx, original.ID, "replacement-token"); err == nil {
		t.Fatal("active publication reactivated")
	}
	if err := repo.Revoke(ctx, original.ID, domain.NowUTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.Activate(ctx, original.ID, "resurrection-token"); err == nil {
		t.Fatal("revoked publication reactivated")
	}
	revoked, err := repo.GetByID(ctx, original.ID)
	if err != nil {
		t.Fatal(err)
	}
	if revoked.State != domain.PublicationStateRevoked || revoked.TokenHash != token || string(revoked.Content) != string(original.Content) {
		t.Fatal("loser/revoked activation changed token or artifact")
	}
}
