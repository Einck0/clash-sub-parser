package domain

import "time"

// NodeHealthSummary is a facet over the entire matching inventory, independent
// of pagination and the selected health/activity filter. Activity overlaps health.
// Nil probing means activity was not available, not zero active nodes.
type NodeHealthSummary struct {
	All        int       `json:"all"`
	Healthy    int       `json:"healthy"`
	Unhealthy  int       `json:"unhealthy"`
	Unknown    int       `json:"unknown"`
	Probing    *int      `json:"probing"`
	Scope      NodeScope `json:"scope"`
	ObservedAt time.Time `json:"observed_at"`
}
