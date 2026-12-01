package queue

import "context"

// ProducerContext registers the run producer with the SAME cancellation
// registry as queued/active tasks. It covers work before first Submit, notably
// settings reads and waiting for a DNS generation. The owner must cancel/join
// the producer before ReleaseRun; it is not an accepted task or callback count.
func (s *Scheduler) ProducerContext(parent context.Context, runID string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	seq := s.cancelSequence
	s.cancelSequence++
	if s.runCancels[runID] == nil {
		s.runCancels[runID] = map[int64]context.CancelFunc{}
	}
	s.runCancels[runID][seq] = cancel
	if s.closed || s.cancelledRuns[runID] {
		cancel()
	}
	s.mu.Unlock()
	return ctx, func() {
		cancel()
		s.mu.Lock()
		if registered := s.runCancels[runID]; registered != nil {
			delete(registered, seq)
			if len(registered) == 0 {
				delete(s.runCancels, runID)
			}
		}
		s.mu.Unlock()
	}
}
