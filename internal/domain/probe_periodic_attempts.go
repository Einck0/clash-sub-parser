package domain

import (
	"context"
	"time"
)

// ProbePeriodicItemRepository supplies scheduling activity, never capability
// evidence. Only terminal periodic plan items for the requested connection
// revisions at or before asOf qualify. Unknown revisions match only unknown
// revisions, not a known connection. Missing finished_at uses updated_at.
// Implementations batch targets and return at most one item per node and kind.
type ProbePeriodicItemRepository interface {
	ListLatestPeriodicItems(context.Context, []Node, []ProbeKind, time.Time) (map[string]map[ProbeKind]ProbeItem, error)
}
