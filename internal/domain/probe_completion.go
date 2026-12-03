package domain

import "context"

// ProbeCompletion is an operation-owned copy of one bounded execution, captured
// in its terminal write before history retirement. It is not persisted history,
// and a receipt cannot reconstruct it. Consumers must validate plan coverage.
type ProbeCompletion struct {
	Run          ProbeRun
	Items        []ProbeItem
	Observations []ProbeObservation
}

// ProbeRunCompletionRepository commits the normal lifecycle and retention while
// optionally returning this exact run's completion. A report-only capture error
// is separate from a persistence error; no candidate escapes a failed commit.
type ProbeRunCompletionRepository interface {
	UpdateOutcomeWithCompletion(context.Context, string, ProbeRunState, string) (*ProbeCompletion, error, error)
}
