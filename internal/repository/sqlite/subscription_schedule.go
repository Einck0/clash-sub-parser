package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

// ListRefreshSchedules is the one-second scan path. A failed completion also
// starts the retry interval; an unfinished attempt does not supersede it.
func (r *subscriptionRepository) ListRefreshSchedules(ctx context.Context, limit, offset int) ([]domain.Subscription, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT s.id, s.created_at, s.refresh_interval_seconds,
		COALESCE(json_extract(NULLIF(trim(s.config_json), ''), '$.cron_schedule'), ''),
		(SELECT f.finished_at FROM subscription_fetches f
		 WHERE f.subscription_id = s.id AND f.finished_at IS NOT NULL AND trim(f.finished_at) != ''
		 ORDER BY julianday(f.started_at) DESC, f.rowid DESC LIMIT 1)
		FROM subscriptions s WHERE s.enabled = 1 AND s.source_kind = 'remote'
		ORDER BY s.created_at DESC, s.id ASC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("read refresh schedules: %w", err)
	}
	defer rows.Close()
	var items []domain.Subscription
	for rows.Next() {
		sub := domain.Subscription{Enabled: true}
		var created string
		var finished sql.NullString
		if err := rows.Scan(&sub.ID, &created, &sub.RefreshPolicy.IntervalSeconds, &sub.Config.CronSchedule, &finished); err != nil {
			return nil, fmt.Errorf("scan refresh schedule: %w", err)
		}
		sub.CreatedAt, err = time.Parse(time.RFC3339, created)
		if err != nil {
			return nil, fmt.Errorf("invalid subscription creation time: %w", err)
		}
		if finished.Valid {
			at, err := time.Parse(time.RFC3339, strings.TrimSpace(finished.String))
			if err != nil {
				return nil, fmt.Errorf("invalid subscription completion time: %w", err)
			}
			sub.LastRefreshedAt = &at
		}
		items = append(items, sub)
	}
	return items, rows.Err()
}
