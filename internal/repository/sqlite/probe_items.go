package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

func (r *probeRunRepository) CreatePlanned(ctx context.Context, run *domain.ProbeRun, nodes []domain.Node, kinds []domain.ProbeKind) error {
	if err := WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		if err := insertProbeRun(ctx, tx, run); err != nil {
			return err
		}
		return planProbeItems(ctx, tx, run.ID, runSource(run), nodes, kinds)
	}); err != nil {
		return err
	}
	run.ProgressAvailable = true
	run.Source = runSource(run)
	run.TargetNodeCount = len(nodes)
	run.Kinds = append([]domain.ProbeKind{}, kinds...)
	run.Progress = &domain.ProbeProgress{Total: len(nodes) * len(kinds), Pending: len(nodes) * len(kinds)}
	return nil
}

func runSource(run *domain.ProbeRun) string {
	switch run.ActorScope {
	case "system:periodic-probe":
		return "periodic"
	case "maintenance":
		return "maintenance"
	default:
		return "manual"
	}
}

func (r *probeRunRepository) PlanItems(ctx context.Context, runID, source string, nodes []domain.Node, kinds []domain.ProbeKind) error {
	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		return planProbeItems(ctx, tx, runID, source, nodes, kinds)
	})
}

func planProbeItems(ctx context.Context, tx *sql.Tx, runID, source string, nodes []domain.Node, kinds []domain.ProbeKind) error {
	if len(nodes) == 0 || len(kinds) == 0 || len(nodes) > domain.MaxProbePlanItems/len(kinds) {
		return domain.NewValidationError("invalid_probe_plan", "probe plan must contain 1 to 10000 items")
	}
	encoded, err := json.Marshal(kinds)
	if err != nil {
		return err
	}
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
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// A cancelled/expired producer may still be unwinding after count
		// retention retired its ledger. The deterministic item identity binds
		// it to the exact terminal receipt. Reject admission as terminal, but
		// let the owner's non-execution tail persist current baseline evidence.
		runID, _, validID := strings.Cut(id, "/")
		var retired bool
		if validID {
			if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM probe_run_receipts WHERE id=?)`, runID).Scan(&retired); err != nil {
				return err
			}
		}
		if retired {
			return domain.NewConflictError("item_terminal_or_out_of_order", "probe item belongs to a retired terminal run")
		}
		return domain.NewNotFoundError("probe_item_not_found", "probe item not found")
	}
	// Cancellation may close an item concurrently with queue admission. It must not
	// be re-opened, and the queue must not execute it after this conflict.
	if current == state && state != "queued" && state != "running" {
		return nil
	}
	return domain.NewConflictError("item_terminal_or_out_of_order", fmt.Sprintf("cannot transition item from %s to %s", current, state))
}

func (r *probeRunRepository) ListItems(ctx context.Context, runID string, page, pageSize int) ([]domain.ProbeItem, int, error) {
	return r.ListItemsForNodes(ctx, runID, nil, page, pageSize)
}

func (r *probeRunRepository) ListItemsForNodes(ctx context.Context, runID string, nodeIDs []string, page, pageSize int) ([]domain.ProbeItem, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	where := "i.run_id=?"
	args := []any{runID}
	if len(nodeIDs) > 0 {
		marks := make([]string, len(nodeIDs))
		for i, id := range nodeIDs {
			marks[i] = "?"
			args = append(args, id)
		}
		where += " AND i.node_logical_id IN (" + strings.Join(marks, ",") + ")"
	}
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_run_items i WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := r.db.QueryContext(ctx, `SELECT i.id,i.run_id,i.node_logical_id,i.kind,i.connection_revision,i.state,i.reason,i.created_at,i.updated_at,i.queued_at,i.started_at,i.finished_at,i.observation_id,i.verdict,i.result_error,COALESCE(o.redacted_summary,''),COALESCE(o.evidence_data,'') FROM probe_run_items i LEFT JOIN probe_observations o ON o.id=i.observation_id AND o.probe_run_id=i.run_id AND o.node_logical_id=i.node_logical_id AND o.kind=i.kind AND o.connection_revision IS i.connection_revision WHERE `+where+` ORDER BY i.rowid LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]domain.ProbeItem, 0)
	for rows.Next() {
		var item domain.ProbeItem
		var created, updated string
		var queued, started, finished sql.NullString
		var observation domain.ProbeObservation
		if err := rows.Scan(&item.ID, &item.RunID, &item.NodeLogicalID, &item.Kind, &item.ConnectionRevision, &item.State, &item.Reason, &created, &updated, &queued, &started, &finished, &item.ObservationID, &item.Verdict, &item.ResultError, &observation.RedactedSummary, &observation.EvidenceData); err != nil {
			return nil, 0, err
		}
		observation.SyncEvidenceData()
		if observation.Attempt != nil {
			item.ObservationReason = observation.Attempt.Reason
		} else {
			// Historical evidence may only have the safe reason token.
			for _, token := range strings.Fields(observation.RedactedSummary) {
				if strings.HasPrefix(token, "reason=") {
					item.ObservationReason = strings.TrimPrefix(token, "reason=")
					break
				}
			}
		}
		item.Platforms = observation.Platforms
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		item.QueuedAt = parseItemTime(queued)
		item.StartedAt = parseItemTime(started)
		item.FinishedAt = parseItemTime(finished)
		items = append(items, item)
	}
	return items, total, rows.Err()
}

// The observation remains a completed, saved fact. Record which exact item
// failed to save its downstream result so batch failures stay attributable.
func (r *probeRunRepository) RecordItemResultError(ctx context.Context, id, reason string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE probe_run_items SET result_error=? WHERE id=? AND state='completed' AND result_error IN ('',?)`, reason, id, reason)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return domain.NewConflictError("item_result_error_unavailable", "completed item is unavailable or has a different result error")
	}
	return nil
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
