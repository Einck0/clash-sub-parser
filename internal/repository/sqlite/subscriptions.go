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

type subscriptionRepository struct {
	db *sql.DB
}

// SubscriptionStore also provides the lightweight scheduler projection. Management
// reads through domain.SubscriptionRepository retain the full presentation data.
type SubscriptionStore interface {
	domain.SubscriptionRepository
	ListRefreshSchedules(ctx context.Context, limit, offset int) ([]domain.Subscription, error)
}

func NewSubscriptionRepository(db *sql.DB) SubscriptionStore {
	return &subscriptionRepository{db: db}
}

func (r *subscriptionRepository) GetByID(ctx context.Context, id string) (*domain.Subscription, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin subscription read: %w", err)
	}
	defer tx.Rollback()
	const query = `
	SELECT id, name, source_url_secret_ref, source_kind, enabled, prefix,
	       refresh_interval_seconds, refresh_user_agent_policy, refresh_fetch_route,
	       refresh_timeout_seconds, refresh_max_response_bytes,
	       config_json, revision, is_primary, userinfo, created_at, updated_at
	FROM subscriptions
	WHERE id = ?;`

	var sub domain.Subscription
	var enabledInt, isPrimaryInt int
	var configJSON sql.NullString
	var createdAtStr, updatedAtStr string

	err = tx.QueryRowContext(ctx, query, id).Scan(
		&sub.ID,
		&sub.Name,
		&sub.SourceURLSecretRef,
		&sub.SourceKind,
		&enabledInt,
		&sub.Prefix,
		&sub.RefreshPolicy.IntervalSeconds,
		&sub.RefreshPolicy.UserAgentPolicy,
		&sub.RefreshPolicy.FetchRoute,
		&sub.RefreshPolicy.TimeoutSeconds,
		&sub.RefreshPolicy.MaxResponseBytes,
		&configJSON,
		&sub.Revision,
		&isPrimaryInt,
		&sub.UserInfo,
		&createdAtStr,
		&updatedAtStr,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.NewNotFoundError("subscription_not_found", "subscription not found")
		}
		return nil, fmt.Errorf("failed to query subscription %s: %w", id, err)
	}

	sub.Enabled = enabledInt == 1
	sub.IsPrimary = isPrimaryInt == 1
	if configJSON.Valid && strings.TrimSpace(configJSON.String) != "" {
		_ = json.Unmarshal([]byte(configJSON.String), &sub.Config)
	}
	normalizeSubscriptionConfig(&sub.Config)
	sub.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
	sub.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAtStr)

	if err := attachSubscriptionMetadata(ctx, tx, []*domain.Subscription{&sub}); err != nil {
		return nil, err
	}

	return &sub, nil
}

func (r *subscriptionRepository) List(ctx context.Context, filter domain.SubscriptionFilter) ([]domain.Subscription, int, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, fmt.Errorf("begin subscription list read: %w", err)
	}
	defer tx.Rollback()
	return listSubscriptionsInSnapshot(ctx, tx, filter)
}

func listSubscriptionsInSnapshot(ctx context.Context, tx readQuery, filter domain.SubscriptionFilter) ([]domain.Subscription, int, error) {
	whereClauses := make([]string, 0)
	args := make([]interface{}, 0)

	if filter.EnabledOnly {
		whereClauses = append(whereClauses, "enabled = 1")
	}
	if filter.SearchText != "" {
		whereClauses = append(whereClauses, "name LIKE ?")
		args = append(args, "%"+filter.SearchText+"%")
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM subscriptions %s;", whereSQL)
	var total int
	if err := tx.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count subscriptions: %w", err)
	}

	pageSize := filter.Pagination.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}

	page := filter.Pagination.Page
	if page <= 0 {
		page = 1
	}
	offset := (page - 1) * pageSize

	selectQuery := fmt.Sprintf(`
	SELECT id, name, source_url_secret_ref, source_kind, enabled, prefix,
	       refresh_interval_seconds, refresh_user_agent_policy, refresh_fetch_route,
	       refresh_timeout_seconds, refresh_max_response_bytes,
	       config_json, revision, is_primary, userinfo, created_at, updated_at
	FROM subscriptions
	%s
	ORDER BY created_at DESC, id ASC
	LIMIT ? OFFSET ?;`, whereSQL)

	queryArgs := append(args, pageSize, offset)
	rows, err := tx.QueryContext(ctx, selectQuery, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list subscriptions: %w", err)
	}
	defer rows.Close()

	items := make([]domain.Subscription, 0)
	for rows.Next() {
		var sub domain.Subscription
		var enabledInt, isPrimaryInt int
		var configJSON sql.NullString
		var createdAtStr, updatedAtStr string

		err := rows.Scan(
			&sub.ID,
			&sub.Name,
			&sub.SourceURLSecretRef,
			&sub.SourceKind,
			&enabledInt,
			&sub.Prefix,
			&sub.RefreshPolicy.IntervalSeconds,
			&sub.RefreshPolicy.UserAgentPolicy,
			&sub.RefreshPolicy.FetchRoute,
			&sub.RefreshPolicy.TimeoutSeconds,
			&sub.RefreshPolicy.MaxResponseBytes,
			&configJSON,
			&sub.Revision,
			&isPrimaryInt,
			&sub.UserInfo,
			&createdAtStr,
			&updatedAtStr,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan subscription: %w", err)
		}

		sub.Enabled = enabledInt == 1
		sub.IsPrimary = isPrimaryInt == 1
		if configJSON.Valid && strings.TrimSpace(configJSON.String) != "" {
			_ = json.Unmarshal([]byte(configJSON.String), &sub.Config)
		}
		normalizeSubscriptionConfig(&sub.Config)
		sub.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
		sub.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAtStr)

		items = append(items, sub)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating subscriptions: %w", err)
	}

	if err := rows.Close(); err != nil {
		return nil, 0, fmt.Errorf("close subscription rows: %w", err)
	}
	if len(items) > 0 {
		subPtrs := make([]*domain.Subscription, len(items))
		for i := range items {
			subPtrs[i] = &items[i]
		}
		if err := attachSubscriptionMetadata(ctx, tx, subPtrs); err != nil {
			return nil, 0, err
		}
	}

	return items, total, nil
}

func normalizeSubscriptionConfig(cfg *domain.SubscriptionConfig) {
	if cfg.ProbePolicy == nil || cfg.ProbePolicy.Mode == "" {
		cfg.ProbePolicy = &domain.SubscriptionProbePolicy{
			Mode: domain.ProbePolicyModeInherit,
		}
	} else if cfg.ProbePolicy.Mode != domain.ProbePolicyModeCustom {
		cfg.ProbePolicy.IntervalSeconds = nil
	}
}

func attachSubscriptionMetadata(ctx context.Context, q readQuery, subs []*domain.Subscription) error {
	if len(subs) == 0 {
		return nil
	}
	ids := make([]string, len(subs))
	for i, sub := range subs {
		ids[i] = sub.ID
	}
	if err := validateAdoptedSnapshots(ctx, q, ids); err != nil {
		return err
	}
	if err := attachRefreshFacts(ctx, q, subs); err != nil {
		return err
	}
	return attachSubscriptionNodeCounts(ctx, q, subs)
}

func attachSubscriptionNodeCounts(ctx context.Context, q readQuery, subs []*domain.Subscription) error {
	if len(subs) == 0 {
		return nil
	}

	subMap := make(map[string]*domain.Subscription, len(subs))
	placeholders := make([]string, len(subs))
	args := make([]interface{}, len(subs))
	for i, s := range subs {
		s.CountsScope = "enabled_subscriptions"
		s.NodeCount = 0
		s.SourceNodeCount = 0
		subMap[s.ID] = s
		placeholders[i] = "?"
		args[i] = s.ID
	}

	// Enabled counts use the live notice projection. Disabled subscriptions
	// retain source counts, but can never contribute to enabled inventory.
	noticeExclusion := fmt.Sprintf(`AND CASE WHEN s.enabled = 1
		THEN ns.node_logical_id NOT IN (%s)
		ELSE ns.node_logical_id NOT IN (%s)
	END`, enabledNoticeExclusionSubquery, confirmedNoticeExclusionSubquery)

	query := fmt.Sprintf(`
	SELECT s.id,
	       COUNT(CASE WHEN ns.node_logical_id IS NOT NULL %s THEN 1 END) AS source_node_count
	FROM subscriptions s
	LEFT JOIN (%s) a ON a.subscription_id = s.id
	LEFT JOIN node_sources ns ON ns.subscription_id = s.id AND ns.last_seen_fetch_id = a.fetch_id
	WHERE s.id IN (%s)
	GROUP BY s.id;`, noticeExclusion, adoptedSnapshotsSubquery, strings.Join(placeholders, ", "))

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to query subscription node counts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var subID string
		var sourceNodeCount int
		if err := rows.Scan(&subID, &sourceNodeCount); err != nil {
			return fmt.Errorf("failed to scan subscription node counts: %w", err)
		}
		sub, ok := subMap[subID]
		if !ok {
			continue
		}
		sub.SourceNodeCount = sourceNodeCount
		if sub.Enabled {
			sub.NodeCount = sourceNodeCount
		} else {
			sub.NodeCount = 0
		}
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating subscription node counts: %w", err)
	}

	return nil
}

func (r *subscriptionRepository) GetPrimary(ctx context.Context) (*domain.Subscription, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin primary subscription read: %w", err)
	}
	defer tx.Rollback()
	const query = `
	SELECT id, name, source_url_secret_ref, source_kind, enabled, prefix,
	       refresh_interval_seconds, refresh_user_agent_policy, refresh_fetch_route,
	       refresh_timeout_seconds, refresh_max_response_bytes,
	       config_json, revision, is_primary, userinfo, created_at, updated_at
	FROM subscriptions
	WHERE is_primary = 1 AND enabled = 1
	LIMIT 1;`

	var sub domain.Subscription
	var enabledInt, isPrimaryInt int
	var configJSON sql.NullString
	var createdAtStr, updatedAtStr string

	err = tx.QueryRowContext(ctx, query).Scan(
		&sub.ID,
		&sub.Name,
		&sub.SourceURLSecretRef,
		&sub.SourceKind,
		&enabledInt,
		&sub.Prefix,
		&sub.RefreshPolicy.IntervalSeconds,
		&sub.RefreshPolicy.UserAgentPolicy,
		&sub.RefreshPolicy.FetchRoute,
		&sub.RefreshPolicy.TimeoutSeconds,
		&sub.RefreshPolicy.MaxResponseBytes,
		&configJSON,
		&sub.Revision,
		&isPrimaryInt,
		&sub.UserInfo,
		&createdAtStr,
		&updatedAtStr,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to query primary subscription: %w", err)
	}

	sub.Enabled = enabledInt == 1
	sub.IsPrimary = isPrimaryInt == 1
	if configJSON.Valid && strings.TrimSpace(configJSON.String) != "" {
		_ = json.Unmarshal([]byte(configJSON.String), &sub.Config)
	}
	normalizeSubscriptionConfig(&sub.Config)
	sub.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
	sub.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAtStr)

	if err := attachSubscriptionMetadata(ctx, tx, []*domain.Subscription{&sub}); err != nil {
		return nil, err
	}

	return &sub, nil
}

func (r *subscriptionRepository) Create(ctx context.Context, sub *domain.Subscription) error {
	if sub.SourceKind == domain.SubscriptionSourceManual {
		return domain.NewValidationError("manual_import_required", "Manual subscriptions must be created through atomic import")
	}
	if sub.RefreshPolicy.FetchRoute == "" {
		sub.RefreshPolicy.FetchRoute = domain.FetchRouteInherit
	}
	const query = `
	INSERT INTO subscriptions (
		id, name, source_url_secret_ref, enabled, prefix,
		refresh_interval_seconds, refresh_user_agent_policy, refresh_fetch_route,
		refresh_timeout_seconds, refresh_max_response_bytes,
		config_json, revision, is_primary, userinfo, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);`

	enabledInt := 0
	if sub.Enabled {
		enabledInt = 1
	}
	isPrimaryInt := 0
	if sub.IsPrimary {
		isPrimaryInt = 1
	}

	normalizeSubscriptionConfig(&sub.Config)
	configBytes, _ := json.Marshal(sub.Config)
	configStr := string(configBytes)
	if configStr == "" || configStr == "null" {
		configStr = "{}"
	}

	nowStr := domain.NowUTC().Format(time.RFC3339)
	createdStr := sub.CreatedAt.Format(time.RFC3339)
	if sub.CreatedAt.IsZero() {
		createdStr = nowStr
	}
	updatedStr := sub.UpdatedAt.Format(time.RFC3339)
	if sub.UpdatedAt.IsZero() {
		updatedStr = nowStr
	}

	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		if sub.IsPrimary {
			if _, err := tx.ExecContext(ctx, "UPDATE subscriptions SET is_primary = 0 WHERE is_primary = 1;"); err != nil {
				return fmt.Errorf("failed to clear other primary subscriptions: %w", err)
			}
		}

		_, err := tx.ExecContext(ctx, query,
			sub.ID,
			sub.Name,
			sub.SourceURLSecretRef,
			enabledInt,
			sub.Prefix,
			sub.RefreshPolicy.IntervalSeconds,
			sub.RefreshPolicy.UserAgentPolicy,
			sub.RefreshPolicy.FetchRoute,
			sub.RefreshPolicy.TimeoutSeconds,
			sub.RefreshPolicy.MaxResponseBytes,
			configStr,
			sub.Revision,
			isPrimaryInt,
			sub.UserInfo,
			createdStr,
			updatedStr,
		)
		if err != nil {
			return fmt.Errorf("failed to insert subscription: %w", err)
		}
		return nil
	})
}

func (r *subscriptionRepository) Update(ctx context.Context, sub *domain.Subscription) error {
	const query = `
	UPDATE subscriptions SET
		name = ?,
		source_url_secret_ref = ?,
		enabled = ?,
		prefix = ?,
		refresh_interval_seconds = ?,
		refresh_user_agent_policy = ?,
		refresh_fetch_route = ?,
		refresh_timeout_seconds = ?,
		refresh_max_response_bytes = ?,
		config_json = ?,
		revision = ?,
		is_primary = ?,
		userinfo = ?,
		updated_at = ?
	WHERE id = ?;`

	enabledInt := 0
	if sub.Enabled {
		enabledInt = 1
	}
	isPrimaryInt := 0
	if sub.IsPrimary {
		isPrimaryInt = 1
	}

	normalizeSubscriptionConfig(&sub.Config)
	configBytes, _ := json.Marshal(sub.Config)
	configStr := string(configBytes)
	if configStr == "" || configStr == "null" {
		configStr = "{}"
	}

	updatedStr := domain.NowUTC().Format(time.RFC3339)
	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		var oldPrefix, oldSourceURL string
		var sourceKind domain.SubscriptionSourceKind
		if err := tx.QueryRowContext(ctx, "SELECT prefix, source_url_secret_ref, source_kind FROM subscriptions WHERE id = ?", sub.ID).Scan(&oldPrefix, &oldSourceURL, &sourceKind); err != nil {
			if err == sql.ErrNoRows {
				return domain.NewNotFoundError("subscription_not_found", "subscription not found")
			}
			return err
		}

		if sourceKind == domain.SubscriptionSourceManual && (sub.SourceURLSecretRef != "" || sub.IsPrimary || sub.UserInfo != "" || sub.RefreshPolicy.UserAgentPolicy != "" || sub.Config.CronSchedule != "" || sub.Config.AutoTest) {
			return domain.NewValidationError("manual_source_remote_operation", "Manual subscriptions do not support remote source settings")
		}
		if oldSourceURL != sub.SourceURLSecretRef {
			// A URL edit fences in-flight candidates and invalidates raw download
			// access. Only a later successful reconcile may retire applied facts.
			if _, err := tx.ExecContext(ctx, `UPDATE subscription_current_state SET attempt_sequence=attempt_sequence+1 WHERE subscription_id=?`, sub.ID); err != nil {
				return err
			}
			if _, delErr := tx.ExecContext(ctx, "DELETE FROM subscription_original_configs WHERE subscription_id = ?;", sub.ID); delErr != nil {
				return fmt.Errorf("failed to invalidate subscription original config: %w", delErr)
			}
		}

		if sub.IsPrimary {
			if _, err := tx.ExecContext(ctx, "UPDATE subscriptions SET is_primary = 0 WHERE id != ? AND is_primary = 1;", sub.ID); err != nil {
				return fmt.Errorf("failed to clear other primary subscriptions: %w", err)
			}
		}

		res, err := tx.ExecContext(ctx, query,
			sub.Name,
			sub.SourceURLSecretRef,
			enabledInt,
			sub.Prefix,
			sub.RefreshPolicy.IntervalSeconds,
			sub.RefreshPolicy.UserAgentPolicy,
			sub.RefreshPolicy.FetchRoute,
			sub.RefreshPolicy.TimeoutSeconds,
			sub.RefreshPolicy.MaxResponseBytes,
			configStr,
			sub.Revision,
			isPrimaryInt,
			sub.UserInfo,
			updatedStr,
			sub.ID,
		)
		if err != nil {
			return fmt.Errorf("failed to update subscription: %w", err)
		}

		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return domain.NewNotFoundError("subscription_not_found", "subscription not found")
		}

		if oldPrefix != sub.Prefix {
			ids, err := subscriptionNodeIDs(ctx, tx, sub.ID)
			if err != nil {
				return err
			}
			return RecomputeNodeDisplayNames(ctx, tx, ids, map[string]string{sub.ID: oldPrefix}, updatedStr)
		}
		return nil
	})
}

func (r *subscriptionRepository) Delete(ctx context.Context, id string) error {
	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		// 1. Check if subscription exists and get its name
		var subName, oldPrefix string
		err := tx.QueryRowContext(ctx, "SELECT name, prefix FROM subscriptions WHERE id = ?;", id).Scan(&subName, &oldPrefix)
		if err == sql.ErrNoRows {
			return domain.NewNotFoundError("subscription_not_found", "subscription not found")
		}
		if err != nil {
			return fmt.Errorf("failed to query subscription for deletion: %w", err)
		}

		// Read the affected IDs from the same rows used to create the history
		// snapshots. A failed snapshot must prevent deletion, not skip evidence.
		var ids []string
		now := domain.NowUTC()
		nowStr := now.Format(time.RFC3339)
		{
			type snapRow struct {
				nodeID    string
				fetchID   string
				rev       int64
				startedAt sql.NullString
			}
			rows, qErr := tx.QueryContext(ctx, `
				SELECT ns.node_logical_id, ns.last_seen_fetch_id, COALESCE(n.connection_revision, 1), sf.started_at
				FROM node_sources ns
				JOIN nodes n ON ns.node_logical_id = n.logical_id
				LEFT JOIN subscription_fetches sf ON ns.last_seen_fetch_id = sf.id
				WHERE ns.subscription_id = ?;
			`, id)
			if qErr != nil {
				return fmt.Errorf("read subscription associations: %w", qErr)
			}
			var toSnap []snapRow
			for rows.Next() {
				var s snapRow
				if err := rows.Scan(&s.nodeID, &s.fetchID, &s.rev, &s.startedAt); err != nil {
					rows.Close()
					return err
				}
				toSnap = append(toSnap, s)
				ids = append(ids, s.nodeID)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}

			if len(toSnap) > 0 {
				histStmt, prepErr := tx.PrepareContext(ctx, `
						INSERT INTO node_source_history (
							id, node_logical_id, subscription_id, source_identity, source_label,
							connection_revision, relation_state, cause, first_observed_at,
							last_observed_at, evidence_kind, evidence_key, evidence_json, created_at
						) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
						ON CONFLICT(node_logical_id, evidence_key) DO UPDATE SET
							last_observed_at = excluded.last_observed_at;
					`)
				if prepErr != nil {
					return fmt.Errorf("prepare subscription history: %w", prepErr)
				}
				defer histStmt.Close()
				for _, s := range toSnap {
					histID := domain.MustNewUUIDv7()
					evidenceKey := fmt.Sprintf("subscription_deleted:%s:%s", id, s.nodeID)
					evidenceJSON := fmt.Sprintf(`{"subscription_id":%q,"subscription_name":%q,"action":"subscription_deleted"}`, id, subName)
					var firstObs any = nil
					if s.startedAt.Valid && strings.TrimSpace(s.startedAt.String) != "" {
						firstObs = s.startedAt.String
					}
					if _, execErr := histStmt.ExecContext(ctx,
						histID, s.nodeID, id, "sub:"+id, subName,
						s.rev, string(domain.RelationStateVerified), string(domain.CauseSubscriptionDeleted),
						firstObs, nowStr, "subscription_delete_snapshot", evidenceKey,
						evidenceJSON, nowStr,
					); execErr != nil {
						return fmt.Errorf("failed to insert history snapshot on subscription delete (node=%s): %w", s.nodeID, execErr)
					}
				}
			}
		}

		const deactivateOrphansSQL = `
		UPDATE nodes
		SET active = 0, updated_at = ?
		WHERE active = 1
		  AND logical_id IN (SELECT node_logical_id FROM node_sources WHERE subscription_id = ?)
		  AND NOT EXISTS (SELECT 1 FROM node_source_history h WHERE h.node_logical_id = nodes.logical_id AND h.cause = 'manual_confirmed')
		  AND NOT EXISTS (
		      SELECT 1 FROM node_sources WHERE node_sources.node_logical_id = nodes.logical_id AND node_sources.subscription_id != ?
		  );`

		if _, err := tx.ExecContext(ctx, deactivateOrphansSQL, nowStr, id, id); err != nil {
			return fmt.Errorf("failed to deactivate orphan nodes after subscription delete: %w", err)
		}

		// Preserve lightweight provenance before cascading entries and payloads.
		if err := PreserveSubscriptionGenerationTx(ctx, tx, id); err != nil {
			return err
		}
		// Release RESTRICT references before the subscription cascades fetches.
		if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_current_state WHERE subscription_id=?`, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM subscriptions WHERE id = ?;", id)
		if err != nil {
			return fmt.Errorf("failed to delete subscription: %w", err)
		}

		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return domain.NewNotFoundError("subscription_not_found", "subscription not found")
		}

		if _, err := tx.ExecContext(ctx, "DELETE FROM node_sources WHERE subscription_id = ?;", id); err != nil {
			return fmt.Errorf("failed to delete subscription node sources: %w", err)
		}

		return RecomputeNodeDisplayNames(ctx, tx, ids, map[string]string{id: oldPrefix}, nowStr)
	})
}

// SubscriptionFetchRepository implementation

type subscriptionFetchRepository struct {
	db *sql.DB
}

// NewSubscriptionFetchRepository constructs a SQLite implementation of domain.SubscriptionFetchRepository.
func NewSubscriptionFetchRepository(db *sql.DB) domain.SubscriptionFetchRepository {
	return &subscriptionFetchRepository{db: db}
}

func (r *subscriptionFetchRepository) GetByID(ctx context.Context, id string) (*domain.SubscriptionFetch, error) {
	const query = `
	SELECT id, subscription_id, started_at, finished_at, outcome,
	       content_digest, redacted_error, nodes_parsed, nodes_valid,
	       nodes_rejected, nodes_filtered, nodes_notices, nodes_conflicts, source_revision, reason_code, COALESCE(http_status,0)
	FROM subscription_fetches
	WHERE id = ?;`

	var fetch domain.SubscriptionFetch
	var startedAtStr string
	var finishedAtStr sql.NullString

	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&fetch.ID,
		&fetch.SubscriptionID,
		&startedAtStr,
		&finishedAtStr,
		&fetch.Outcome,
		&fetch.ContentDigest,
		&fetch.RedactedError,
		&fetch.NodesParsed,
		&fetch.NodesValid,
		&fetch.NodesRejected,
		&fetch.NodesFiltered,
		&fetch.NodesNotices,
		&fetch.NodesConflicts,
		&fetch.SourceRevision,
		&fetch.ReasonCode,
		&fetch.HTTPStatus,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.NewNotFoundError("fetch_not_found", fmt.Sprintf("subscription fetch %s not found", id))
		}
		return nil, fmt.Errorf("failed to query subscription fetch %s: %w", id, err)
	}

	fetch.ReasonCode, _ = domain.SafeFetchReason(fetch.ReasonCode, fetch.HTTPStatus)
	fetch.StartedAt, _ = time.Parse(time.RFC3339Nano, startedAtStr)
	if finishedAtStr.Valid && finishedAtStr.String != "" {
		finTime, err := time.Parse(time.RFC3339Nano, finishedAtStr.String)
		if err == nil {
			fetch.FinishedAt = &finTime
		}
	}

	return &fetch, nil
}

func (r *subscriptionFetchRepository) ListBySubscription(ctx context.Context, subID string, limit int) ([]domain.SubscriptionFetch, error) {
	if limit <= 0 {
		limit = 20
	}

	const query = `
	SELECT id, subscription_id, started_at, finished_at, outcome,
	       content_digest, redacted_error, nodes_parsed, nodes_valid,
	       nodes_rejected, nodes_filtered, nodes_notices, nodes_conflicts, source_revision, reason_code, COALESCE(http_status,0)
	FROM subscription_fetches
	WHERE subscription_id = ?
	ORDER BY julianday(started_at) DESC, rowid DESC
	LIMIT ?;`

	rows, err := r.db.QueryContext(ctx, query, subID, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list fetches for subscription %s: %w", subID, err)
	}
	defer rows.Close()

	items := make([]domain.SubscriptionFetch, 0)
	for rows.Next() {
		var fetch domain.SubscriptionFetch
		var startedAtStr string
		var finishedAtStr sql.NullString

		err := rows.Scan(
			&fetch.ID,
			&fetch.SubscriptionID,
			&startedAtStr,
			&finishedAtStr,
			&fetch.Outcome,
			&fetch.ContentDigest,
			&fetch.RedactedError,
			&fetch.NodesParsed,
			&fetch.NodesValid,
			&fetch.NodesRejected,
			&fetch.NodesFiltered,
			&fetch.NodesNotices,
			&fetch.NodesConflicts,
			&fetch.SourceRevision,
			&fetch.ReasonCode,
			&fetch.HTTPStatus,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan subscription fetch: %w", err)
		}

		fetch.ReasonCode, _ = domain.SafeFetchReason(fetch.ReasonCode, fetch.HTTPStatus)
		fetch.StartedAt, _ = time.Parse(time.RFC3339Nano, startedAtStr)
		if finishedAtStr.Valid && finishedAtStr.String != "" {
			finTime, err := time.Parse(time.RFC3339Nano, finishedAtStr.String)
			if err == nil {
				fetch.FinishedAt = &finTime
			}
		}

		items = append(items, fetch)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating subscription fetches: %w", err)
	}

	return items, nil
}

func (r *subscriptionFetchRepository) Create(ctx context.Context, fetch *domain.SubscriptionFetch) error {
	const query = `
	INSERT INTO subscription_fetches (
		id, subscription_id, started_at, finished_at, outcome,
		content_digest, redacted_error, nodes_parsed, nodes_valid,
		nodes_rejected, nodes_filtered, nodes_notices, nodes_conflicts, source_revision, reason_code, http_status
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);`

	startedStr := fetch.StartedAt.Format(time.RFC3339Nano)
	if fetch.StartedAt.IsZero() {
		startedStr = domain.NowUTC().Format(time.RFC3339Nano)
	}

	var finishedStr sql.NullString
	if fetch.FinishedAt != nil && !fetch.FinishedAt.IsZero() {
		finishedStr = sql.NullString{String: fetch.FinishedAt.Format(time.RFC3339Nano), Valid: true}
	}
	reason, _ := domain.SafeFetchReason(fetch.ReasonCode, fetch.HTTPStatus)
	var httpStatus any
	if fetch.HTTPStatus >= 100 && fetch.HTTPStatus <= 599 {
		httpStatus = fetch.HTTPStatus
	}

	_, err := r.db.ExecContext(ctx, query,
		fetch.ID,
		fetch.SubscriptionID,
		startedStr,
		finishedStr,
		string(fetch.Outcome),
		fetch.ContentDigest,
		fetch.RedactedError,
		fetch.NodesParsed,
		fetch.NodesValid,
		fetch.NodesRejected,
		fetch.NodesFiltered,
		fetch.NodesNotices,
		fetch.NodesConflicts,
		fetch.SourceRevision,
		reason,
		httpStatus,
	)
	if err != nil {
		return fmt.Errorf("failed to insert subscription fetch: %w", err)
	}

	return nil
}
