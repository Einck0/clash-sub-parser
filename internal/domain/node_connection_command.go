package domain

import "context"

// NodeConnectionCommand commits a candidate derived from Expected. Expected is
// the effective state the editor read, not a revision allocated by the editor.
// Implementations must reject stale candidates and commit all dependent writes
// (including an optional success audit) atomically.
type NodeConnectionCommand struct {
	Expected  Node
	Candidate Node
	Overrides map[string]string // field path -> validated JSON value
	Audit     *AuditEvent
}

type NodeConnectionCommandRepository interface {
	UpdateConnection(context.Context, NodeConnectionCommand) (*Node, error)
}
