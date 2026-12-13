package probe

import (
	"context"
	"errors"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

type unexecutedItemStore struct {
	domain.ProbeRunRepository
	domain.ProbeItemRepository
	err error
}

func (s *unexecutedItemStore) TransitionItem(context.Context, string, string, string) error {
	return s.err
}

type unexecutedObservationStore struct {
	domain.ProbeObservationRepository
	err   error
	calls int
}

func (s *unexecutedObservationStore) Create(context.Context, *domain.ProbeObservation) error {
	s.calls++
	return s.err
}

func TestUnexecutedEvidenceOnlyMarksSuccessfulPersistence(t *testing.T) {
	writeErr := errors.New("controlled terminal write failure")
	for _, kind := range []domain.ProbeKind{domain.ProbeKindIPRisk, domain.ProbeKindAI, domain.ProbeKindBaseline} {
		for _, ledger := range []bool{false, true} {
			t.Run(string(kind)+map[bool]string{false: "/observation", true: "/ledger"}[ledger], func(t *testing.T) {
				meter := &runMeter{seen: map[string]bool{}}
				ctx := context.WithValue(context.Background(), runMeterKey{}, meter)
				items := &unexecutedItemStore{err: writeErr}
				observations := &unexecutedObservationStore{err: writeErr}
				runner := &DefaultRunner{observations: observations, clock: time.Now}
				if ledger {
					runner.runs = items
				}
				run := &domain.ProbeRun{ID: "run", CreatedAt: time.Now()}
				node := domain.Node{LogicalID: "node", ConnectionRevision: 1}
				key := node.LogicalID + "/" + string(kind)
				write := func() error {
					if kind == domain.ProbeKindIPRisk {
						return runner.recordRiskNotExecuted(ctx, run, node, "risk_provider_disabled", nil)
					}
					return runner.recordDNSNotExecuted(ctx, run, []domain.Node{node}, []domain.ProbeKind{kind}, errors.New("controlled DNS unavailable"))
				}
				if err := write(); !errors.Is(err, writeErr) {
					t.Fatalf("write error=%v, want actual storage failure", err)
				}
				if meter.seen[key] {
					t.Fatal("failed persistence was marked saved")
				}
				if ledger && observations.calls != 0 {
					t.Fatal("failed item transition manufactured an observation")
				}
				items.err, observations.err = nil, nil
				if err := write(); err != nil {
					t.Fatalf("retry after storage recovery: %v", err)
				}
				if !meter.seen[key] {
					t.Fatal("successful terminal persistence was not recorded")
				}
			})
		}
	}
}

func TestDNSBaselineWaitsForObservationBeforeMarkingSaved(t *testing.T) {
	writeErr := errors.New("controlled baseline observation failure")
	meter := &runMeter{seen: map[string]bool{}}
	ctx := context.WithValue(context.Background(), runMeterKey{}, meter)
	items := &unexecutedItemStore{}
	observations := &unexecutedObservationStore{err: writeErr}
	runner := &DefaultRunner{runs: items, observations: observations, clock: time.Now}
	run := &domain.ProbeRun{ID: "run", CreatedAt: time.Now()}
	node := domain.Node{LogicalID: "node"}
	write := func() error {
		return runner.recordDNSNotExecuted(ctx, run, []domain.Node{node}, []domain.ProbeKind{domain.ProbeKindBaseline}, errors.New("controlled DNS unavailable"))
	}
	if err := write(); !errors.Is(err, writeErr) || meter.seen["node/baseline"] {
		t.Fatalf("failed baseline observation marked saved: err=%v seen=%v", err, meter.seen)
	}
	// An already terminal item does not prove that its baseline observation
	// was saved. A subsequent successful evidence write closes that gap.
	items.err = domain.NewConflictError("item_terminal_or_out_of_order", "already terminal")
	observations.err = nil
	if err := write(); err != nil || !meter.seen["node/baseline"] || observations.calls != 2 {
		t.Fatalf("baseline evidence recovery: err=%v seen=%v calls=%d", err, meter.seen, observations.calls)
	}
}
