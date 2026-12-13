package domain

import (
	"time"
)

// BaselineHealth is the shared overall connectivity classification.
// Capability observations cannot substitute for the current connection's baseline.
type BaselineHealth string

const (
	BaselineHealthy BaselineHealth = "healthy"
	// BaselineDegraded is retained for source compatibility; canonical health never emits it.
	BaselineDegraded  BaselineHealth = "degraded"
	BaselineUnhealthy BaselineHealth = "unhealthy"
	BaselineUnknown   BaselineHealth = "unknown"
)

// EvaluateBaselineHealth returns the canonical health and whether real baseline latency can be displayed.
// Freshness is retained for API compatibility but does not change health; connection revision does.
func EvaluateBaselineHealth(obs *ProbeObservation, revision int64, now time.Time, freshness time.Duration) (BaselineHealth, bool) {
	_ = freshness
	if obs == nil || obs.Kind != ProbeKindBaseline || obs.ConnectionRevision == nil || revision < 1 ||
		*obs.ConnectionRevision != revision || obs.ObservedAt.IsZero() || obs.ObservedAt.After(now) {
		return BaselineUnknown, false
	}
	health := ClassifyBaselineAttempt(obs)
	return health, health == BaselineHealthy && obs.LatencyMS > 0
}

// ClassifyBaselineAttempt evaluates the attempt's connectivity evidence without
// deciding whether it belongs to the current connection revision.
func ClassifyBaselineAttempt(obs *ProbeObservation) BaselineHealth {
	if obs == nil || obs.Kind != ProbeKindBaseline {
		return BaselineUnknown
	}
	if obs.Attempt != nil && (!obs.Attempt.Executed || obs.Attempt.Category == "environment") {
		return BaselineUnknown
	}
	switch obs.Verdict {
	case VerdictAvailable, VerdictRestricted:
		return BaselineHealthy
	case VerdictError:
		return BaselineUnhealthy
	default:
		return BaselineUnknown
	}
}

// NodeHealthCategory defines the mutually exclusive canonical health classification of a node.
type NodeHealthCategory string

const (
	HealthCategoryHealthy NodeHealthCategory = "healthy"
	// Retained for compatibility; canonical classification does not emit degraded.
	HealthCategoryDegraded  NodeHealthCategory = "degraded"
	HealthCategoryUnhealthy NodeHealthCategory = "unhealthy"
	// Retained for compatibility; missing or invalid current baseline is unknown.
	HealthCategoryUndetermined NodeHealthCategory = "undetermined"
	HealthCategoryUnknown      NodeHealthCategory = "unknown"
)

// ClassifyNodeHealth classifies only the current baseline observation; auxiliary observations do not establish health.
// Missing or invalid baseline evidence is unknown. Observation age does not expire a valid current-revision result.
func ClassifyNodeHealth(observations map[ProbeKind]ProbeObservation, currentRevision int64, now time.Time, freshness time.Duration) NodeHealthCategory {
	if len(observations) == 0 {
		return HealthCategoryUnknown
	}
	var baselinePtr *ProbeObservation
	if baselineObs, hasBaseline := observations[ProbeKindBaseline]; hasBaseline {
		obsCopy := baselineObs
		baselinePtr = &obsCopy
	}
	health, _ := EvaluateBaselineHealth(baselinePtr, currentRevision, now, freshness)
	switch health {
	case BaselineHealthy:
		return HealthCategoryHealthy
	case BaselineUnhealthy:
		return HealthCategoryUnhealthy
	default:
		return HealthCategoryUnknown
	}
}

// ProbeObservationMoreCurrent orders baseline results by connection and attempt
// start, so late older connectivity work cannot overwrite a newer result. Other
// capabilities retain completion order, matching their SQL filters/risk views.
// Callers compare observations of the same kind.
func ProbeObservationMoreCurrent(a, b ProbeObservation, currentRevision int64) bool {
	revision := func(o ProbeObservation) int64 {
		if o.ConnectionRevision != nil {
			return *o.ConnectionRevision
		}
		// Unknown attribution competes in the current head's slot, but stays
		// unknown when classified. Never resurrect an older success by ranking
		// a newer unattributed attempt below every known revision.
		return currentRevision
	}
	if a.Kind == ProbeKindBaseline && b.Kind == ProbeKindBaseline {
		if ar, br := revision(a), revision(b); ar != br {
			return ar > br
		}
	}
	attemptTime := func(o ProbeObservation) time.Time {
		if o.Attempt != nil && !o.Attempt.StartedAt.IsZero() {
			return o.Attempt.StartedAt
		}
		return o.ObservedAt
	}
	if a.Kind == ProbeKindBaseline && b.Kind == ProbeKindBaseline {
		if at, bt := attemptTime(a), attemptTime(b); !at.Equal(bt) {
			return at.After(bt)
		}
	}
	if !a.ObservedAt.Equal(b.ObservedAt) {
		return a.ObservedAt.After(b.ObservedAt)
	}
	return a.ID > b.ID
}

// ClassifyNodeHealthFromSlice evaluates the health category from a slice of observations.
func ClassifyNodeHealthFromSlice(observations []ProbeObservation, currentRevision int64, now time.Time, freshness time.Duration) NodeHealthCategory {
	if len(observations) == 0 {
		return HealthCategoryUnknown
	}
	obsMap := make(map[ProbeKind]ProbeObservation, len(observations))
	for _, obs := range observations {
		existing, ok := obsMap[obs.Kind]
		// Revision wins before attempt time: a late old connection must never
		// hide the result already collected for the current connection.
		if !ok || ProbeObservationMoreCurrent(obs, existing, currentRevision) {
			obsMap[obs.Kind] = obs
		}
	}
	return ClassifyNodeHealth(obsMap, currentRevision, now, freshness)
}
