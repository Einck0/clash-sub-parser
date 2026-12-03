package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

// Fixed-width UTC preserves chronological TEXT ordering, including exact-second
// legacy rows normalized by migration 36 and new subsecond service admissions.
const probeTimeLayout = "2006-01-02T15:04:05.000000000Z"

type probeRunRepository struct {
	db *sql.DB
}

// NewProbeRunRepository constructs a SQLite implementation of domain.ProbeRunRepository.
func NewProbeRunRepository(db *sql.DB) domain.ProbeRunRepository {
	return &probeRunRepository{db: db}
}

func (r *probeRunRepository) GetByID(ctx context.Context, id string) (*domain.ProbeRun, error) {
	const query = `
	SELECT id, idempotency_key, actor_scope, config_revision, state, deadline_at, created_at, updated_at, request_fingerprint, failure_reason
	FROM probe_runs
	WHERE id = ?;`

	var run domain.ProbeRun
	var stateStr, deadlineStr, createdStr, updatedStr string

	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&run.ID,
		&run.IdempotencyKey,
		&run.ActorScope,
		&run.ConfigRevision,
		&stateStr,
		&deadlineStr,
		&createdStr,
		&updatedStr,
		&run.RequestFingerprint,
		&run.FailureReason,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.NewNotFoundError("probe_run_not_found", fmt.Sprintf("probe run %s not found", id))
		}
		return nil, fmt.Errorf("failed to query probe run %s: %w", id, err)
	}

	run.State = domain.ProbeRunState(stateStr)
	run.DeadlineAt, _ = time.Parse(time.RFC3339, deadlineStr)
	run.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	run.UpdatedAt, _ = time.Parse(time.RFC3339, updatedStr)

	if err := r.AttachProgress(ctx, []*domain.ProbeRun{&run}); err != nil {
		return nil, err
	}
	return &run, nil
}

func (r *probeRunRepository) GetByIdempotencyKey(ctx context.Context, actorScope string, key string) (*domain.ProbeRun, error) {
	const query = `
	SELECT id, idempotency_key, actor_scope, config_revision, state, deadline_at, created_at, updated_at, request_fingerprint, failure_reason
	FROM probe_runs
	WHERE actor_scope = ? AND idempotency_key = ?;`

	var run domain.ProbeRun
	var stateStr, deadlineStr, createdStr, updatedStr string

	err := r.db.QueryRowContext(ctx, query, actorScope, key).Scan(
		&run.ID,
		&run.IdempotencyKey,
		&run.ActorScope,
		&run.ConfigRevision,
		&stateStr,
		&deadlineStr,
		&createdStr,
		&updatedStr,
		&run.RequestFingerprint,
		&run.FailureReason,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.NewNotFoundError("probe_run_not_found", fmt.Sprintf("probe run for scope %s and key %s not found", actorScope, key))
		}
		return nil, fmt.Errorf("failed to query probe run by idempotency key: %w", err)
	}

	run.State = domain.ProbeRunState(stateStr)
	run.DeadlineAt, _ = time.Parse(time.RFC3339, deadlineStr)
	run.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	run.UpdatedAt, _ = time.Parse(time.RFC3339, updatedStr)

	if err := r.AttachProgress(ctx, []*domain.ProbeRun{&run}); err != nil {
		return nil, err
	}
	return &run, nil
}

func (r *probeRunRepository) Create(ctx context.Context, run *domain.ProbeRun) error {
	return insertProbeRun(ctx, r.db, run)
}

type probeRunWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func insertProbeRun(ctx context.Context, writer probeRunWriter, run *domain.ProbeRun) error {
	const query = `
	INSERT INTO probe_runs (id, idempotency_key, actor_scope, config_revision, state, deadline_at, created_at, updated_at, request_fingerprint)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(actor_scope, idempotency_key) DO NOTHING;`

	now := domain.NowUTC()
	nowStr := now.Format(time.RFC3339)
	deadlineStr := run.DeadlineAt.Format(time.RFC3339)
	createdStr := run.CreatedAt.UTC().Format(probeTimeLayout)
	if run.CreatedAt.IsZero() {
		createdStr = now.Format(probeTimeLayout)
	}
	updatedStr := run.UpdatedAt.Format(time.RFC3339)
	if run.UpdatedAt.IsZero() {
		updatedStr = nowStr
	}

	result, err := writer.ExecContext(ctx, query,
		run.ID,
		run.IdempotencyKey,
		run.ActorScope,
		run.ConfigRevision,
		string(run.State),
		deadlineStr,
		createdStr,
		updatedStr,
		run.RequestFingerprint,
	)
	if err != nil {
		return fmt.Errorf("failed to insert probe run: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return domain.NewConflictError("probe_run_exists", "a run already uses this actor and idempotency key")
	}
	return nil
}

func (r *probeRunRepository) UpdateState(ctx context.Context, id string, state domain.ProbeRunState) error {
	return r.UpdateOutcome(ctx, id, state, "")
}

// UpdateOutcome commits the safe reason and lifecycle in the same guarded write.
func (r *probeRunRepository) UpdateOutcome(ctx context.Context, id string, state domain.ProbeRunState, reason string) error {
	if !state.IsValid() {
		return domain.NewValidationError("invalid_probe_state", "invalid probe run state")
	}
	// Terminal facts are immutable even when cancellation races a runner's
	// stale in-memory state. A running run also cannot be requeued.
	const query = `
	UPDATE probe_runs SET state = ?, updated_at = ?, failure_reason = ?
	WHERE id = ? AND state IN ('queued', 'running')
	  AND NOT (state = 'running' AND ? = 'queued');`

	updatedStr := domain.NowUTC().Format(time.RFC3339)
	res, err := r.db.ExecContext(ctx, query, string(state), updatedStr, reason, id, string(state))
	if err != nil {
		return fmt.Errorf("failed to update probe run state: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		current, err := r.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if current.State == state {
			return nil // idempotent terminal persistence
		}
		return domain.NewConflictError("invalid_state_transition", fmt.Sprintf("cannot transition probe run %s from %s to %s", id, current.State, state))
	}
	return nil
}

func (r *probeRunRepository) List(ctx context.Context, state *domain.ProbeRunState, page, pageSize int) ([]domain.ProbeRun, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 50
	}
	where := ""
	args := make([]any, 0, 1)
	if state != nil {
		where = " WHERE state = ?"
		args = append(args, string(*state))
	}
	var total int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM probe_runs"+where+";", args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count probe runs: %w", err)
	}
	query := "SELECT id, idempotency_key, actor_scope, config_revision, state, deadline_at, created_at, updated_at, request_fingerprint, failure_reason FROM probe_runs" + where + " ORDER BY created_at DESC LIMIT ? OFFSET ?;"
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list probe runs: %w", err)
	}
	defer rows.Close()
	items := make([]domain.ProbeRun, 0)
	for rows.Next() {
		var run domain.ProbeRun
		var stateStr, deadlineStr, createdStr, updatedStr string
		if err := rows.Scan(&run.ID, &run.IdempotencyKey, &run.ActorScope, &run.ConfigRevision, &stateStr, &deadlineStr, &createdStr, &updatedStr, &run.RequestFingerprint, &run.FailureReason); err != nil {
			return nil, 0, fmt.Errorf("failed to scan probe run: %w", err)
		}
		run.State = domain.ProbeRunState(stateStr)
		run.DeadlineAt, _ = time.Parse(time.RFC3339, deadlineStr)
		run.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		run.UpdatedAt, _ = time.Parse(time.RFC3339, updatedStr)
		items = append(items, run)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating probe runs: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	pointers := make([]*domain.ProbeRun, len(items))
	for i := range items {
		pointers[i] = &items[i]
	}
	if err := r.AttachProgress(ctx, pointers); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *probeRunRepository) ListActive(ctx context.Context) ([]domain.ProbeRun, error) {
	const query = `
	SELECT id, idempotency_key, actor_scope, config_revision, state, deadline_at, created_at, updated_at, request_fingerprint, failure_reason
	FROM probe_runs
	WHERE state IN ('queued', 'running')
	ORDER BY created_at ASC;`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to query active probe runs: %w", err)
	}
	defer rows.Close()

	runs := make([]domain.ProbeRun, 0)
	for rows.Next() {
		var run domain.ProbeRun
		var stateStr, deadlineStr, createdStr, updatedStr string

		err := rows.Scan(
			&run.ID,
			&run.IdempotencyKey,
			&run.ActorScope,
			&run.ConfigRevision,
			&stateStr,
			&deadlineStr,
			&createdStr,
			&updatedStr,
			&run.RequestFingerprint,
			&run.FailureReason,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan active probe run: %w", err)
		}

		run.State = domain.ProbeRunState(stateStr)
		run.DeadlineAt, _ = time.Parse(time.RFC3339, deadlineStr)
		run.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		run.UpdatedAt, _ = time.Parse(time.RFC3339, updatedStr)

		runs = append(runs, run)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating active probe runs: %w", err)
	}
	return runs, nil
}

func (r *probeRunRepository) PruneHistory(ctx context.Context, keep int) error {
	if keep <= 0 {
		keep = 100
	}
	// Retain every identity for the full 24h idempotency window, independently
	// of the history count. Active work is retained even beyond that window.
	const deleteRunsQ = `DELETE FROM probe_runs WHERE id IN (` + prunableProbeRunIDsSQL + `);`
	now := domain.NowUTC()
	cutoff := now.Add(-24 * time.Hour).Format(time.RFC3339Nano)
	// Checkpoint real periodic activity before cascading away display history.
	// A checkpoint or delete failure must roll back both operations together.
	if err := WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		if err := checkpointPeriodicActivity(ctx, tx, cutoff, keep, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, deleteRunsQ, cutoff, keep)
		return err
	}); err != nil {
		return fmt.Errorf("failed to prune probe_runs: %w", err)
	}

	// 2. Retain all active batches as well as the latest terminal history.
	const deleteBatchesQ = `DELETE FROM probe_batches
	WHERE state NOT IN ('pending', 'running') AND id NOT IN (
	  SELECT id FROM probe_batches WHERE state NOT IN ('pending', 'running') ORDER BY created_at DESC LIMIT ?
	);`
	if _, err := r.db.ExecContext(ctx, deleteBatchesQ, keep); err != nil {
		return fmt.Errorf("failed to prune probe batches: %w", err)
	}

	// 3. Delete orphaned probe_observations that are not in latest probe_runs and not the latest per node+kind
	deleteObsQ := `
	DELETE FROM probe_observations 
	WHERE probe_run_id NOT IN (SELECT id FROM probe_runs)
	  AND id NOT IN (
	    SELECT po.id FROM probe_observations po
	    JOIN (
	      SELECT node_logical_id, kind, MAX(observed_at) AS max_at
	      FROM probe_observations GROUP BY node_logical_id, kind
	    ) latest ON po.node_logical_id = latest.node_logical_id AND po.kind = latest.kind AND po.observed_at = latest.max_at
	  )
	  AND id NOT IN (
	    SELECT po.id FROM probe_observations po
	    WHERE po.id=(SELECT latest.id FROM probe_observations latest
	      WHERE latest.node_logical_id=po.node_logical_id AND latest.kind=po.kind
	      ORDER BY ` + probeObservationOrderSQL("latest") + ` LIMIT 1)
	  );`
	if _, err := r.db.ExecContext(ctx, deleteObsQ); err != nil {
		return fmt.Errorf("failed to prune probe observations: %w", err)
	}
	return nil
}

// ProbeObservationRepository implementation

type probeObservationRepository struct {
	db *sql.DB
}

// NewProbeObservationRepository constructs a SQLite implementation of domain.ProbeObservationRepository.
func NewProbeObservationRepository(db *sql.DB) domain.ProbeObservationRepository {
	return &probeObservationRepository{db: db}
}

func (r *probeObservationRepository) GetByID(ctx context.Context, id string) (*domain.ProbeObservation, error) {
	const query = `
	SELECT id, probe_run_id, node_logical_id, kind, verdict, evidence_digest, observed_at, latency_ms, redacted_summary, connection_revision, evidence_data
	FROM probe_observations
	WHERE id = ?;`

	var obs domain.ProbeObservation
	var kindStr, verdictStr, observedStr string

	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&obs.ID,
		&obs.ProbeRunID,
		&obs.NodeLogicalID,
		&kindStr,
		&verdictStr,
		&obs.EvidenceDigest,
		&observedStr,
		&obs.LatencyMS,
		&obs.RedactedSummary,
		&obs.ConnectionRevision,
		&obs.EvidenceData,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.NewNotFoundError("observation_not_found", fmt.Sprintf("probe observation %s not found", id))
		}
		return nil, fmt.Errorf("failed to query probe observation %s: %w", id, err)
	}

	obs.Kind = domain.ProbeKind(kindStr)
	obs.Verdict = domain.ProbeVerdict(verdictStr)
	obs.ObservedAt, _ = time.Parse(time.RFC3339, observedStr)
	obs.SyncEvidenceData()

	items := []domain.ProbeObservation{obs}
	if err := r.attachRiskSources(ctx, items); err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (r *probeObservationRepository) ListByRun(ctx context.Context, runID string) ([]domain.ProbeObservation, error) {
	const query = `
	SELECT id, probe_run_id, node_logical_id, kind, verdict, evidence_digest, observed_at, latency_ms, redacted_summary, connection_revision, evidence_data
	FROM probe_observations
	WHERE probe_run_id = ?
	ORDER BY csp_probe_order_time(observed_at) ASC, id ASC;`

	rows, err := r.db.QueryContext(ctx, query, runID)
	if err != nil {
		return nil, fmt.Errorf("failed to query probe observations for run %s: %w", runID, err)
	}
	defer rows.Close()

	items := make([]domain.ProbeObservation, 0)
	for rows.Next() {
		var obs domain.ProbeObservation
		var kindStr, verdictStr, observedStr string

		err := rows.Scan(
			&obs.ID,
			&obs.ProbeRunID,
			&obs.NodeLogicalID,
			&kindStr,
			&verdictStr,
			&obs.EvidenceDigest,
			&observedStr,
			&obs.LatencyMS,
			&obs.RedactedSummary,
			&obs.ConnectionRevision,
			&obs.EvidenceData,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan probe observation: %w", err)
		}

		obs.Kind = domain.ProbeKind(kindStr)
		obs.Verdict = domain.ProbeVerdict(verdictStr)
		obs.ObservedAt, _ = time.Parse(time.RFC3339, observedStr)
		obs.SyncEvidenceData()

		items = append(items, obs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating probe observations: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := r.attachRiskSources(ctx, items); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *probeObservationRepository) ListByNode(ctx context.Context, nodeLogicalID string, limit int) ([]domain.ProbeObservation, error) {
	if limit <= 0 {
		limit = 20
	}

	const query = `
	SELECT id, probe_run_id, node_logical_id, kind, verdict, evidence_digest, observed_at, latency_ms, redacted_summary, connection_revision, evidence_data
	FROM probe_observations
	WHERE node_logical_id = ?
	ORDER BY csp_probe_order_time(observed_at) DESC, id DESC
	LIMIT ?;`

	rows, err := r.db.QueryContext(ctx, query, nodeLogicalID, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query observations for node %s: %w", nodeLogicalID, err)
	}
	defer rows.Close()

	items := make([]domain.ProbeObservation, 0)
	for rows.Next() {
		var obs domain.ProbeObservation
		var kindStr, verdictStr, observedStr string

		err := rows.Scan(
			&obs.ID,
			&obs.ProbeRunID,
			&obs.NodeLogicalID,
			&kindStr,
			&verdictStr,
			&obs.EvidenceDigest,
			&observedStr,
			&obs.LatencyMS,
			&obs.RedactedSummary,
			&obs.ConnectionRevision,
			&obs.EvidenceData,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan probe observation: %w", err)
		}

		obs.Kind = domain.ProbeKind(kindStr)
		obs.Verdict = domain.ProbeVerdict(verdictStr)
		obs.ObservedAt, _ = time.Parse(time.RFC3339, observedStr)
		obs.SyncEvidenceData()

		items = append(items, obs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating node observations: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := r.attachRiskSources(ctx, items); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *probeObservationRepository) ListByNodePaginated(ctx context.Context, nodeLogicalID string, page, pageSize int) ([]domain.ProbeObservation, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}

	var total int
	const countQuery = `SELECT COUNT(*) FROM probe_observations WHERE node_logical_id = ?;`
	if err := r.db.QueryRowContext(ctx, countQuery, nodeLogicalID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count observations for node %s: %w", nodeLogicalID, err)
	}

	if total == 0 {
		return []domain.ProbeObservation{}, 0, nil
	}

	const query = `
	SELECT id, probe_run_id, node_logical_id, kind, verdict, evidence_digest, observed_at, latency_ms, redacted_summary, connection_revision, evidence_data
	FROM probe_observations
	WHERE node_logical_id = ?
	ORDER BY csp_probe_order_time(observed_at) DESC, id DESC
	LIMIT ? OFFSET ?;`

	offset := (page - 1) * pageSize
	rows, err := r.db.QueryContext(ctx, query, nodeLogicalID, pageSize, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query observations for node %s: %w", nodeLogicalID, err)
	}
	defer rows.Close()

	items := make([]domain.ProbeObservation, 0)
	for rows.Next() {
		var obs domain.ProbeObservation
		var kindStr, verdictStr, observedStr string

		err := rows.Scan(
			&obs.ID,
			&obs.ProbeRunID,
			&obs.NodeLogicalID,
			&kindStr,
			&verdictStr,
			&obs.EvidenceDigest,
			&observedStr,
			&obs.LatencyMS,
			&obs.RedactedSummary,
			&obs.ConnectionRevision,
			&obs.EvidenceData,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan probe observation: %w", err)
		}

		obs.Kind = domain.ProbeKind(kindStr)
		obs.Verdict = domain.ProbeVerdict(verdictStr)
		obs.ObservedAt, _ = time.Parse(time.RFC3339, observedStr)
		obs.SyncEvidenceData()

		items = append(items, obs)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating node observations: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	if err := r.attachRiskSources(ctx, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// Use one total order for readback, filters and retention. An unattributed
// baseline occupies the actual head's selection slot without changing its
// stored revision; the shared classifier must still return unknown for it.
func probeObservationOrderSQL(alias string) string {
	p := alias + "."
	revision := `COALESCE(` + p + `connection_revision, (
		SELECT COALESCE(rank_head.connection_revision, rank_node.connection_revision)
		FROM nodes rank_node LEFT JOIN node_connection_heads rank_head ON rank_head.logical_id=rank_node.logical_id
		WHERE rank_node.logical_id=` + p + `node_logical_id), 0)`
	return `CASE WHEN ` + p + `kind='baseline' THEN ` + revision + ` END DESC,
		CASE WHEN ` + p + `kind='baseline' THEN csp_probe_order_time(COALESCE(NULLIF(` + p + `attempted_at,''), ` + p + `observed_at)) END DESC,
		CASE WHEN ` + p + `kind IN ('baseline','ip_risk') THEN csp_probe_order_time(` + p + `observed_at) ELSE ` + p + `observed_at END DESC, ` + p + `id DESC`
}

func buildLatestByNodesQuery(nodePlaceholders, kindPlaceholders []string) string {
	whereClause := fmt.Sprintf("node_logical_id IN (%s)", strings.Join(nodePlaceholders, ", "))
	if len(kindPlaceholders) > 0 {
		whereClause = fmt.Sprintf("%s AND kind IN (%s)", whereClause, strings.Join(kindPlaceholders, ", "))
	}
	return fmt.Sprintf(`
	WITH ranked_observations AS (
		SELECT id, probe_run_id, node_logical_id, kind, verdict,
		       evidence_digest, observed_at, latency_ms, redacted_summary, connection_revision, evidence_data,
		       ROW_NUMBER() OVER (
		           PARTITION BY node_logical_id, kind
		           ORDER BY %s
		       ) AS rn
		FROM probe_observations po
		WHERE %s
	)
	SELECT id, probe_run_id, node_logical_id, kind, verdict,
	       evidence_digest, observed_at, latency_ms, redacted_summary, connection_revision, evidence_data
	FROM ranked_observations
	WHERE rn = 1;`, probeObservationOrderSQL("po"), whereClause)
}

func (r *probeObservationRepository) ListLatestByNodes(ctx context.Context, nodeLogicalIDs []string, kinds []domain.ProbeKind) (map[string]map[domain.ProbeKind]domain.ProbeObservation, error) {
	result := make(map[string]map[domain.ProbeKind]domain.ProbeObservation)
	if len(nodeLogicalIDs) == 0 {
		return result, nil
	}

	for _, id := range nodeLogicalIDs {
		result[id] = make(map[domain.ProbeKind]domain.ProbeObservation)
	}

	const chunkSize = 100
	for i := 0; i < len(nodeLogicalIDs); i += chunkSize {
		end := i + chunkSize
		if end > len(nodeLogicalIDs) {
			end = len(nodeLogicalIDs)
		}
		chunk := nodeLogicalIDs[i:end]

		placeholders := make([]string, len(chunk))
		args := make([]interface{}, 0, len(chunk)+len(kinds))
		for j, id := range chunk {
			placeholders[j] = "?"
			args = append(args, id)
		}

		var kindPlaceholders []string
		if len(kinds) > 0 {
			kindPlaceholders = make([]string, len(kinds))
			for j, k := range kinds {
				kindPlaceholders[j] = "?"
				args = append(args, string(k))
			}
		}

		query := buildLatestByNodesQuery(placeholders, kindPlaceholders)

		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("failed to query latest observations for batch: %w", err)
		}

		items := make([]domain.ProbeObservation, 0)
		for rows.Next() {
			var obs domain.ProbeObservation
			var kindStr, verdictStr, observedStr string

			err := rows.Scan(
				&obs.ID,
				&obs.ProbeRunID,
				&obs.NodeLogicalID,
				&kindStr,
				&verdictStr,
				&obs.EvidenceDigest,
				&observedStr,
				&obs.LatencyMS,
				&obs.RedactedSummary,
				&obs.ConnectionRevision,
				&obs.EvidenceData,
			)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("failed to scan latest probe observation: %w", err)
			}

			obs.Kind = domain.ProbeKind(kindStr)
			obs.Verdict = domain.ProbeVerdict(verdictStr)
			obs.ObservedAt, _ = time.Parse(time.RFC3339, observedStr)
			obs.SyncEvidenceData()

			items = append(items, obs)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("error iterating latest probe observations: %w", err)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := r.attachRiskSources(ctx, items); err != nil {
			return nil, err
		}
		for _, obs := range items {
			nodeObs := result[obs.NodeLogicalID]
			if nodeObs == nil {
				nodeObs = make(map[domain.ProbeKind]domain.ProbeObservation)
				result[obs.NodeLogicalID] = nodeObs
			}
			if _, exists := nodeObs[obs.Kind]; !exists {
				nodeObs[obs.Kind] = obs
			}
		}
	}

	return result, nil
}

func (r *probeObservationRepository) Create(ctx context.Context, obs *domain.ProbeObservation) error {
	obs.SyncEvidenceData()
	const query = `
	INSERT INTO probe_observations (
		id, probe_run_id, node_logical_id, kind, verdict,
		evidence_digest, observed_at, latency_ms, redacted_summary, connection_revision, evidence_data, attempted_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);`

	observedAt := obs.ObservedAt
	if observedAt.IsZero() {
		observedAt = domain.NowUTC()
	}
	attemptedAt := observedAt
	if obs.Attempt != nil && !obs.Attempt.StartedAt.IsZero() {
		attemptedAt = obs.Attempt.StartedAt
	}
	observedStr := observedAt.UTC().Format(time.RFC3339)
	if obs.Kind == domain.ProbeKindBaseline || obs.Kind == domain.ProbeKindIPRisk {
		// Keep the complete sample time on both linked risk projections.
		observedStr = observedAt.UTC().Format(probeTimeLayout)
	}

	_, err := r.db.ExecContext(ctx, query,
		obs.ID,
		obs.ProbeRunID,
		obs.NodeLogicalID,
		string(obs.Kind),
		string(obs.Verdict),
		obs.EvidenceDigest,
		observedStr,
		obs.LatencyMS,
		obs.RedactedSummary,
		obs.ConnectionRevision,
		obs.EvidenceData,
		attemptedAt.UTC().Format(probeTimeLayout),
	)
	if err != nil {
		return fmt.Errorf("failed to insert probe observation: %w", err)
	}
	return nil
}
