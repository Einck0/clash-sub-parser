package sqlite

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

// This is intentionally a cross-entry regression: the reads really use the
// current-state/original rule, admission really writes its fence, and failure
// really persists diagnostics. Do not mock admission or repair state in test.
// It remains expected to expose the reviewed defect until the R owner fixes
// BeginSubscriptionAttempt at its writer boundary.
func TestMissingStateRecoverySurvivesAdmissionAndFailedAttempt(t *testing.T) {
	for _, explicitEmpty := range []bool{false, true} {
		name := "missing_state_matched_original"
		if explicitEmpty {
			name = "reset_null_cannot_revive"
		}
		t.Run(name, func(t *testing.T) {
			db := seedAdoptedSnapshotFixture(t)
			if explicitEmpty {
				snapshotExec(t, db, `UPDATE subscription_current_state SET applied_fetch_id=NULL,applied_payload_id=NULL,applied_at=NULL; DELETE FROM node_sources; DELETE FROM subscription_payloads`)
			} else {
				snapshotExec(t, db, `DELETE FROM subscription_current_state`)
			}
			want := []string{"b"}
			applied := "fb"
			if explicitEmpty {
				want = []string{}
				applied = ""
			}
			assertSnapshotProjection(t, db, applied, want)
			ctx := context.Background()
			admission, err := BeginSubscriptionAttempt(ctx, db, "s", "original", domain.RefreshRequest{})
			if err != nil {
				t.Fatal(err)
			}
			pending, err := NewSubscriptionRepository(db).GetByID(ctx, "s")
			priorAttempt := "fa" // missing-state history chooses latest ended diagnostic, not adoption
			if explicitEmpty {
				priorAttempt = "failed"
			}
			if err != nil || pending.LastAttempt == nil || pending.LastAttempt.FetchID != priorAttempt {
				t.Errorf("admission displaced existing persisted diagnostic: err=%v", err)
			}
			// Capture both boundaries even if the admission read fails, so cloud
			// evidence identifies disappearance in flight as well as after failure.
			check := func(stage string) {
				sub, err := NewSubscriptionRepository(db).GetByID(ctx, "s")
				if err != nil {
					t.Errorf("%s read: %v", stage, err)
					return
				}
				got := ""
				if sub.AppliedSnapshot != nil {
					got = sub.AppliedSnapshot.FetchID
				}
				if got != applied || sub.NodeCount != len(want) {
					t.Errorf("%s lost/revived adopted generation: fetch=%s count=%d want=%s/%d", stage, got, sub.NodeCount, applied, len(want))
				}
				nodes, total, err := NewNodeRepository(db).List(ctx, domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions})
				if err != nil || total != len(want) || len(nodes) != len(want) {
					t.Errorf("%s inventory count=%d err=%v", stage, total, err)
				}
				facts, err := NewConsistentFactsLoader(db).LoadConsistentFacts(ctx, "", domain.TargetMihomo, time.Now())
				if err != nil || len(factsNodes(facts)) != len(want) {
					t.Errorf("%s export facts count=%d err=%v", stage, len(factsNodes(facts)), err)
				}
			}
			check("admitted")
			now := domain.NowUTC()
			revision := "original"
			failure := &domain.SubscriptionFetch{ID: "new-failed", SubscriptionID: "s", SourceRevision: &revision, StartedAt: now, FinishedAt: &now, Outcome: domain.FetchOutcomeFailed, ReasonCode: "network_error"}
			if err := RecordFailedSubscriptionAttempt(ctx, db, failure, revision, admission, domain.RefreshReceipt{}); err != nil {
				t.Fatal(err)
			}
			check("failed")
			sub, err := NewSubscriptionRepository(db).GetByID(ctx, "s")
			if err != nil || sub.LastAttempt == nil || sub.LastAttempt.FetchID != "new-failed" || sub.LastAttempt.SourceRevision == nil || *sub.LastAttempt.SourceRevision != revision {
				t.Fatalf("new diagnostic not persisted: err=%v", err)
			}
		})
	}
}
