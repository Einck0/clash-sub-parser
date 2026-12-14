package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// RecomputeNodeDisplayNames renders source labels without changing raw entries or connection identity.
// Callers pass the affected IDs and prior labels while still inside their write transaction.
func RecomputeNodeDisplayNames(ctx context.Context, tx *sql.Tx, ids []string, priorPrefixes map[string]string, updatedAt string) error {
	const batchSize = 400
	seen := make(map[string]bool, len(ids))
	batch := make([]any, 0, min(len(ids), batchSize))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		batch = append(batch, id)
		if len(batch) == batchSize {
			if err := renderNodeNames(ctx, tx, batch, priorPrefixes, updatedAt); err != nil {
				return err
			}
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		return renderNodeNames(ctx, tx, batch, priorPrefixes, updatedAt)
	}
	return nil
}

type nodeLabel struct {
	id, current string
	override    sql.NullString
	base        sql.NullString
	sources     []sourceLabel
}

type sourceLabel struct{ id, prefix string }

func renderNodeNames(ctx context.Context, tx *sql.Tx, ids []any, priorPrefixes map[string]string, updatedAt string) error {
	// Read the affected nodes and their owners in one bounded batch. Ordering
	// determines the primary name; the latest raw entry is scoped to that owner.
	rows, err := tx.QueryContext(ctx, `SELECT n.logical_id, n.display_name, o.override_value_json, s.id, s.prefix,
		(SELECT se.raw_name FROM subscription_entries se
		 WHERE se.subscription_id = s.id AND se.node_logical_id = n.logical_id
		 ORDER BY se.created_at DESC, se.rowid DESC LIMIT 1)
		FROM nodes n
		LEFT JOIN node_overrides o ON o.node_logical_id = n.logical_id AND o.field_path = 'display_name'
		LEFT JOIN node_sources ns ON ns.node_logical_id = n.logical_id
		LEFT JOIN subscriptions s ON s.id = ns.subscription_id
		WHERE n.logical_id IN (?`+strings.Repeat(",?", len(ids)-1)+`)
		ORDER BY n.logical_id, s.id`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	labels := make([]nodeLabel, 0, len(ids))
	for rows.Next() {
		var id, current string
		var override, source, prefix, raw sql.NullString
		if err := rows.Scan(&id, &current, &override, &source, &prefix, &raw); err != nil {
			return err
		}
		if len(labels) == 0 || labels[len(labels)-1].id != id {
			labels = append(labels, nodeLabel{id: id, current: current, override: override, base: raw})
		}
		if source.Valid {
			label := &labels[len(labels)-1]
			label.sources = append(label.sources, sourceLabel{source.String, prefix.String})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// Close the cursor before updating any row that contributed to the read.
	if err := rows.Close(); err != nil {
		return err
	}
	var update *sql.Stmt
	for _, label := range labels {
		name, err := label.displayName(priorPrefixes)
		if err != nil {
			return err
		}
		if name == label.current {
			continue
		}
		if update == nil {
			update, err = tx.PrepareContext(ctx, "UPDATE nodes SET display_name = ?, updated_at = ? WHERE logical_id = ?")
			if err != nil {
				return err
			}
			defer update.Close()
		}
		if _, err := update.ExecContext(ctx, name, updatedAt, label.id); err != nil {
			return fmt.Errorf("update source display name: %w", err)
		}
	}
	return nil
}

func (n nodeLabel) displayName(priorPrefixes map[string]string) (string, error) {
	name := n.current
	if n.override.Valid {
		if err := json.Unmarshal([]byte(n.override.String), &name); err != nil {
			return "", fmt.Errorf("invalid display name override: %w", err)
		}
		return name, nil
	}
	if len(n.sources) == 0 {
		return name, nil // Retained orphans keep their last known label.
	}
	if n.base.Valid && n.base.String != "" {
		name = strings.TrimPrefix(n.base.String, n.sources[0].prefix)
	} else {
		// Nodes without raw entries can only lose exact prior prefixes in
		// stable source order, including a just-removed owner.
		previous := make(map[string]string, len(n.sources)+len(priorPrefixes))
		for _, source := range n.sources {
			previous[source.id] = source.prefix
		}
		for id, prefix := range priorPrefixes {
			previous[id] = prefix
		}
		ids := make([]string, 0, len(previous))
		for id := range previous {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		stripped := make(map[string]bool)
		for _, id := range ids {
			if prefix := previous[id]; !stripped[prefix] {
				name = strings.TrimPrefix(name, prefix)
				stripped[prefix] = true
			}
		}
	}
	if len(n.sources) == 1 {
		return n.sources[0].prefix + name, nil
	}
	var out strings.Builder
	seen := make(map[string]bool)
	for _, source := range n.sources {
		if !seen[source.prefix] {
			out.WriteString(source.prefix)
			seen[source.prefix] = true
		}
	}
	out.WriteString(name)
	return out.String(), nil
}

func subscriptionNodeIDs(ctx context.Context, tx *sql.Tx, subID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT node_logical_id FROM node_sources WHERE subscription_id = ?", subID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
