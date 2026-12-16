package domain

import (
	"context"
	"time"
)

// PreviewFactsLoader loads the full dependency set needed by unsaved policy or
// chain drafts in the same snapshot as the saved facts. Live exports may use the
// narrower, dependency-driven ConsistentFactsLoader instead.
type PreviewFactsLoader interface {
	LoadPreviewFacts(context.Context, string, CompilerTarget, time.Time) (*ConsistentFacts, error)
}
