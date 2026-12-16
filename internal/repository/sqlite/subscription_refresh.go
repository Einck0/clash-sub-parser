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

// readQuery keeps every constituent of a projection on its caller's snapshot.
type readQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func beginInventoryRead(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin inventory read: %w", err)
	}
	if err := validateAdoptedSnapshots(ctx, tx, nil); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// Reads never repair broken pointers. NULL/NULL is valid; a partial, dangling,
// foreign-subscription or failed-generation reference is not an empty inventory.
func validateAdoptedSnapshots(ctx context.Context, q readQuery, ids []string) error {
	where := ""
	args := make([]any, len(ids))
	if len(ids) > 0 {
		marks := make([]string, len(ids))
		for i, id := range ids {
			marks[i], args[i] = "?", id
		}
		where = " AND a.subscription_id IN (" + strings.Join(marks, ",") + ")"
	}
	query := `WITH candidates AS MATERIALIZED (` + adoptedSnapshotCandidatesSubquery + `),
 adopted AS MATERIALIZED (` + adoptedSnapshotsSubquery + `),
 checked AS (
 SELECT a.subscription_id, CASE
 WHEN (a.fetch_id IS NOT NULL OR a.payload_id IS NOT NULL) AND NOT EXISTS
 (SELECT 1 FROM adopted v WHERE v.subscription_id=a.subscription_id) THEN 'applied_snapshot'
 WHEN c.last_attempt_fetch_id IS NOT NULL AND NOT EXISTS
 (SELECT 1 FROM subscription_fetches f WHERE f.id=c.last_attempt_fetch_id AND f.subscription_id=a.subscription_id) THEN 'last_attempt'
 WHEN EXISTS (SELECT 1 FROM node_sources ns LEFT JOIN subscription_fetches f ON f.id=ns.last_seen_fetch_id
 WHERE ns.subscription_id=a.subscription_id AND (f.id IS NULL OR f.subscription_id!=a.subscription_id)) THEN 'node_source'
 WHEN EXISTS (SELECT 1 FROM subscription_entries e WHERE e.payload_id=a.payload_id AND e.subscription_id!=a.subscription_id) THEN 'payload_entry'
 END AS reference
 FROM candidates a LEFT JOIN subscription_current_state c ON c.subscription_id=a.subscription_id
 ) SELECT a.subscription_id,a.reference FROM checked a WHERE a.reference IS NOT NULL` + where + ` LIMIT 1`
	var subID, reference string
	err := q.QueryRowContext(ctx, query, args...).Scan(&subID, &reference)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("validate adopted subscription references: %w", err)
	}
	de := domain.NewInternalError("subscription_snapshot_inconsistent", "Unable to read subscription snapshot; stored references are inconsistent")
	de.Details = map[string]string{"subscription_id": subID, "reference": reference}
	return de
}

func attachRefreshFacts(ctx context.Context, q readQuery, subs []*domain.Subscription) error {
	if len(subs) == 0 {
		return nil
	}
	args := make([]any, len(subs))
	marks := make([]string, len(subs))
	byID := make(map[string]*domain.Subscription, len(subs))
	for i, s := range subs {
		args[i], marks[i], byID[s.ID] = s.ID, "?", s
		s.LastAttempt, s.AppliedSnapshot = nil, nil
		s.LastRefreshedAt, s.LastRefreshOutcome = nil, nil
	}
	rows, err := q.QueryContext(ctx, `WITH selected AS (
 SELECT s.id,
 CASE WHEN c.subscription_id IS NOT NULL THEN c.last_attempt_fetch_id ELSE
 (SELECT f.id FROM subscription_fetches f WHERE f.subscription_id=s.id
 AND f.finished_at IS NOT NULL AND trim(f.finished_at)!=''
 ORDER BY julianday(f.started_at) DESC,f.rowid DESC LIMIT 1) END AS attempt_id,
 a.fetch_id AS applied_id
 FROM subscriptions s
 LEFT JOIN subscription_current_state c ON c.subscription_id=s.id
 LEFT JOIN (`+adoptedSnapshotsSubquery+`) a ON a.subscription_id=s.id
 WHERE s.id IN (`+strings.Join(marks, ",")+`)
 ), facts AS (SELECT id,attempt_id AS fetch_id,'attempt' AS role FROM selected
 UNION ALL SELECT id,applied_id,'applied' FROM selected)
 SELECT x.id,x.role,f.id,f.started_at,f.finished_at,f.outcome,f.nodes_parsed,f.nodes_valid,f.source_revision,f.nodes_rejected,f.nodes_filtered,f.nodes_notices,f.nodes_conflicts,f.reason_code,COALESCE(f.http_status,0)
 FROM facts x JOIN subscription_fetches f ON f.id=x.fetch_id AND f.subscription_id=x.id`, args...)
	if err != nil {
		return fmt.Errorf("query subscription refresh facts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var subID, role, started string
		var finished sql.NullString
		var summary domain.SubscriptionFetchSummary
		if err := rows.Scan(&subID, &role, &summary.FetchID, &started, &finished, &summary.Outcome,
			&summary.ParsedCount, &summary.ValidCount, &summary.SourceRevision, &summary.ErrorCount,
			&summary.FilteredCount, &summary.NoticesCount, &summary.ConflictsCount, &summary.ReasonCode, &summary.HTTPStatus); err != nil {
			return err
		}
		summary.ReasonCode, _ = domain.SafeFetchReason(summary.ReasonCode, summary.HTTPStatus)
		summary.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
		summary.FinishedAt = parseItemTime(finished)
		if role == "attempt" {
			byID[subID].LastAttempt = &summary
			byID[subID].LastRefreshedAt = summary.FinishedAt
			outcome := summary.Outcome
			byID[subID].LastRefreshOutcome = &outcome
		} else {
			byID[subID].AppliedSnapshot = &summary
		}
	}
	return rows.Err()
}
