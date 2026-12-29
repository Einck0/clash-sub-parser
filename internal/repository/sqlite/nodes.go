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

type nodeRepository struct {
	db *sql.DB
}

// NewNodeRepository constructs a SQLite implementation of domain.NodeRepository.
func NewNodeRepository(db *sql.DB) domain.NodeRepository {
	return &nodeRepository{db: db}
}

func marshalNodeCredentials(creds domain.InboundProtocolCredential) (string, error) {
	raw, err := json.Marshal(creds)
	if err != nil {
		return "", fmt.Errorf("failed to marshal node credentials: %w", err)
	}
	if len(raw) == 0 {
		return "{}", nil
	}
	return string(raw), nil
}

func unmarshalNodeCredentials(configJSON string) (domain.InboundProtocolCredential, error) {
	var creds domain.InboundProtocolCredential
	trimmed := strings.TrimSpace(configJSON)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return creds, nil
	}
	if err := json.Unmarshal([]byte(trimmed), &creds); err != nil {
		return domain.InboundProtocolCredential{}, fmt.Errorf("failed to unmarshal node credentials: %w", err)
	}
	return creds, nil
}

func (r *nodeRepository) GetByLogicalID(ctx context.Context, logicalID string) (*domain.Node, error) {
	return getNodeByLogicalID(ctx, r.db, logicalID)
}

// GetNodeByLogicalIDTx reads the node through the caller's transaction, using
// the same head and credential semantics as NodeRepository.GetByLogicalID.
func GetNodeByLogicalIDTx(ctx context.Context, tx *sql.Tx, logicalID string) (*domain.Node, error) {
	return getNodeByLogicalID(ctx, tx, logicalID)
}

func getNodeByLogicalID(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, logicalID string) (*domain.Node, error) {
	const query = `
	SELECT n.logical_id, n.protocol, n.display_name,
	       COALESCE(json_extract(v.effective_config_json, '$.server'), n.server),
	       COALESCE(json_extract(v.effective_config_json, '$.port'), n.port),
	       COALESCE(json_extract(v.effective_config_json, '$.credentials'), v.effective_config_json, n.config_json),
	       n.active, n.created_at, n.updated_at,
	       COALESCE(h.connection_revision, n.connection_revision)
	FROM nodes n
	LEFT JOIN node_connection_heads h ON n.logical_id = h.logical_id
	LEFT JOIN node_connection_versions v ON h.logical_id = v.node_logical_id AND h.connection_revision = v.connection_revision
	WHERE n.logical_id = ?;`

	var node domain.Node
	var configJSON string
	var activeInt int
	var createdStr, updatedStr string

	err := q.QueryRowContext(ctx, query, logicalID).Scan(
		&node.LogicalID,
		&node.Protocol,
		&node.DisplayName,
		&node.Server,
		&node.Port,
		&configJSON,
		&activeInt,
		&createdStr,
		&updatedStr,
		&node.ConnectionRevision,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.NewNotFoundError("node_not_found", fmt.Sprintf("node %s not found", logicalID))
		}
		return nil, fmt.Errorf("failed to query node %s: %w", logicalID, err)
	}

	creds, err := unmarshalNodeCredentials(configJSON)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal credentials for node %s: %w", logicalID, err)
	}
	node.Credentials = creds
	node.Active = activeInt == 1
	node.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	node.UpdatedAt, _ = time.Parse(time.RFC3339, updatedStr)

	return &node, nil
}

// Node ordering must not depend on insertion order across page boundaries.
func nodeOrderBy(filter domain.NodeFilter, prefix, metric string) string {
	order := "ASC"
	if strings.EqualFold(filter.SortOrder, "DESC") {
		order = "DESC"
	}
	if metric != "" {
		return metric + " " + order + " NULLS LAST, " + prefix + "logical_id ASC"
	}
	if filter.SortBy == "display_name" {
		return prefix + "display_name " + order + ", " + prefix + "logical_id ASC"
	}
	return prefix + "created_at DESC, " + prefix + "logical_id ASC"
}

func nodePageBounds(filter domain.NodeFilter) (size, offset int) {
	size = min(filter.Pagination.PageSize, 100)
	if size <= 0 {
		size = 50
	}
	pageIndex := max(filter.Pagination.Page, 1) - 1
	const maxInt = int(^uint(0) >> 1)
	if pageIndex > maxInt/size {
		return size, maxInt
	}
	return size, pageIndex * size
}

func (r *nodeRepository) List(ctx context.Context, filter domain.NodeFilter) ([]domain.Node, int, error) {
	if hasRiskPolicyFilter(filter) {
		models, total, err := r.ListReadModel(ctx, filter)
		if err != nil {
			return nil, 0, err
		}
		nodes := make([]domain.Node, len(models))
		for i := range models {
			nodes[i] = models[i].Node
		}
		return nodes, total, nil
	}
	return r.listNodePage(ctx, filter)
}

func (r *nodeRepository) listNodePage(ctx context.Context, filter domain.NodeFilter) ([]domain.Node, int, error) {
	tx, err := beginInventoryRead(ctx, r.db)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	return listNodePageWith(ctx, tx, filter)
}

func listNodePageWith(ctx context.Context, q readQuery, filter domain.NodeFilter) ([]domain.Node, int, error) {
	models, total, err := listNodeModelsWith(ctx, q, filter)
	if err != nil {
		return nil, 0, err
	}
	nodes := make([]domain.Node, len(models))
	for i := range models {
		nodes[i] = models[i].Node
	}
	return nodes, total, nil
}

func listNodeModelsWith(ctx context.Context, q readQuery, filter domain.NodeFilter) ([]domain.NodeReadModel, int, error) {
	now := nodeFilterTime(filter)
	filter.Now = &now
	whereClauses, args := buildNodeFilterPredicates(filter, "n.")

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM nodes n %s;", whereSQL)
	var total int
	if err := q.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count nodes: %w", err)
	}

	pageSize, offset := nodePageBounds(filter)
	if offset >= total {
		return []domain.NodeReadModel{}, total, nil
	}
	metric, sortArgs, orderBy := nodePageOrder(filter, "n.")

	selectQuery := fmt.Sprintf(`
	SELECT n.logical_id, n.protocol, n.display_name,
	       COALESCE(json_extract(v.effective_config_json, '$.server'), n.server),
	       COALESCE(json_extract(v.effective_config_json, '$.port'), n.port),
	       COALESCE(json_extract(v.effective_config_json, '$.credentials'), v.effective_config_json, n.config_json),
	       n.active, n.created_at, n.updated_at,
	       COALESCE(h.connection_revision, n.connection_revision), %s AS sort_value
	FROM nodes n
	LEFT JOIN node_connection_heads h ON n.logical_id = h.logical_id
	LEFT JOIN node_connection_versions v ON h.logical_id = v.node_logical_id AND h.connection_revision = v.connection_revision
	%s
	ORDER BY %s
	LIMIT ? OFFSET ?;`, metric, whereSQL, orderBy)

	queryArgs := append(append(sortArgs, args...), pageSize, offset)
	rows, err := q.QueryContext(ctx, selectQuery, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query nodes: %w", err)
	}
	defer rows.Close()

	items := make([]domain.NodeReadModel, 0, pageSize)
	for rows.Next() {
		var model domain.NodeReadModel
		node := &model.Node
		var configJSON string
		var activeInt int
		var createdStr, updatedStr string

		err := rows.Scan(
			&node.LogicalID,
			&node.Protocol,
			&node.DisplayName,
			&node.Server,
			&node.Port,
			&configJSON,
			&activeInt,
			&createdStr,
			&updatedStr,
			&node.ConnectionRevision,
			nodeSortDestination(&model, filter.SortBy),
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan node: %w", err)
		}

		creds, err := unmarshalNodeCredentials(configJSON)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to unmarshal credentials for node %s: %w", node.LogicalID, err)
		}
		node.Credentials = creds
		node.Active = activeInt == 1
		node.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		node.UpdatedAt, _ = time.Parse(time.RFC3339, updatedStr)

		items = append(items, model)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating nodes: %w", err)
	}

	return items, total, nil
}

// ListAll returns all matching nodes without pagination truncation, preserving
// subscription scope, active-only constraints, notice exclusions, and IP risk admissions.
func (r *nodeRepository) ListAll(ctx context.Context, filter domain.NodeFilter) ([]domain.Node, error) {
	if hasRiskPolicyFilter(filter) {
		return r.listAllWithRisk(ctx, filter)
	}
	tx, err := beginInventoryRead(ctx, r.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := nodeFilterTime(filter)
	filter.Now = &now
	whereClauses, args := buildNodeFilterPredicates(filter, "n.")
	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	metric, sortArgs := nodeSortMetricSQL(filter, "n.")
	orderBy := nodeOrderBy(filter, "n.", metric)

	selectQuery := fmt.Sprintf(`
	SELECT n.logical_id, n.protocol, n.display_name,
	       COALESCE(json_extract(v.effective_config_json, '$.server'), n.server),
	       COALESCE(json_extract(v.effective_config_json, '$.port'), n.port),
	       COALESCE(json_extract(v.effective_config_json, '$.credentials'), v.effective_config_json, n.config_json),
	       n.active, n.created_at, n.updated_at,
	       COALESCE(h.connection_revision, n.connection_revision)
	FROM nodes n
	LEFT JOIN node_connection_heads h ON n.logical_id = h.logical_id
	LEFT JOIN node_connection_versions v ON h.logical_id = v.node_logical_id AND h.connection_revision = v.connection_revision
	%s
	ORDER BY %s;`, whereSQL, orderBy)

	rows, err := tx.QueryContext(ctx, selectQuery, append(args, sortArgs...)...)
	if err != nil {
		return nil, fmt.Errorf("failed to query all nodes: %w", err)
	}
	defer rows.Close()

	items := make([]domain.Node, 0)
	for rows.Next() {
		var node domain.Node
		var configJSON string
		var activeInt int
		var createdStr, updatedStr string

		err := rows.Scan(
			&node.LogicalID,
			&node.Protocol,
			&node.DisplayName,
			&node.Server,
			&node.Port,
			&configJSON,
			&activeInt,
			&createdStr,
			&updatedStr,
			&node.ConnectionRevision,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan node in ListAll: %w", err)
		}

		creds, err := unmarshalNodeCredentials(configJSON)
		if err != nil {
			return nil, fmt.Errorf("failed to unmarshal credentials for node %s: %w", node.LogicalID, err)
		}
		node.Credentials = creds
		node.Active = activeInt == 1
		node.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
		if node.CreatedAt.IsZero() {
			node.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		}
		node.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedStr)
		if node.UpdatedAt.IsZero() {
			node.UpdatedAt, _ = time.Parse(time.RFC3339, updatedStr)
		}

		items = append(items, node)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating all nodes in ListAll: %w", err)
	}

	return items, nil
}

func (r *nodeRepository) UpsertBatch(ctx context.Context, nodes []domain.Node) error {
	if len(nodes) == 0 {
		return nil
	}

	const query = `
	INSERT INTO nodes (logical_id, protocol, display_name, server, port, config_json, active, created_at, updated_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(logical_id) DO UPDATE SET
		protocol = excluded.protocol,
		display_name = excluded.display_name,
		server = excluded.server,
		port = excluded.port,
		config_json = excluded.config_json,
		active = excluded.active,
		updated_at = excluded.updated_at,
		connection_revision = nodes.connection_revision + CASE WHEN
			nodes.protocol IS NOT excluded.protocol OR nodes.server IS NOT excluded.server OR
			nodes.port IS NOT excluded.port OR nodes.config_json IS NOT excluded.config_json OR
			(nodes.active = 0 AND excluded.active = 1)
			THEN 1 ELSE 0 END;`

	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, query)
		if err != nil {
			return fmt.Errorf("failed to prepare upsert node statement: %w", err)
		}
		defer stmt.Close()

		nowStr := domain.NowUTC().Format(time.RFC3339)
		for _, node := range nodes {
			activeInt := 0
			if node.Active {
				activeInt = 1
			}

			configJSON, err := marshalNodeCredentials(node.Credentials)
			if err != nil {
				return fmt.Errorf("failed to marshal credentials for node %s: %w", node.LogicalID, err)
			}

			createdStr := node.CreatedAt.Format(time.RFC3339)
			if node.CreatedAt.IsZero() {
				createdStr = nowStr
			}
			updatedStr := node.UpdatedAt.Format(time.RFC3339)
			if node.UpdatedAt.IsZero() {
				updatedStr = nowStr
			}

			_, err = stmt.ExecContext(ctx,
				node.LogicalID,
				string(node.Protocol),
				node.DisplayName,
				node.Server,
				node.Port,
				configJSON,
				activeInt,
				createdStr,
				updatedStr,
			)
			if err != nil {
				return fmt.Errorf("failed to upsert node %s: %w", node.LogicalID, err)
			}

			// Maintain node_connection_versions and node_connection_heads
			var curRev int64
			var curServer string
			var curPort int
			var curConfig string
			if qErr := tx.QueryRowContext(ctx, "SELECT connection_revision, server, port, config_json FROM nodes WHERE logical_id = ?;", node.LogicalID).Scan(&curRev, &curServer, &curPort, &curConfig); qErr != nil {
				return qErr
			} else {
				effJSON := fmt.Sprintf(`{"server":%q,"port":%d,"credentials":%s}`, curServer, curPort, curConfig)
				fp := domain.ComputeConnectionFingerprint(curServer, curPort, node.Credentials)
				if _, err := tx.ExecContext(ctx, `
					INSERT OR IGNORE INTO node_connection_versions (node_logical_id, connection_revision, effective_config_json, config_fingerprint, created_at)
					VALUES (?, ?, ?, ?, ?);
				`, node.LogicalID, curRev, effJSON, fp, updatedStr); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO node_connection_heads (logical_id, connection_revision, updated_at)
					VALUES (?, ?, ?)
					ON CONFLICT(logical_id) DO UPDATE SET
						connection_revision = excluded.connection_revision,
						updated_at = excluded.updated_at;
				`, node.LogicalID, curRev, updatedStr); err != nil {
					return err
				}
				if err := PruneConnectionVersionsTx(ctx, tx, node.LogicalID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Update persists plaintext display_name, server, port, and config_json updates for an existing node.
func (r *nodeRepository) Update(ctx context.Context, node *domain.Node) error {
	return UpdateNode(ctx, r.db, node)
}

// UpdateNode updates an existing node's plaintext connection and credentials in SQLite.
func UpdateNode(ctx context.Context, db *sql.DB, node *domain.Node) error {
	if node == nil {
		return domain.NewValidationError("nil_node", "node cannot be nil")
	}
	configJSON, err := marshalNodeCredentials(node.Credentials)
	if err != nil {
		return err
	}
	updatedAt := node.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = domain.NowUTC()
	}
	updatedStr := updatedAt.UTC().Format(time.RFC3339)

	const query = `
	UPDATE nodes
	SET display_name = ?, server = ?, port = ?, config_json = ?, updated_at = ?,
		connection_revision = connection_revision + CASE WHEN
			server IS NOT ? OR port IS NOT ? OR config_json IS NOT ? THEN 1 ELSE 0 END
	WHERE logical_id = ? RETURNING connection_revision;`

	return WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		err = tx.QueryRowContext(ctx, query,
			node.DisplayName,
			node.Server,
			node.Port,
			configJSON,
			updatedStr,
			node.Server, node.Port, configJSON,
			node.LogicalID,
		).Scan(&node.ConnectionRevision)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.NewNotFoundError("node_not_found", fmt.Sprintf("node %s not found", node.LogicalID))
		}
		if err != nil {
			return fmt.Errorf("failed to update node %s: %w", node.LogicalID, err)
		}
		node.UpdatedAt = updatedAt.UTC()

		effJSON := fmt.Sprintf(`{"server":%q,"port":%d,"credentials":%s}`, node.Server, node.Port, configJSON)
		fp := domain.ComputeConnectionFingerprint(node.Server, node.Port, node.Credentials)
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO node_connection_versions (node_logical_id, connection_revision, effective_config_json, config_fingerprint, created_at)
			VALUES (?, ?, ?, ?, ?);
		`, node.LogicalID, node.ConnectionRevision, effJSON, fp, updatedStr); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO node_connection_heads (logical_id, connection_revision, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(logical_id) DO UPDATE SET
				connection_revision = excluded.connection_revision,
				updated_at = excluded.updated_at;
		`, node.LogicalID, node.ConnectionRevision, updatedStr)
		if err != nil {
			return err
		}
		return PruneConnectionVersionsTx(ctx, tx, node.LogicalID)
	})
}

func (r *nodeRepository) DeactivateNodesNotIn(ctx context.Context, activeLogicalIDs []string) error {
	nowStr := domain.NowUTC().Format(time.RFC3339)

	if len(activeLogicalIDs) == 0 {
		// Deactivate all nodes
		_, err := r.db.ExecContext(ctx, "UPDATE nodes SET active = 0, updated_at = ? WHERE active = 1;", nowStr)
		if err != nil {
			return fmt.Errorf("failed to deactivate all nodes: %w", err)
		}
		return nil
	}

	placeholders := make([]string, len(activeLogicalIDs))
	args := make([]interface{}, len(activeLogicalIDs)+1)
	args[0] = nowStr
	for i, id := range activeLogicalIDs {
		placeholders[i] = "?"
		args[i+1] = id
	}

	query := fmt.Sprintf("UPDATE nodes SET active = 0, updated_at = ? WHERE active = 1 AND logical_id NOT IN (%s);", strings.Join(placeholders, ","))
	_, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to deactivate inactive nodes: %w", err)
	}

	return nil
}

// NodeSourceRepository implementation

type nodeSourceRepository struct {
	db *sql.DB
}

// NewNodeSourceRepository constructs a SQLite implementation of domain.NodeSourceRepository.
func NewNodeSourceRepository(db *sql.DB) domain.NodeSourceRepository {
	return &nodeSourceRepository{db: db}
}

func (r *nodeSourceRepository) ListByNode(ctx context.Context, logicalID string) ([]domain.NodeSource, error) {
	const query = `
	SELECT node_logical_id, subscription_id, last_seen_fetch_id
	FROM node_sources
	WHERE node_logical_id = ?;`

	rows, err := r.db.QueryContext(ctx, query, logicalID)
	if err != nil {
		return nil, fmt.Errorf("failed to query node sources for node %s: %w", logicalID, err)
	}
	defer rows.Close()

	items := make([]domain.NodeSource, 0)
	for rows.Next() {
		var s domain.NodeSource
		if err := rows.Scan(&s.NodeLogicalID, &s.SubscriptionID, &s.LastSeenFetchID); err != nil {
			return nil, fmt.Errorf("failed to scan node source: %w", err)
		}
		items = append(items, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating node sources: %w", err)
	}
	return items, nil
}

func (r *nodeSourceRepository) ListByNodes(ctx context.Context, logicalIDs []string) (map[string][]domain.NodeSource, error) {
	result := make(map[string][]domain.NodeSource)
	if len(logicalIDs) == 0 {
		return result, nil
	}

	for _, id := range logicalIDs {
		result[id] = make([]domain.NodeSource, 0)
	}

	const chunkSize = 100
	for i := 0; i < len(logicalIDs); i += chunkSize {
		end := i + chunkSize
		if end > len(logicalIDs) {
			end = len(logicalIDs)
		}
		chunk := logicalIDs[i:end]

		placeholders := make([]string, len(chunk))
		args := make([]interface{}, len(chunk))
		for j, id := range chunk {
			placeholders[j] = "?"
			args[j] = id
		}

		query := fmt.Sprintf(`
		SELECT node_logical_id, subscription_id, last_seen_fetch_id
		FROM node_sources
		WHERE node_logical_id IN (%s)
		ORDER BY node_logical_id ASC, subscription_id ASC;`, strings.Join(placeholders, ", "))

		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("failed to query node sources for batch: %w", err)
		}

		for rows.Next() {
			var s domain.NodeSource
			if err := rows.Scan(&s.NodeLogicalID, &s.SubscriptionID, &s.LastSeenFetchID); err != nil {
				rows.Close()
				return nil, fmt.Errorf("failed to scan node source in batch: %w", err)
			}
			result[s.NodeLogicalID] = append(result[s.NodeLogicalID], s)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("error iterating node sources in batch: %w", err)
		}
		rows.Close()
	}

	return result, nil
}

func (r *nodeSourceRepository) ListBySubscription(ctx context.Context, subID string) ([]domain.NodeSource, error) {
	const query = `
	SELECT node_logical_id, subscription_id, last_seen_fetch_id
	FROM node_sources
	WHERE subscription_id = ?;`

	rows, err := r.db.QueryContext(ctx, query, subID)
	if err != nil {
		return nil, fmt.Errorf("failed to query node sources for subscription %s: %w", subID, err)
	}
	defer rows.Close()

	items := make([]domain.NodeSource, 0)
	for rows.Next() {
		var s domain.NodeSource
		if err := rows.Scan(&s.NodeLogicalID, &s.SubscriptionID, &s.LastSeenFetchID); err != nil {
			return nil, fmt.Errorf("failed to scan node source: %w", err)
		}
		items = append(items, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating node sources: %w", err)
	}
	return items, nil
}

func (r *nodeSourceRepository) Upsert(ctx context.Context, src *domain.NodeSource) error {
	const query = `
	INSERT INTO node_sources (node_logical_id, subscription_id, last_seen_fetch_id)
	VALUES (?, ?, ?)
	ON CONFLICT(node_logical_id, subscription_id) DO UPDATE SET
		last_seen_fetch_id = excluded.last_seen_fetch_id;`

	_, err := r.db.ExecContext(ctx, query, src.NodeLogicalID, src.SubscriptionID, src.LastSeenFetchID)
	if err != nil {
		return fmt.Errorf("failed to upsert node source: %w", err)
	}
	return nil
}

func (r *nodeSourceRepository) DeleteBySubscriptionAndFetch(ctx context.Context, subID string, currentFetchID string) error {
	const query = `
	DELETE FROM node_sources
	WHERE subscription_id = ? AND last_seen_fetch_id != ?;`

	_, err := r.db.ExecContext(ctx, query, subID, currentFetchID)
	if err != nil {
		return fmt.Errorf("failed to prune obsolete node sources for sub %s: %w", subID, err)
	}
	return nil
}

// PurgeOrphanNodes deletes nodes that are not referenced by any subscription in node_sources,
// cascading the deletion across all dependent tables to preserve foreign key integrity.
// Manual confirmed nodes are always preserved.
func PurgeOrphanNodes(ctx context.Context, tx *sql.Tx) (int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT n.logical_id FROM nodes n
		WHERE n.logical_id NOT IN (SELECT DISTINCT node_logical_id FROM node_sources)
		  AND NOT EXISTS (
		      SELECT 1 FROM node_source_history h
		      WHERE h.node_logical_id = n.logical_id AND h.cause = 'manual_confirmed'
		  );
	`)
	if err != nil {
		return 0, fmt.Errorf("failed to query orphan nodes: %w", err)
	}
	defer rows.Close()

	var orphanIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			orphanIDs = append(orphanIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("error reading orphan nodes: %w", err)
	}

	return purgeSpecificNodes(ctx, tx, orphanIDs)
}

// PurgeOrphanNodesForSubscription deletes nodes previously associated with the given subscription
// that are not referenced by any subscription in node_sources.
// Manual confirmed nodes are always preserved.
func PurgeOrphanNodesForSubscription(ctx context.Context, tx *sql.Tx, subID string) (int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT n.logical_id FROM nodes n
		WHERE n.logical_id NOT IN (SELECT DISTINCT node_logical_id FROM node_sources)
		  AND (
		      n.logical_id IN (SELECT node_logical_id FROM node_source_history WHERE subscription_id = ?)
		      OR n.logical_id IN (SELECT node_logical_id FROM subscription_entries WHERE subscription_id = ?)
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM node_source_history h
		      WHERE h.node_logical_id = n.logical_id AND h.cause = 'manual_confirmed'
		  );
	`, subID, subID)
	if err != nil {
		return 0, fmt.Errorf("failed to query subscription orphan nodes: %w", err)
	}
	defer rows.Close()

	var orphanIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			orphanIDs = append(orphanIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("error reading subscription orphan nodes: %w", err)
	}

	return purgeSpecificNodes(ctx, tx, orphanIDs)
}

func purgeSpecificNodes(ctx context.Context, tx *sql.Tx, orphanIDs []string) (int64, error) {
	if len(orphanIDs) == 0 {
		return 0, nil
	}

	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS _purge_orphan_ids (logical_id TEXT PRIMARY KEY);`); err != nil {
		return 0, fmt.Errorf("failed to create temp table for purge: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM _purge_orphan_ids;`); err != nil {
		return 0, fmt.Errorf("failed to clear temp table for purge: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO _purge_orphan_ids (logical_id) VALUES (?);`)
	if err != nil {
		return 0, fmt.Errorf("failed to prepare temp insert: %w", err)
	}
	defer stmt.Close()

	for _, id := range orphanIDs {
		if _, err := stmt.ExecContext(ctx, id); err != nil {
			return 0, fmt.Errorf("failed to populate temp orphan id: %w", err)
		}
	}

	// 2. Cascade cleanup for tables referencing nodes.logical_id
	// Table 1: node_connection_heads (has RESTRICT on node_connection_versions)
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM node_connection_heads
		WHERE logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`); err != nil {
		return 0, fmt.Errorf("failed to delete orphan node_connection_heads: %w", err)
	}

	// Table 2: node_connection_versions
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM node_connection_versions
		WHERE node_logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`); err != nil {
		return 0, fmt.Errorf("failed to delete orphan node_connection_versions: %w", err)
	}

	// Table 3: node_overrides
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM node_overrides
		WHERE node_logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`); err != nil {
		return 0, fmt.Errorf("failed to delete orphan node_overrides: %w", err)
	}

	// Remove canonical links before their probe rows: SET NULL would violate
	// the immutable risk UPDATE guard. This maintenance exception is atomic.
	if err := deleteIPRiskObservationsTx(ctx, tx, `node_logical_id IN (SELECT logical_id FROM _purge_orphan_ids)`); err != nil {
		return 0, fmt.Errorf("failed to delete orphan risk observations: %w", err)
	}

	// Table 4: probe_observations
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM probe_observations
		WHERE node_logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`); err != nil {
		return 0, fmt.Errorf("failed to delete orphan probe_observations: %w", err)
	}

	// Table 5: policy_group_sources
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM policy_group_sources
		WHERE node_logical_id IS NOT NULL
		  AND node_logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`); err != nil {
		return 0, fmt.Errorf("failed to delete orphan policy_group_sources: %w", err)
	}

	// Table 6: group_edges
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM group_edges
		WHERE node_logical_id IS NOT NULL
		  AND node_logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`); err != nil {
		return 0, fmt.Errorf("failed to delete orphan group_edges: %w", err)
	}

	// Table 7: node_source_history
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM node_source_history
		WHERE node_logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`); err != nil {
		return 0, fmt.Errorf("failed to delete orphan node_source_history: %w", err)
	}

	// Table 9: subscription_entries (SET NULL)
	if _, err := tx.ExecContext(ctx, `
		UPDATE subscription_entries
		SET node_logical_id = NULL
		WHERE node_logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`); err != nil {
		return 0, fmt.Errorf("failed to unlink orphan subscription_entries: %w", err)
	}

	// Table 10: nodes
	res, err := tx.ExecContext(ctx, `
		DELETE FROM nodes
		WHERE logical_id IN (SELECT logical_id FROM _purge_orphan_ids);
	`)
	if err != nil {
		return 0, fmt.Errorf("failed to delete orphan nodes: %w", err)
	}

	_, _ = tx.ExecContext(ctx, `DELETE FROM _purge_orphan_ids;`)

	count, _ := res.RowsAffected()
	return count, nil
}

// PurgeOrphanNodesDB runs PurgeOrphanNodes inside a transaction on db.
func PurgeOrphanNodesDB(ctx context.Context, db *sql.DB) (int64, error) {
	var count int64
	err := WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		c, err := PurgeOrphanNodes(ctx, tx)
		if err != nil {
			return err
		}
		count = c
		return nil
	})
	return count, err
}
