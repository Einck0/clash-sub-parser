package inventory

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

// ResetOptions configures an explicitly invoked offline inventory reset.
type ResetOptions struct {
	TargetDBPath        string
	DryRun              bool
	RestoreSourceTokens bool
	ArchiveDBPath       string
}

// RunResetNodeInventory never guesses an archive path or claims a repair from
// the mere presence of a flag. Token repair is a distinct post-reset operation:
// a failure must return the committed reset report, not pretend reset rolled back.
func RunResetNodeInventory(ctx context.Context, db *sql.DB, opts ResetOptions) (*domain.NodeInventoryResetReport, error) {
	if opts.RestoreSourceTokens && strings.TrimSpace(opts.ArchiveDBPath) == "" {
		return nil, fmt.Errorf("source token repair requires an explicit archive database")
	}
	repo := sqlite.NewNodeResetRepository(db)
	report, err := repo.ExecuteReset(ctx, opts.DryRun)
	if err != nil {
		return report, fmt.Errorf("failed to execute node inventory reset: %w", err)
	}
	if opts.RestoreSourceTokens && !opts.DryRun {
		result, err := RestoreSourceTokensFromArchive(ctx, db, opts.ArchiveDBPath)
		report.SourceTokenRepair = result
		if result != nil {
			report.SourceURLsRestored = result.RestoredStatus
		}
		if err != nil {
			report.FailurePhase = "source_token_repair_after_reset_commit"
			return report, fmt.Errorf("reset committed; explicit source token repair failed: %w", err)
		}
	}
	return report, nil
}
