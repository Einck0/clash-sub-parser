package domain

import "context"

// RulebookRepository supplies one consistent storage snapshot for the entire
// workspace or mutation, including revision, rules, categories and nested writes.
type RulebookRepository interface {
	WithRulebookSnapshot(context.Context, bool, func(context.Context) error) error
}
