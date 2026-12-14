package sqlite

import (
	"clash-sub-parser/internal/domain"
	"context"
	"database/sql"
	"strings"
	"time"
)

func (r *subscriptionRepository) attachRefreshFacts(ctx context.Context, subs []*domain.Subscription) error {
	if len(subs) == 0 {
		return nil
	}
	args := make([]any, len(subs))
	marks := make([]string, len(subs))
	byID := make(map[string]*domain.Subscription, len(subs))
	for i, s := range subs {
		args[i] = s.ID
		marks[i] = "?"
		byID[s.ID] = s
	}
	// State pointers are authoritative when present, including an explicit NULL.
	// A matching original snapshot supplies adoption history only when no state row exists.
	rows, err := r.db.QueryContext(ctx, `WITH selected AS (
 SELECT s.id,
 (SELECT f.id FROM subscription_fetches f WHERE f.subscription_id=s.id ORDER BY julianday(f.started_at) DESC,f.rowid DESC LIMIT 1) AS attempt_id,
 CASE WHEN c.subscription_id IS NOT NULL THEN c.applied_fetch_id ELSE o.fetch_id END AS applied_id,
 CASE WHEN c.subscription_id IS NOT NULL THEN c.source_revision ELSE o.source_revision END AS applied_revision
 FROM subscriptions s
 LEFT JOIN subscription_original_configs o ON o.subscription_id=s.id AND o.source_revision=s.revision
 LEFT JOIN subscription_current_state c ON c.subscription_id=s.id
 WHERE s.id IN (`+strings.Join(marks, ",")+`)
 ), facts AS (SELECT id,attempt_id AS fetch_id,'attempt' AS role,CASE WHEN attempt_id=applied_id THEN applied_revision END AS source_revision FROM selected
 UNION ALL SELECT id,applied_id,'applied',applied_revision FROM selected)
 SELECT x.id,x.role,f.id,f.started_at,f.finished_at,f.outcome,f.nodes_parsed,f.nodes_valid,COALESCE(f.source_revision,x.source_revision),f.nodes_rejected,f.nodes_filtered,f.nodes_notices,f.nodes_conflicts,f.reason_code,COALESCE(f.http_status,0)
 FROM facts x JOIN subscription_fetches f ON f.id=x.fetch_id AND f.subscription_id=x.id`, args...)
	if err != nil {
		return err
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
		summary.ReasonCode, summary.HTTPStatus = domain.SafeFetchReason(summary.ReasonCode, summary.HTTPStatus)
		summary.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
		summary.FinishedAt = parseItemTime(finished)
		if role == "attempt" {
			byID[subID].LastAttempt = &summary
		} else {
			byID[subID].AppliedSnapshot = &summary
		}
	}
	return rows.Err()
}
