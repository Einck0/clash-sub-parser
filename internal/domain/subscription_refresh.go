package domain

import "time"

// SubscriptionFetchSummary exposes only persisted attempt/adoption facts. A nil
// source revision means history did not capture that association, not current.
type SubscriptionFetchSummary struct {
	ReasonCode     string       `json:"reason_code,omitempty"`
	HTTPStatus     int          `json:"http_status,omitempty"`
	FetchID        string       `json:"fetch_id"`
	StartedAt      time.Time    `json:"started_at"`
	FinishedAt     *time.Time   `json:"finished_at"`
	Outcome        FetchOutcome `json:"outcome"`
	ParsedCount    int          `json:"parsed_count"`
	ValidCount     int          `json:"valid_count"`
	ErrorCount     *int         `json:"error_count"`
	FilteredCount  *int         `json:"filtered_count"`
	NoticesCount   *int         `json:"notices_count"`
	ConflictsCount *int         `json:"conflicts_count"`
	SourceRevision *string      `json:"source_revision"`
}

type SubscriptionRefreshActivity struct {
	State     string     `json:"state"`
	StartedAt *time.Time `json:"started_at"`
	Origin    *string    `json:"origin"`
}
