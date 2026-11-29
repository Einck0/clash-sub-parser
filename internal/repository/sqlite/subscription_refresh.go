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
	// Applied data comes only from an explicit current-state pointer, or the
	// revision-matched original snapshot for pre-compaction history. A successful
	// fetch alone is not proof that its payload was adopted.
	var hasState, hasOriginal int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN name='subscription_current_state' THEN 1 END), COUNT(CASE WHEN name='subscription_original_configs' THEN 1 END) FROM sqlite_master WHERE type='table' AND name IN ('subscription_current_state','subscription_original_configs')`).Scan(&hasState, &hasOriginal); err != nil {
		return err
	}
	appliedID, appliedRevision, joins := "NULL", "NULL", ""
	if hasOriginal > 0 {
		appliedID = "o.fetch_id"
		appliedRevision = "o.source_revision"
		joins = " LEFT JOIN subscription_original_configs o ON o.subscription_id=s.id AND o.source_revision=s.revision"
	}
	if hasState > 0 {
		appliedID = "CASE WHEN c.subscription_id IS NOT NULL THEN c.applied_fetch_id ELSE " + appliedID + " END"
		appliedRevision = "CASE WHEN c.subscription_id IS NOT NULL THEN c.source_revision ELSE " + appliedRevision + " END"
		joins += " LEFT JOIN subscription_current_state c ON c.subscription_id=s.id"
	}
	var hasRejected int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('subscription_fetches') WHERE name='nodes_rejected'`).Scan(&hasRejected); err != nil {
		return err
	}
	errorExpr, revisionExpr := "NULL", "x.source_revision"
	if hasRejected > 0 {
		errorExpr = "f.nodes_rejected"
		revisionExpr = "COALESCE(f.source_revision,x.source_revision)"
	}
	rows, err := r.db.QueryContext(ctx, `WITH selected AS (
 SELECT s.id,
 (SELECT f.id FROM subscription_fetches f WHERE f.subscription_id=s.id ORDER BY julianday(f.started_at) DESC,f.rowid DESC LIMIT 1) AS attempt_id,
 `+appliedID+` AS applied_id, `+appliedRevision+` AS applied_revision
 FROM subscriptions s `+joins+`
 WHERE s.id IN (`+strings.Join(marks, ",")+`)
 ), facts AS (SELECT id,attempt_id AS fetch_id,'attempt' AS role,CASE WHEN attempt_id=applied_id THEN applied_revision END AS source_revision FROM selected
 UNION ALL SELECT id,applied_id,'applied',applied_revision FROM selected)
 SELECT x.id,x.role,f.id,f.started_at,f.finished_at,f.outcome,f.nodes_parsed,f.nodes_valid,`+revisionExpr+`,`+errorExpr+`
 FROM facts x JOIN subscription_fetches f ON f.id=x.fetch_id AND f.subscription_id=x.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var subID, role, started string
		var finished sql.NullString
		var summary domain.SubscriptionFetchSummary
		if err := rows.Scan(&subID, &role, &summary.FetchID, &started, &finished, &summary.Outcome, &summary.ParsedCount, &summary.ValidCount, &summary.SourceRevision, &summary.ErrorCount); err != nil {
			return err
		}
		summary.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
		summary.FinishedAt = parseItemTime(finished)
		if summary.ErrorCount != nil {
			filtered := max(0, summary.ParsedCount-summary.ValidCount-*summary.ErrorCount)
			summary.FilteredCount = &filtered
		}
		if role == "attempt" {
			byID[subID].LastAttempt = &summary
		} else {
			byID[subID].AppliedSnapshot = &summary
		}
	}
	return rows.Err()
}
