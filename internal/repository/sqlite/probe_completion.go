package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"clash-sub-parser/internal/domain"
)

func captureProbeCompletion(ctx context.Context, tx *sql.Tx, id string) (*domain.ProbeCompletion, error) {
	unavailable := func() error { return fmt.Errorf("probe completion unavailable for accepted run") }
	var result domain.ProbeCompletion
	run := &result.Run
	var created, updated, deadline, kinds string
	err := tx.QueryRowContext(ctx, `SELECT r.id,r.idempotency_key,r.actor_scope,r.config_revision,r.state,
 r.deadline_at,r.created_at,r.updated_at,r.request_fingerprint,r.failure_reason,p.source,p.kinds,p.target_node_count
 FROM probe_runs r JOIN probe_run_plans p ON p.run_id=r.id WHERE r.id=?`, id).Scan(
		&run.ID, &run.IdempotencyKey, &run.ActorScope, &run.ConfigRevision, &run.State, &deadline, &created, &updated, &run.RequestFingerprint, &run.FailureReason, &run.Source, &kinds, &run.TargetNodeCount)
	if err != nil {
		return nil, unavailable()
	}
	if !run.IsTerminal() || json.Unmarshal([]byte(kinds), &run.Kinds) != nil || len(run.Kinds) == 0 || run.TargetNodeCount < 1 || run.TargetNodeCount > domain.MaxProbePlanItems/len(run.Kinds) {
		return nil, unavailable()
	}
	run.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	run.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	run.DeadlineAt, _ = time.Parse(time.RFC3339Nano, deadline)
	run.ProgressAvailable = true
	rows, err := tx.QueryContext(ctx, `SELECT id,run_id,node_logical_id,kind,connection_revision,state,reason,
 created_at,updated_at,queued_at,started_at,finished_at,observation_id,verdict,result_error
 FROM probe_run_items WHERE run_id=? ORDER BY id LIMIT ?`, id, domain.MaxProbePlanItems+1)
	if err != nil {
		return nil, unavailable()
	}
	for rows.Next() {
		var item domain.ProbeItem
		var queued, started, finished sql.NullString
		if err := rows.Scan(&item.ID, &item.RunID, &item.NodeLogicalID, &item.Kind, &item.ConnectionRevision, &item.State, &item.Reason, &created, &updated, &queued, &started, &finished, &item.ObservationID, &item.Verdict, &item.ResultError); err != nil {
			rows.Close()
			return nil, unavailable()
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		item.QueuedAt, item.StartedAt, item.FinishedAt = parseItemTime(queued), parseItemTime(started), parseItemTime(finished)
		result.Items = append(result.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(result.Items) != run.TargetNodeCount*len(run.Kinds) {
		return nil, unavailable()
	}
	// Nonexecuted baseline evidence intentionally has no item observation FK;
	// capture every observation of this run as well as the ledger identities.
	rows, err = tx.QueryContext(ctx, `SELECT id,probe_run_id,node_logical_id,kind,verdict,evidence_digest,observed_at,
 latency_ms,redacted_summary,connection_revision,evidence_data FROM probe_observations WHERE probe_run_id=?
 ORDER BY id LIMIT ?`, id, domain.MaxProbePlanItems+1)
	if err != nil {
		return nil, unavailable()
	}
	for rows.Next() {
		var obs domain.ProbeObservation
		var observed string
		if err := rows.Scan(&obs.ID, &obs.ProbeRunID, &obs.NodeLogicalID, &obs.Kind, &obs.Verdict, &obs.EvidenceDigest, &observed, &obs.LatencyMS, &obs.RedactedSummary, &obs.ConnectionRevision, &obs.EvidenceData); err != nil {
			rows.Close()
			return nil, unavailable()
		}
		obs.ObservedAt, _ = time.Parse(time.RFC3339Nano, observed)
		result.Observations = append(result.Observations, obs)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(result.Observations) > domain.MaxProbePlanItems {
		return nil, unavailable()
	}
	if err := attachProbeRiskSources(ctx, tx, result.Observations); err != nil {
		return nil, unavailable()
	}
	// Evidence decoding and report assembly occur after commit, outside the
	// writer. This bounded copy has no consumer callbacks or external effects.
	return &result, nil
}
