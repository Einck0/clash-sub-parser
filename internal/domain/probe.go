package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

// VerdictUnavailable aliases VerdictError for nodes that failed baseline connectivity or dial checks.
const VerdictUnavailable = VerdictError

// DefaultProbeHistoryLimit bounds complete terminal runs globally. Active runs,
// current node results and short-lived submission receipts are separate facts.
const DefaultProbeHistoryLimit = 10

// ProbeObservationNodePager is an optional extension of ProbeObservationRepository
// that performs SQL-level LIMIT/OFFSET pagination and exact COUNT(*) total for node observations.
type ProbeObservationNodePager interface {
	ListByNodePaginated(ctx context.Context, nodeLogicalID string, page, pageSize int) ([]ProbeObservation, int, error)
}

// ProbeRun represents a bounded capability probing job across a set of nodes.
type ProbeRun struct {
	// ExecutionNote describes this API instance's ability to launch the accepted
	// snapshot. It is not a persisted lifecycle or a claim about other instances.
	FailureReason      string         `json:"failure_reason,omitempty"`
	ExecutionNote      string         `json:"execution_note,omitempty"`
	RequestFingerprint string         `json:"-"` // persisted submission semantics; legacy records leave this blank
	ProgressAvailable  bool           `json:"progress_available"`
	Source             string         `json:"source"`
	TargetNodeCount    int            `json:"target_node_count"`
	Kinds              []ProbeKind    `json:"kinds"`
	Progress           *ProbeProgress `json:"progress"`
	ID                 string         `json:"id"`
	IdempotencyKey     string         `json:"idempotency_key"`
	ActorScope         string         `json:"actor_scope"`
	ConfigRevision     string         `json:"config_revision"`
	State              ProbeRunState  `json:"state"`
	DeadlineAt         time.Time      `json:"deadline_at"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}

// IsTerminal returns whether the probe run has reached an immutable terminal state.
func (r *ProbeRun) IsTerminal() bool {
	return r.State.IsTerminal()
}

// CanTransitionTo validates if the state transition from current state to target state is permissible.
func (r *ProbeRun) CanTransitionTo(target ProbeRunState) bool {
	if !target.IsValid() {
		return false
	}
	if r.IsTerminal() {
		return false
	}

	switch r.State {
	case ProbeRunStateQueued:
		return target == ProbeRunStateRunning ||
			target == ProbeRunStateFailed || // accepted work can fail during startup
			target == ProbeRunStateCancelled ||
			target == ProbeRunStateExpired
	case ProbeRunStateRunning:
		return target == ProbeRunStateSucceeded ||
			target == ProbeRunStateFailed ||
			target == ProbeRunStateCancelled ||
			target == ProbeRunStateExpired
	default:
		return false
	}
}

// TransitionTo updates the probe run state if valid, or returns a domain conflict/validation error.
func (r *ProbeRun) TransitionTo(target ProbeRunState) error {
	if !r.CanTransitionTo(target) {
		return NewConflictError("invalid_state_transition",
			fmt.Sprintf("cannot transition probe run %s from %s to %s", r.ID, r.State, target))
	}
	r.State = target
	r.UpdatedAt = NowUTC()
	return nil
}

// PlatformCheck records bounded, non-sensitive evidence for one probe entry point.
type PlatformCheck struct {
	Verdict       ProbeVerdict `json:"verdict"`
	Reason        string       `json:"reason,omitempty"`
	StatusCode    *int         `json:"status_code,omitempty"`
	EvidenceScope string       `json:"evidence_scope,omitempty"`
}

// PlatformCapability represents a fine-grained, evidence-based platform capability observation.
type PlatformCapability struct {
	Verdict       ProbeVerdict             `json:"verdict"`
	LatencyMS     *int64                   `json:"latency_ms,omitempty"`
	ObservedAt    *time.Time               `json:"observed_at,omitempty"`
	Summary       string                   `json:"summary,omitempty"`
	Region        string                   `json:"region,omitempty"`
	SubTier       string                   `json:"sub_tier,omitempty"`
	Throughput    *float64                 `json:"throughput,omitempty"`
	RiskScore     string                   `json:"risk_score,omitempty"`
	Reason        string                   `json:"reason,omitempty"`
	FailureStage  string                   `json:"failure_stage,omitempty"`
	ExitRegion    string                   `json:"exit_region,omitempty"`
	RegionSource  string                   `json:"region_source,omitempty"`
	EvidenceScope string                   `json:"evidence_scope,omitempty"`
	Checks        map[string]PlatformCheck `json:"checks,omitempty"`
}

// AggregatePlatformVerdicts calculates the aggregated ProbeVerdict and reason string
// for a collection of platform capabilities according to the frozen contract:
// empty => skipped/no_platforms_selected
// any abnormal => abnormal/partial_or_abnormal
// any available => available/contract_matched (retain any-available selection contract)
// otherwise:
// any unknown or stale => unknown/evidence_inconclusive
// any restricted => restricted/access_restricted
// any error => error/detection_failed
// all skipped => skipped/not_executed
// missing or invalid verdict is unknown, not success.
func AggregatePlatformVerdicts(platforms map[string]PlatformCapability) (ProbeVerdict, string) {
	if len(platforms) == 0 {
		return VerdictSkipped, "no_platforms_selected"
	}

	var (
		hasAbnormal       bool
		hasAvailable      bool
		hasUnknownOrStale bool
		hasRestricted     bool
		hasError          bool
		skippedCount      int
	)

	for _, p := range platforms {
		v := p.Verdict
		if !v.IsValid() || v == "" {
			hasUnknownOrStale = true
			continue
		}

		switch v {
		case VerdictAbnormal:
			hasAbnormal = true
		case VerdictAvailable:
			hasAvailable = true
		case VerdictUnknown, VerdictStale:
			hasUnknownOrStale = true
		case VerdictRestricted:
			hasRestricted = true
		case VerdictError:
			hasError = true
		case VerdictSkipped:
			skippedCount++
		}
	}

	if hasAbnormal {
		return VerdictAbnormal, "partial_or_abnormal"
	}
	if hasAvailable {
		return VerdictAvailable, "contract_matched"
	}
	if hasUnknownOrStale {
		return VerdictUnknown, "evidence_inconclusive"
	}
	if hasRestricted {
		return VerdictRestricted, "access_restricted"
	}
	if hasError {
		return VerdictError, "detection_failed"
	}
	if skippedCount == len(platforms) {
		return VerdictSkipped, "not_executed"
	}
	return VerdictSkipped, "not_executed"
}

// ProbeAttemptEvidence records a safe, immutable stage attempt. Raw connection
// configurations are hashed, never serialized into public evidence.
type ProbeAttemptEvidence struct {
	DNS               *ProbeDNSAttempt       `json:"dns,omitempty"`
	Executed          bool                   `json:"executed"`
	FailureStage      string                 `json:"failure_stage,omitempty"`
	Category          string                 `json:"category"`
	Reason            string                 `json:"reason"`
	RawVerdict        ProbeVerdict           `json:"raw_verdict"`
	Status            int                    `json:"status"`
	BodyBytes         int64                  `json:"body_bytes"`
	ConfigFingerprint string                 `json:"config_fingerprint"`
	ConfigRevision    string                 `json:"config_revision"`
	Profile           string                 `json:"profile"`
	ContractSource    string                 `json:"contract_source,omitempty"`
	Engine            string                 `json:"engine"`
	Source            string                 `json:"source"`
	AttemptID         string                 `json:"attempt_id"`
	ReverificationOf  string                 `json:"reverification_of,omitempty"`
	StartedAt         time.Time              `json:"started_at"`
	FinishedAt        time.Time              `json:"finished_at"`
	BudgetLimit       int64                  `json:"budget_limit"`
	BudgetUsed        int64                  `json:"budget_used"`
	Responses         any                    `json:"responses,omitempty"`
	DNSQuery          *ProbeDNSQueryEvidence `json:"dns_query,omitempty"`
}

// ObservationEvidenceData contains structured metadata persisted alongside an observation.
type ObservationEvidenceData struct {
	Attempt          *ProbeAttemptEvidence         `json:"attempt,omitempty"`
	Region           string                        `json:"region,omitempty"`
	SubTier          string                        `json:"sub_tier,omitempty"`
	Throughput       *float64                      `json:"throughput,omitempty"`
	RiskScore        string                        `json:"risk_score,omitempty"`
	NetworkClass     NetworkClass                  `json:"network_class,omitempty"`
	AnonymizerTraits []AnonymizerTrait             `json:"anonymizer_traits,omitempty"`
	Platforms        map[string]PlatformCapability `json:"platforms,omitempty"`
	Reason           string                        `json:"reason,omitempty"`
	SafeDetail       *SafeDetail                   `json:"safe_detail,omitempty"`
}

// DecodeObservationEvidence returns structured fields only when the entire stored
// document decodes. A partial result must never certify a speed measurement.
func DecodeObservationEvidence(raw []byte) (ObservationEvidenceData, bool) {
	var evidence ObservationEvidenceData
	if err := json.Unmarshal(raw, &evidence); err != nil {
		return ObservationEvidenceData{}, false
	}
	return evidence, true
}

// ValidSpeedThroughput reports whether a measurement is displayable in KiB/s.
func ValidSpeedThroughput(speed *float64) bool {
	return speed != nil && *speed > 0 && !math.IsInf(*speed, 0)
}

// ProbeObservation represents an immutable observation made during a probe execution.
type ProbeObservation struct {
	Attempt         *ProbeAttemptEvidence `json:"attempt,omitempty"`
	ID              string                `json:"id"`
	ProbeRunID      string                `json:"probe_run_id"`
	NodeLogicalID   string                `json:"node_logical_id"`
	Kind            ProbeKind             `json:"kind"`
	Verdict         ProbeVerdict          `json:"verdict"`
	EvidenceDigest  string                `json:"evidence_digest"`
	ObservedAt      time.Time             `json:"observed_at"`
	LatencyMS       int64                 `json:"latency_ms"`
	RedactedSummary string                `json:"redacted_summary"`
	// Nil identifies pre-migration history, which cannot certify a current connection.
	ConnectionRevision *int64                        `json:"connection_revision,omitempty"`
	EvidenceData       string                        `json:"evidence_data,omitempty"`
	Region             string                        `json:"region,omitempty"`
	SubTier            string                        `json:"sub_tier,omitempty"`
	Throughput         *float64                      `json:"throughput,omitempty"`
	RiskScore          string                        `json:"risk_score,omitempty"`
	NetworkClass       NetworkClass                  `json:"network_class,omitempty"`
	AnonymizerTraits   []AnonymizerTrait             `json:"anonymizer_traits,omitempty"`
	Platforms          map[string]PlatformCapability `json:"platforms,omitempty"`
	SafeDetail         *SafeDetail                   `json:"safe_detail,omitempty"`
	// RiskSource is read from the exact linked canonical risk record, never evidence JSON.
	RiskSource *ProviderRef `json:"risk_source,omitempty"`
}

// SyncEvidenceData synchronizes structured fields with EvidenceData JSON.
func (o *ProbeObservation) SyncEvidenceData() {
	if o == nil {
		return
	}
	if o.EvidenceData == "" && (o.Region != "" || o.SubTier != "" || o.Throughput != nil || o.RiskScore != "" || o.NetworkClass != "" || len(o.AnonymizerTraits) > 0 || len(o.Platforms) > 0 || o.SafeDetail != nil || o.Attempt != nil) {
		ed := ObservationEvidenceData{
			Attempt:          o.Attempt,
			Region:           o.Region,
			SubTier:          o.SubTier,
			Throughput:       o.Throughput,
			RiskScore:        o.RiskScore,
			NetworkClass:     o.NetworkClass,
			AnonymizerTraits: o.AnonymizerTraits,
			Platforms:        o.Platforms,
			SafeDetail:       o.SafeDetail,
		}
		if b, err := json.Marshal(ed); err == nil {
			o.EvidenceData = string(b)
		}
	} else if o.EvidenceData != "" && o.Region == "" && o.SubTier == "" && o.Throughput == nil && o.RiskScore == "" && o.NetworkClass == "" && len(o.AnonymizerTraits) == 0 && len(o.Platforms) == 0 && o.SafeDetail == nil && o.Attempt == nil {
		if ed, ok := DecodeObservationEvidence([]byte(o.EvidenceData)); ok {
			o.Region = ed.Region
			o.SubTier = ed.SubTier
			o.Throughput = ed.Throughput
			o.Platforms = ed.Platforms
			o.SafeDetail = ed.SafeDetail
			o.Attempt = ed.Attempt
		}
	}
	if o.EvidenceData != "" {
		// Keep persisted risk evidence authoritative and independent of unrelated
		// field decoding failures. Other fields retain the all-or-nothing decode.
		o.RiskScore = riskScoreFromEvidence(o.EvidenceData)
		o.NetworkClass, o.AnonymizerTraits = riskTypeFromEvidence(o.EvidenceData)
	}
}

// ComputeProbeEvidenceDigest computes the canonical SHA-256 evidence digest for a probe observation.
func ComputeProbeEvidenceDigest(runID, nodeLogicalID, profileVersion string, verdict ProbeVerdict, statusCode int, reason string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%d\x00%s", runID, nodeLogicalID, profileVersion, verdict, statusCode, reason)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// ProbePoolStatus represents the real-time status of the node probe pool and active node health counts.
type ProbePoolStatus struct {
	QueueNodesCount    int       `json:"queue_nodes_count"`
	ProbingCount       int       `json:"probing_count"`
	QueuedWaitingCount int       `json:"queued_waiting_count"`
	UntestedCount      int       `json:"untested_count"`
	UndeterminedCount  int       `json:"undetermined_count"`
	TotalCount         int       `json:"total_count"`
	InventoryTotal     int       `json:"inventory_total"`
	CandidateTotal     int       `json:"candidate_total"`
	Scope              string    `json:"scope,omitempty"`
	UnavailableCount   int       `json:"unavailable_count"`
	AvailableCount     int       `json:"available_count"`
	HealthyCount       int       `json:"healthy_count"`
	DegradedCount      int       `json:"degraded_count"`
	ProbingNodeIDs     []string  `json:"probing_node_ids"`
	QueuedNodeIDs      []string  `json:"queued_node_ids"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// ValidateConservation checks whether all health status counters satisfy strict mutual exclusion conservation:
// total_count == healthy_count + degraded_count + unavailable_count + undetermined_count + untested_count,
// and available_count == healthy_count + degraded_count.
func (s *ProbePoolStatus) ValidateConservation() bool {
	if s == nil {
		return false
	}
	expectedTotal := s.HealthyCount + s.DegradedCount + s.UnavailableCount + s.UndeterminedCount + s.UntestedCount
	if s.TotalCount != expectedTotal {
		return false
	}
	if s.AvailableCount != (s.HealthyCount + s.DegradedCount) {
		return false
	}
	return true
}
