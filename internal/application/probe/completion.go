package probe

import (
	"context"
	"errors"
	"sync"

	"clash-sub-parser/internal/domain"
)

type completionKey struct{}
type completionSlot struct {
	mu     sync.Mutex
	runID  string
	result *domain.ProbeCompletion
	err    error
}

// TriggerRunWithCompletion transfers one operation's actual terminal facts
// before count-based retirement. It never pins history or reconstructs a report
// from a receipt/current result belonging to a different execution.
func (s *Service) TriggerRunWithCompletion(ctx context.Context, runID string, nodeIDs []string, kinds []domain.ProbeKind, runner Runner) (*domain.ProbeCompletion, error) {
	if _, ok := s.runs.(domain.ProbeRunCompletionRepository); !ok {
		return nil, domain.NewInternalError("completion_unavailable", "probe repository cannot capture operation completion")
	}
	slot := &completionSlot{runID: runID}
	err := s.TriggerRun(context.WithValue(ctx, completionKey{}, slot), runID, nodeIDs, kinds, runner)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.result == nil {
		return nil, errors.Join(err, slot.err, domain.NewInternalError("completion_unavailable", "accepted probe completion is unavailable; do not re-execute to recover it"))
	}
	for i := range slot.result.Observations {
		slot.result.Observations[i].SyncEvidenceData()
	}
	return slot.result, errors.Join(err, slot.err)
}

func captureRunOutcome(ctx context.Context, runs domain.ProbeRunRepository, id string, state domain.ProbeRunState, reason string) (bool, error) {
	slot, _ := ctx.Value(completionKey{}).(*completionSlot)
	if slot == nil || slot.runID != id || !state.IsTerminal() {
		return false, nil
	}
	repo, ok := runs.(domain.ProbeRunCompletionRepository)
	if !ok {
		return true, domain.NewInternalError("completion_unavailable", "probe repository cannot capture operation completion")
	}
	result, captureErr, persistErr := repo.UpdateOutcomeWithCompletion(ctx, id, state, reason)
	slot.mu.Lock()
	if persistErr == nil {
		if result != nil && slot.result == nil {
			slot.result = result
		}
		slot.err = errors.Join(slot.err, captureErr)
	}
	slot.mu.Unlock()
	// Capture failure is report-only: it cannot cause a second terminal write
	// or relabel a measured outcome. Persistence errors remain producer errors.
	return true, persistErr
}
