package probe

import (
	"context"
	"errors"

	"clash-sub-parser/internal/domain"
)

// Shutdown closes producer admission and joins the service-owned producers,
// including their terminal persistence. Queue Drain alone cannot prove that a
// producer blocked on DNS worker admission has stopped touching the database.
func (s *Service) Shutdown(ctx context.Context) error {
	s.createMu.Lock()
	s.mu.Lock()
	s.stopping = true
	queued := make([]string, 0, len(s.active))
	executing := make([]string, 0, len(s.active))
	done := make([]<-chan struct{}, 0, len(s.active)+len(s.sweeps))
	for joined, cancel := range s.sweeps {
		cancel()
		done = append(done, joined)
	}
	for id, ctrl := range s.active {
		ctrl.cancel()
		if ctrl.executing {
			executing = append(executing, id)
			if ctrl.done != nil {
				done = append(done, ctrl.done)
			}
		} else {
			queued = append(queued, id)
		}
	}
	s.mu.Unlock()
	s.createMu.Unlock()
	var result error
	// Shutdown cancels execution, but a still-running producer owns its final
	// state. Do not preemptively overwrite a callback's genuine completed result.
	if scheduler := s.resolveScheduler(); scheduler != nil {
		for _, id := range executing {
			scheduler.CancelRun(id)
		}
	}
	for _, id := range queued {
		err := s.Cancel(ctx, id)
		if de, ok := domain.AsDomainError(err); ok && de.Code == "terminal_state" {
			// The producer may have persisted success between the snapshot and
			// cancellation. Still join its captured tail; do not rewrite success.
			continue
		}
		result = errors.Join(result, err)
	}
	for _, ch := range done {
		select {
		case <-ctx.Done():
			return errors.Join(result, ctx.Err())
		case <-ch:
		}
	}
	return result
}
