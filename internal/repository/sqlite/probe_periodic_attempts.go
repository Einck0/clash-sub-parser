package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

var _ domain.ProbePeriodicItemRepository = (*probeRunRepository)(nil)

// The node-leading partial index in migration 38 bounds each history lookup to
// the requested targets. CROSS JOIN keeps targets outside the item lookup;
// normalize times for exact subsecond/offset ordering.
const latestPeriodicItemsSQL = `WITH targets(node_id,revision) AS (VALUES %[1]s), activity AS (
 SELECT i.id,i.run_id,i.node_logical_id,i.kind,i.connection_revision,i.state,i.updated_at,i.finished_at,i.verdict
 FROM targets t CROSS JOIN probe_run_items i ON i.node_logical_id=t.node_id AND i.connection_revision IS t.revision
 CROSS JOIN probe_run_plans p ON p.run_id=i.run_id AND p.source='periodic'
 WHERE i.kind IN (%[2]s) AND i.state IN ('completed','skipped','failed','cancelled','expired')
 AND csp_probe_order_time(COALESCE(NULLIF(i.finished_at,''),i.updated_at))<=?
 UNION ALL
 SELECT a.id,a.run_id,a.node_logical_id,a.kind,a.connection_revision,a.state,a.updated_at,a.finished_at,NULL
 FROM targets t CROSS JOIN probe_periodic_activity a ON a.node_logical_id=t.node_id AND a.connection_revision IS t.revision
 WHERE a.kind IN (%[2]s) AND a.activity_at<=?
), ranked AS (
 SELECT *,ROW_NUMBER() OVER (PARTITION BY node_logical_id,kind ORDER BY csp_probe_order_time(COALESCE(NULLIF(finished_at,''),updated_at)) DESC,id DESC) AS rank
 FROM activity
) SELECT id,run_id,node_logical_id,kind,connection_revision,state,updated_at,finished_at,verdict FROM ranked WHERE rank=1`

// This is shared by checkpoint selection and run deletion so they retire exactly
// the same display history within one write transaction.
const prunableProbeRunIDsSQL = `SELECT id FROM probe_runs
 WHERE state NOT IN ('queued','running') AND julianday(created_at)<julianday(?) AND id NOT IN (
 SELECT id FROM probe_runs WHERE state NOT IN ('queued','running') ORDER BY created_at DESC,id DESC LIMIT ?
)`

// checkpointPeriodicActivity copies genuine terminal identities before their
// run/plan/item rows disappear. Only the inventory's current revision qualifies;
// late old-revision results cannot replace a newer connection's checkpoint.
func checkpointPeriodicActivity(ctx context.Context, tx *sql.Tx, cutoff string, keep int, asOf time.Time) error {
	const query = `WITH retired AS (` + prunableProbeRunIDsSQL + `), ranked AS (
 SELECT i.node_logical_id,i.kind,i.id,i.run_id,i.connection_revision,i.state,i.updated_at,i.finished_at,
 csp_probe_order_time(COALESCE(NULLIF(i.finished_at,''),i.updated_at)) AS activity_at,
 ROW_NUMBER() OVER (PARTITION BY i.node_logical_id,i.kind ORDER BY csp_probe_order_time(COALESCE(NULLIF(i.finished_at,''),i.updated_at)) DESC,i.id DESC) AS rank
 FROM retired r CROSS JOIN probe_run_plans p ON p.run_id=r.id AND p.source='periodic'
 CROSS JOIN probe_run_items i ON i.run_id=r.id
 CROSS JOIN nodes n ON n.logical_id=i.node_logical_id
 LEFT JOIN node_connection_heads h ON h.logical_id=n.logical_id
 WHERE i.connection_revision IS COALESCE(h.connection_revision,n.connection_revision)
 AND i.kind IN ('baseline','geo','streaming','ai','speed','ip_risk')
 AND i.state IN ('completed','skipped','failed','cancelled','expired')
 AND csp_probe_order_time(COALESCE(NULLIF(i.finished_at,''),i.updated_at))<=?
)
 INSERT INTO probe_periodic_activity(node_logical_id,kind,id,run_id,connection_revision,state,updated_at,finished_at,activity_at)
 SELECT node_logical_id,kind,id,run_id,connection_revision,state,updated_at,finished_at,activity_at FROM ranked WHERE rank=1
 ON CONFLICT(node_logical_id,kind) DO UPDATE SET
 id=excluded.id,run_id=excluded.run_id,connection_revision=excluded.connection_revision,state=excluded.state,
 updated_at=excluded.updated_at,finished_at=excluded.finished_at,activity_at=excluded.activity_at
 WHERE probe_periodic_activity.connection_revision IS NOT excluded.connection_revision
 OR excluded.activity_at>probe_periodic_activity.activity_at
 OR (excluded.activity_at=probe_periodic_activity.activity_at AND excluded.id>probe_periodic_activity.id)`
	_, err := tx.ExecContext(ctx, query, cutoff, keep, asOf.UTC().Format(probeTimeLayout))
	if err != nil {
		return fmt.Errorf("checkpoint periodic terminal activity: %w", err)
	}
	return nil
}

// ListLatestPeriodicItems merges retained items with scheduling checkpoints for
// the requested node/revision/kind histories. Both use persisted plan source
// qualification; a checkpoint is not display history or observational evidence.
func (r *probeRunRepository) ListLatestPeriodicItems(ctx context.Context, nodes []domain.Node, kinds []domain.ProbeKind, asOf time.Time) (map[string]map[domain.ProbeKind]domain.ProbeItem, error) {
	result := make(map[string]map[domain.ProbeKind]domain.ProbeItem)
	if len(nodes) == 0 || len(kinds) == 0 {
		return result, nil
	}
	kindMarks := make([]string, len(kinds))
	for i := range kinds {
		kindMarks[i] = "?"
	}
	// Each live/checkpoint branch binds kinds and its own clock bound.
	batchSize := (999 - 2*(len(kinds)+1)) / 2
	if batchSize < 1 {
		return nil, fmt.Errorf("too many periodic probe kinds: %d", len(kinds))
	}
	for start := 0; start < len(nodes); start += batchSize {
		end := start + batchSize
		if end > len(nodes) {
			end = len(nodes)
		}
		targetMarks := make([]string, 0, end-start)
		args := make([]any, 0, (end-start)*2+2*(len(kinds)+1))
		for _, node := range nodes[start:end] {
			targetMarks = append(targetMarks, "(?,?)")
			var revision any
			if node.ConnectionRevision > 0 {
				revision = node.ConnectionRevision
			}
			args = append(args, node.LogicalID, revision)
		}
		for branch := 0; branch < 2; branch++ {
			for _, kind := range kinds {
				args = append(args, string(kind))
			}
			args = append(args, asOf.UTC().Format(probeTimeLayout))
		}
		// csp_probe_order_time preserves subsecond order, unlike julianday or
		// raw RFC3339Nano text. A future terminal stamp cannot delay a sweep.
		query := fmt.Sprintf(latestPeriodicItemsSQL, strings.Join(targetMarks, ","), strings.Join(kindMarks, ","))
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("query latest periodic items: %w", err)
		}
		for rows.Next() {
			var item domain.ProbeItem
			var updated string
			var finished sql.NullString
			if err := rows.Scan(&item.ID, &item.RunID, &item.NodeLogicalID, &item.Kind, &item.ConnectionRevision, &item.State, &updated, &finished, &item.Verdict); err != nil {
				rows.Close()
				return nil, err
			}
			item.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("parse periodic item updated_at: %w", err)
			}
			item.FinishedAt = parseItemTime(finished)
			if finished.Valid && finished.String != "" && item.FinishedAt == nil {
				rows.Close()
				return nil, fmt.Errorf("invalid periodic item finished_at")
			}
			if result[item.NodeLogicalID] == nil {
				result[item.NodeLogicalID] = make(map[domain.ProbeKind]domain.ProbeItem)
			}
			result[item.NodeLogicalID][item.Kind] = item
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}
