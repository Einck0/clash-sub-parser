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
	WHERE actor_scope = ? AND idempotency_key = ?
	UNION ALL
	SELECT id, idempotency_key, actor_scope, config_revision, state, deadline_at, created_at, updated_at, request_fingerprint, failure_reason
	FROM probe_run_receipts
	WHERE actor_scope = ? AND idempotency_key = ?;`

	var run domain.ProbeRun
	var stateStr, deadlineStr, createdStr, updatedStr string

	err := r.db.QueryRowContext(ctx, query, actorScope, key, actorScope, key).Scan(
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
	SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?
	WHERE NOT EXISTS (SELECT 1 FROM probe_run_receipts WHERE actor_scope=? AND idempotency_key=?)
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
		run.ActorScope,
		run.IdempotencyKey,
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
	_, _, err := r.updateOutcome(ctx, id, state, reason, false)
	return err
}

func (r *probeRunRepository) UpdateOutcomeWithCompletion(ctx context.Context, id string, state domain.ProbeRunState, reason string) (*domain.ProbeCompletion, error, error) {
	return r.updateOutcome(ctx, id, state, reason, true)
}

func (r *probeRunRepository) updateOutcome(ctx context.Context, id string, state domain.ProbeRunState, reason string, capture bool) (*domain.ProbeCompletion, error, error) {
	if !state.IsValid() {
		return nil, nil, domain.NewValidationError("invalid_probe_state", "invalid probe run state")
	}
	// Terminal facts are immutable even when cancellation races a runner's
	// stale in-memory state. A running run also cannot be requeued.
	const query = `
	UPDATE probe_runs SET state = ?, updated_at = ?, failure_reason = ?
	WHERE id = ? AND state IN ('queued', 'running')
	  AND NOT (state = 'running' AND ? = 'queued');`

	var completion *domain.ProbeCompletion
	var captureErr error
	err := WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		updatedStr := domain.NowUTC().Format(time.RFC3339)
		res, err := tx.ExecContext(ctx, query, string(state), updatedStr, reason, id, string(state))
		if err != nil {
			return fmt.Errorf("failed to update probe run state: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			var current domain.ProbeRunState
			err := tx.QueryRowContext(ctx, `SELECT state FROM probe_runs WHERE id=?
 UNION ALL SELECT state FROM probe_run_receipts WHERE id=?`, id, id).Scan(&current)
			if errors.Is(err, sql.ErrNoRows) {
				return domain.NewNotFoundError("probe_run_not_found", "probe run not found")
			}
			if err != nil {
				return err
			}
			if current != state {
				return domain.NewConflictError("invalid_state_transition", fmt.Sprintf("cannot transition probe run %s from %s to %s", id, current, state))
			}
		}
		if state.IsTerminal() {
			if capture {
				completion, captureErr = captureProbeCompletion(ctx, tx, id)
			}
			// Readers never observe a committed terminal count above the cap.
			// A cleanup error rolls back the lifecycle and retention together.
			return pruneProbeHistoryTx(ctx, tx, domain.DefaultProbeHistoryLimit, domain.NowUTC())
		}
		return nil
	})
	if err != nil {
		return nil, captureErr, err
	}
	return completion, captureErr, nil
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
	query := "SELECT id, idempotency_key, actor_scope, config_revision, state, deadline_at, created_at, updated_at, request_fingerprint, failure_reason FROM probe_runs" + where + " ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?;"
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
		keep = domain.DefaultProbeHistoryLimit
	}
	return r.pruneHistory(ctx, keep, domain.NowUTC())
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

func usableSpeedSampleSQL(alias string) string {
	prefix := alias + "."
	return prefix + `kind='speed' AND ` + prefix + `verdict IN ('available','stale')
		AND csp_saved_speed_kib_s(CAST(` + prefix + `evidence_data AS BLOB)) IS NOT NULL`
}

func buildLatestUsableSpeedsQuery(nodePlaceholders []string) string {
	return fmt.Sprintf(`
	WITH ranked_speeds AS (
		SELECT po.id,po.probe_run_id,po.node_logical_id,po.kind,po.verdict,
		       po.evidence_digest,po.observed_at,po.latency_ms,po.redacted_summary,
		       po.connection_revision,po.evidence_data,
		       ROW_NUMBER() OVER (PARTITION BY po.node_logical_id ORDER BY %s) AS rn
		FROM probe_observations po
		WHERE po.node_logical_id IN (%s) AND %s
	)
	SELECT id,probe_run_id,node_logical_id,kind,verdict,evidence_digest,observed_at,
	       latency_ms,redacted_summary,connection_revision,evidence_data
	FROM ranked_speeds WHERE rn=1;`, probeObservationOrderSQL("po"), strings.Join(nodePlaceholders, ", "), usableSpeedSampleSQL("po"))
}

func (r *probeObservationRepository) ListLatestUsableSpeedSamplesByNodes(ctx context.Context, nodeLogicalIDs []string) (map[string]domain.ProbeObservation, error) {
	result := make(map[string]domain.ProbeObservation)
	const chunkSize = 100
	for start := 0; start < len(nodeLogicalIDs); start += chunkSize {
		end := min(start+chunkSize, len(nodeLogicalIDs))
		chunk := nodeLogicalIDs[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, id := range chunk {
			placeholders[i], args[i] = "?", id
		}
		rows, err := r.db.QueryContext(ctx, buildLatestUsableSpeedsQuery(placeholders), args...)
		if err != nil {
			return nil, fmt.Errorf("failed to query latest usable speed samples: %w", err)
		}
		items := make([]domain.ProbeObservation, 0)
		for rows.Next() {
			var obs domain.ProbeObservation
			var kindStr, verdictStr, observedStr string
			if err := rows.Scan(&obs.ID, &obs.ProbeRunID, &obs.NodeLogicalID, &kindStr, &verdictStr,
				&obs.EvidenceDigest, &observedStr, &obs.LatencyMS, &obs.RedactedSummary,
				&obs.ConnectionRevision, &obs.EvidenceData); err != nil {
				rows.Close()
				return nil, fmt.Errorf("failed to scan latest usable speed sample: %w", err)
			}
			obs.Kind, obs.Verdict = domain.ProbeKind(kindStr), domain.ProbeVerdict(verdictStr)
			obs.ObservedAt, _ = time.Parse(time.RFC3339, observedStr)
			obs.SyncEvidenceData()
			items = append(items, obs)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("failed to read latest usable speed samples: %w", err)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		for _, obs := range items {
			result[obs.NodeLogicalID] = obs
		}
	}
	return result, nil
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
