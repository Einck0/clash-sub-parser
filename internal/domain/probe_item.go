package domain

import (
	"context"
	"time"
)

// ProbeItem is execution history, not a health or capability verdict. It deliberately
// stores no connection material and survives deletion of its target node.
type ProbeItem struct {
	ID                 string        `json:"id"`
	RunID              string        `json:"run_id"`
	NodeLogicalID      string        `json:"node_logical_id"`
	Kind               ProbeKind     `json:"kind"`
	ConnectionRevision *int64        `json:"connection_revision"`
	State              string        `json:"state"`
	Reason             string        `json:"reason"`
	CreatedAt          time.Time     `json:"created_at"`
	UpdatedAt          time.Time     `json:"updated_at"`
	QueuedAt           *time.Time    `json:"queued_at"`
	StartedAt          *time.Time    `json:"started_at"`
	FinishedAt         *time.Time    `json:"finished_at"`
	ObservationID      *string       `json:"observation_id"`
	Verdict            *ProbeVerdict `json:"verdict"`
}

type ProbeProgress struct {
	Total     int `json:"total"`
	Pending   int `json:"pending"`
	Queued    int `json:"queued"`
	Running   int `json:"running"`
	Completed int `json:"completed"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`
	Expired   int `json:"expired"`
}

const MaxProbePlanItems = 10000

// ProbeItemRepository is implemented by the run repository. Existing run-only
// integrations can remain legacy (progress_available=false); the production
// runner, repository and HTTP readers share this ledger.
type ProbeBatchRecovery interface {
	RecoverExpiredBatch(context.Context, string, time.Time) (bool, error)
}

type ProbeRunRecovery interface {
	RecoverExpiredRuns(context.Context, time.Time) (int64, error)
}

type ProbeItemRepository interface {
	PlanItems(context.Context, string, string, []Node, []ProbeKind) error
	TransitionItem(context.Context, string, string, string) error
	ListItems(context.Context, string, int, int) ([]ProbeItem, int, error)
	AttachProgress(context.Context, []*ProbeRun) error
}

func ProbeItemID(runID, nodeID string, kind ProbeKind) string {
	return runID + "/" + nodeID + "/" + string(kind)
}
