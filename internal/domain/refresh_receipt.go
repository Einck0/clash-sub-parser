package domain

// RefreshRequest carries only a scoped key digest, never the client's header.
// Scheduler and maintenance work have no client key.
type RefreshRequest struct {
	Actor     ActorKind
	RequestID string
	KeyDigest string
}

// RefreshReceipt is independent of the replaceable payload and fetch slots.
// A failure contains only the allowlisted subscription failure projection.
type RefreshReceipt struct {
	Attempt       SubscriptionFetchSummary `json:"attempt"`
	ContentDigest string                   `json:"content_digest,omitempty"`
	Diagnostic    string                   `json:"diagnostic,omitempty"`
	Failure       *SubscriptionFailure     `json:"failure,omitempty"`
}
