package iprisk_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/domain"
)

// Embed the history port solely to make any accidental history fallback panic.
// This double supplies decision inputs; it does not simulate SQLite eligibility.
type currentRiskReadStub struct {
	domain.IPRiskObservationRepository
	rows  []domain.IPRiskObservation
	err   error
	calls int
}

func (r *currentRiskReadStub) ListCurrentByNodes(_ context.Context, _ []string, _ time.Time) ([]domain.IPRiskObservation, error) {
	r.calls++
	return r.rows, r.err
}

func TestLiveRiskReadsNeverFallBackToHistory(t *testing.T) {
	ctx := context.Background()
	const nodeID = "node_0123456789abcdef"
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	policy := makeTestPolicy("", domain.RiskFusionSingleProvider, []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}})
	policy.UnknownAction = domain.RiskActionBlock
	for _, readErr := range []error{nil, errors.New("current decision read failed")} {
		t.Run(map[bool]string{true: "read-error", false: "no-current-score"}[readErr != nil], func(t *testing.T) {
			repo := &currentRiskReadStub{err: readErr}
			svc := iprisk.NewService(repo, nil)
			single, err := svc.EvaluateNode(ctx, iprisk.EvaluateNodeInput{NodeLogicalID: nodeID, Policy: &policy, EvaluatedAt: now})
			if readErr != nil {
				if !errors.Is(err, readErr) {
					t.Fatalf("single must preserve current-read failure: %v", err)
				}
			} else if err != nil || single.Decision.Decision != domain.RiskActionBlock || single.Summary.RiskBand != domain.RiskBandUnknown {
				t.Fatalf("single must apply unknown policy: %+v %v", single, err)
			}
			batch, err := svc.EvaluateBatch(ctx, iprisk.EvaluateBatchInput{NodeLogicalIDs: []string{nodeID}, Policy: &policy, EvaluatedAt: now})
			if readErr != nil {
				if !errors.Is(err, readErr) {
					t.Fatalf("batch must preserve current-read failure: %v", err)
				}
			} else if err != nil || batch.DecisionMap[nodeID].Decision != domain.RiskActionBlock || batch.SummaryMap[nodeID].RiskBand != domain.RiskBandUnknown {
				t.Fatalf("batch must apply unknown policy: %+v %v", batch, err)
			}
			if repo.calls != 2 {
				t.Fatalf("expected one current read per request, got %d", repo.calls)
			}
		})
	}
}

func TestExplicitRiskFactsNeverReadLiveRepository(t *testing.T) {
	const nodeID = "node_0123456789abcdef"
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	policy := makeTestPolicy("", domain.RiskFusionSingleProvider, []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}})
	policy.UnknownAction = domain.RiskActionBlock
	repo := &currentRiskReadStub{err: errors.New("live reads forbidden for explicit facts")}
	svc := iprisk.NewService(repo, nil)
	empty := []domain.IPRiskObservation{}
	single, err := svc.EvaluateNode(context.Background(), iprisk.EvaluateNodeInput{NodeLogicalID: nodeID, Policy: &policy, EvaluatedAt: now, Observations: empty})
	if err != nil || single.Summary.RiskBand != domain.RiskBandUnknown {
		t.Fatalf("explicit empty facts changed: %+v %v", single, err)
	}
	obs := makeObservation("", nodeID, "scamalytics", "public-v1", 0, 90, nil, now.Add(-time.Minute), now.Add(time.Hour), domain.IPRiskStatusAvailable)
	batch, err := svc.EvaluateBatch(context.Background(), iprisk.EvaluateBatchInput{NodeLogicalIDs: []string{nodeID}, Policy: &policy, EvaluatedAt: now, Observations: []domain.IPRiskObservation{obs}, DisableObservationLookup: true})
	if err != nil || batch.DecisionMap[nodeID].Decision != domain.RiskActionAllow || batch.SummaryMap[nodeID].RiskBand != domain.RiskBandLow || repo.calls != 0 {
		t.Fatalf("explicit scored facts must replay without live queries: %+v calls=%d err=%v", batch, repo.calls, err)
	}
}
