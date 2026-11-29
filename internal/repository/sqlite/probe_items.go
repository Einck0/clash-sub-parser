package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

func (r *probeRunRepository) PlanItems(ctx context.Context, runID, source string, nodes []domain.Node, kinds []domain.ProbeKind) error {
	if len(nodes) == 0 || len(kinds) == 0 || len(nodes) > domain.MaxProbePlanItems/len(kinds) {
		return domain.NewValidationError("invalid_probe_plan", "probe plan must contain 1 to 10000 items")
	}
	encoded, err := json.Marshal(kinds)
	if err != nil {
		return err
	}
	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		// Reserve the writer before checking ownership, so competing producers
		// cannot both observe absence and one then fail the other's live run.
		if _, err := tx.ExecContext(ctx, `UPDATE probe_runs SET state=state WHERE id=?`, runID); err != nil {
			return err
		}
		var planned int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_run_plans WHERE run_id=?`, runID).Scan(&planned); err != nil {
			return err
		}
		if planned != 0 {
			return domain.NewConflictError("probe_plan_exists", "probe run already has an execution plan")
		}
		var state string
		if err := tx.QueryRowContext(ctx, `SELECT state FROM probe_runs WHERE id=?`, runID).Scan(&state); err != nil {
			return err
		}
		if state != "queued" && state != "running" {
			return domain.NewConflictError("run_terminal", "cannot plan terminal run")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO probe_run_plans(run_id,source,kinds,target_node_count) VALUES(?,?,?,?)`, runID, source, string(encoded), len(nodes)); err != nil {
			return err
		}
		now := domain.NowUTC().Format(time.RFC3339Nano)
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO probe_run_items(id,run_id,node_logical_id,kind,connection_revision,state,created_at,updated_at) VALUES(?,?,?,?,?,'pending',?,?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, n := range nodes {
			for _, k := range kinds {
				var rev *int64
				if n.ConnectionRevision > 0 {
					value := n.ConnectionRevision
					rev = &value
				}
				if _, err := stmt.ExecContext(ctx, domain.ProbeItemID(runID, n.LogicalID, k), runID, n.LogicalID, string(k), rev, now, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (r *probeRunRepository) TransitionItem(ctx context.Context, id, state, reason string) error {
	var allowed, stamp string
	switch state {
	case "queued":
		allowed = "'pending'"
		stamp = "queued_at"
	case "running":
		allowed = "'queued'"
		stamp = "started_at"
	case "skipped", "failed", "cancelled", "expired":
		allowed = "'pending','queued','running'"
		stamp = "finished_at"
	default:
		return domain.NewValidationError("invalid_item_transition", "invalid probe item transition")
	}
	now := domain.NowUTC().Format(time.RFC3339Nano)
	result, err := r.db.ExecContext(ctx, `UPDATE probe_run_items SET state=?,reason=?,updated_at=?,`+stamp+`=? WHERE id=? AND state IN (`+allowed+`)`, state, reason, now, now, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	var current string
	if err := r.db.QueryRowContext(ctx, `SELECT state FROM probe_run_items WHERE id=?`, id).Scan(&current); err != nil {
		return err
	}
	// Cancellation may close an item concurrently with queue admission. It must not
	// be re-opened, and the queue must not execute it after this conflict.
	if current == state && state != "queued" && state != "running" {
		return nil
	}
	return domain.NewConflictError("item_terminal_or_out_of_order", fmt.Sprintf("cannot transition item from %s to %s", current, state))
}

func (r *probeRunRepository) ListItems(ctx context.Context, runID string, page, pageSize int) ([]domain.ProbeItem, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_run_items WHERE run_id=?`, runID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id,run_id,node_logical_id,kind,connection_revision,state,reason,created_at,updated_at,queued_at,started_at,finished_at,observation_id,verdict FROM probe_run_items WHERE run_id=? ORDER BY rowid LIMIT ? OFFSET ?`, runID, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]domain.ProbeItem, 0)
	for rows.Next() {
		var item domain.ProbeItem
		var created, updated string
		var queued, started, finished sql.NullString
		if err := rows.Scan(&item.ID, &item.RunID, &item.NodeLogicalID, &item.Kind, &item.ConnectionRevision, &item.State, &item.Reason, &created, &updated, &queued, &started, &finished, &item.ObservationID, &item.Verdict); err != nil {
			return nil, 0, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		item.QueuedAt = parseItemTime(queued)
		item.StartedAt = parseItemTime(started)
		item.FinishedAt = parseItemTime(finished)
		items = append(items, item)
	}
	return items, total, rows.Err()
}
func parseItemTime(value sql.NullString) *time.Time {
	if !value.Valid {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value.String)
	if err != nil {
		return nil
	}
	return &parsed
}

// One statement supplies the plan marker and phase counts from the same SQLite
// snapshot. Legacy history remains explicitly unavailable, not zero-complete.
func (r *probeRunRepository) AttachProgress(ctx context.Context, runs []*domain.ProbeRun) error {
	if len(runs) == 0 {
		return nil
	}
	args := make([]any, len(runs))
	marks := make([]string, len(runs))
	byID := make(map[string]*domain.ProbeRun, len(runs))
	for i, run := range runs {
		args[i] = run.ID
		marks[i] = "?"
		byID[run.ID] = run
		run.Source = "unknown"
		run.Kinds = []domain.ProbeKind{}
		run.ProgressAvailable = false
		run.Progress = nil
	}
	var hasPlanTable int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='probe_run_plans'`).Scan(&hasPlanTable); err != nil {
		return err
	}
	if hasPlanTable == 0 {
		return nil
	} // read-only legacy/offline schema; never invent a plan
	rows, err := r.db.QueryContext(ctx, `SELECT p.run_id,p.source,p.kinds,p.target_node_count,i.state,COUNT(i.id) FROM probe_run_plans p LEFT JOIN probe_run_items i ON i.run_id=p.run_id WHERE p.run_id IN (`+strings.Join(marks, ",")+`) GROUP BY p.run_id,i.state`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, source, kinds string
		var targets, count int
		var phase sql.NullString
		if err := rows.Scan(&id, &source, &kinds, &targets, &phase, &count); err != nil {
			return err
		}
		run := byID[id]
		run.ProgressAvailable = true
		run.Source = source
		run.TargetNodeCount = targets
		if err := json.Unmarshal([]byte(kinds), &run.Kinds); err != nil {
			return err
		}
		if run.Progress == nil {
			run.Progress = &domain.ProbeProgress{}
		}
		p := run.Progress
		p.Total += count
		switch phase.String {
		case "pending":
			p.Pending = count
		case "queued":
			p.Queued = count
		case "running":
			p.Running = count
		case "completed":
			p.Completed = count
		case "skipped":
			p.Skipped = count
		case "failed":
			p.Failed = count
		case "cancelled":
			p.Cancelled = count
		case "expired":
			p.Expired = count
		}
	}
	return rows.Err()
}
