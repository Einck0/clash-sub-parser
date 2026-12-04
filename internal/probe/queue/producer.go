package queue

import "context"

// ProducerContext registers the run producer separately from active tasks so
// its stop cause is visible before worker finalizers run. It covers work before
// first Submit, notably settings reads and waiting for a DNS generation. The
// owner must cancel/join the producer before ReleaseRun; it is not an accepted
// task or callback count.
// Cancellation retains its first cause: explicit CancelRun/parent cancellation
// is distinct from losing scheduler admission without a run cancellation.
func (s *Scheduler) ProducerContext(parent context.Context, runID string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(parent)
	s.mu.Lock()
	seq := s.cancelSequence
	s.cancelSequence++
	if s.producerCancels[runID] == nil {
		s.producerCancels[runID] = map[int64]context.CancelFunc{}
	}
	// Registry callbacks are invoked under s.mu by CancelRun and Close.
	// Inspect their actual action here, rather than infer it later from a
	// scheduler that may have closed after a genuine user cancellation.
	stop := func() {
		if s.cancelledRuns[runID] {
			cancel(context.Canceled)
		} else if s.closed {
			cancel(ErrSchedulerClosed)
		}
	}
	s.producerCancels[runID][seq] = stop
	stop()
	s.mu.Unlock()
	return ctx, func() {
		cancel(context.Canceled)
		s.mu.Lock()
		if registered := s.producerCancels[runID]; registered != nil {
			delete(registered, seq)
			if len(registered) == 0 {
				delete(s.producerCancels, runID)
			}
		}
		s.mu.Unlock()
	}
}
