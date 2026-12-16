package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"clash-sub-parser/internal/domain"
)

type nodeConnectionCommandRepository struct{ db *sql.DB }

func NewNodeConnectionCommandRepository(db *sql.DB) domain.NodeConnectionCommandRepository {
	return &nodeConnectionCommandRepository{db: db}
}

func connectionIdentity(n domain.Node) string {
	return domain.ComputeConnectionLogicalID(n.Protocol, n.Server, n.Port, n.Credentials.Transport, n.Credentials)
}

func connectionConflict() error {
	return domain.NewConflictError("node_connection_conflict", "node changed while editing; reload before updating")
}

func (r *nodeConnectionCommandRepository) UpdateConnection(ctx context.Context, cmd domain.NodeConnectionCommand) (*domain.Node, error) {
	if r.db == nil {
		return nil, fmt.Errorf("connection command requires database")
	}
	if cmd.Expected.LogicalID == "" || cmd.Candidate.LogicalID != cmd.Expected.LogicalID || cmd.Expected.Protocol != cmd.Candidate.Protocol {
		return nil, domain.NewValidationError("invalid_connection_command", "connection command must retain node identity and protocol")
	}
	var result domain.Node
	err := WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		// Acquire the SQLite writer before reading. Two editors of the same base
		// cannot both pass the comparison, even across service instances.
		if _, err := tx.ExecContext(ctx, `UPDATE node_connection_heads SET connection_revision=connection_revision WHERE logical_id=?`, cmd.Expected.LogicalID); err != nil {
			return err
		}
		var head int64
		if err := tx.QueryRowContext(ctx, `SELECT h.connection_revision FROM node_connection_heads h JOIN node_connection_versions v ON v.node_logical_id=h.logical_id AND v.connection_revision=h.connection_revision WHERE h.logical_id=?`, cmd.Expected.LogicalID).Scan(&head); err != nil {
			return fmt.Errorf("connection command requires available head: %w", err)
		}
		current, err := GetNodeByLogicalIDTx(ctx, tx, cmd.Expected.LogicalID)
		if err != nil {
			return err
		}
		// Revision catches connection races; effective identity and name also catch
		// same-revision edits, without comparing JSON formatting or timestamps.
		if head != cmd.Expected.ConnectionRevision || current.DisplayName != cmd.Expected.DisplayName || connectionIdentity(*current) != connectionIdentity(cmd.Expected) {
			return connectionConflict()
		}
		result = cmd.Candidate
		result.ConnectionRevision = head
		changed := connectionIdentity(*current) != connectionIdentity(result)
		now := domain.NowUTC()
		result.UpdatedAt = now
		nowStr := now.Format(time.RFC3339Nano)
		if changed {
			if head == math.MaxInt64 {
				return fmt.Errorf("connection revision exhausted")
			}
			result.ConnectionRevision++
		}
		configJSON, err := marshalNodeCredentials(result.Credentials)
		if err != nil {
			return err
		}
		// An explicit override matters even when its value equals the current value.
		fields := make([]string, 0, len(cmd.Overrides))
		for field := range cmd.Overrides {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		for _, field := range fields {
			if !json.Valid([]byte(cmd.Overrides[field])) {
				return fmt.Errorf("invalid connection override JSON")
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO node_overrides(node_logical_id,field_path,override_value_json,created_at,updated_at) VALUES (?,?,?,?,?) ON CONFLICT(node_logical_id,field_path) DO UPDATE SET override_value_json=excluded.override_value_json,updated_at=excluded.updated_at`, result.LogicalID, field, cmd.Overrides[field], nowStr, nowStr); err != nil {
				return fmt.Errorf("write connection override: %w", err)
			}
		}
		if changed {
			effective, err := json.Marshal(map[string]any{"server": result.Server, "port": result.Port, "credentials": result.Credentials})
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO node_connection_versions(node_logical_id,connection_revision,effective_config_json,config_fingerprint,created_at) VALUES (?,?,?,?,?)`, result.LogicalID, result.ConnectionRevision, string(effective), domain.ComputeConnectionFingerprint(result.Server, result.Port, result.Credentials), nowStr); err != nil {
				return fmt.Errorf("write connection version: %w", err)
			}
			res, err := tx.ExecContext(ctx, `UPDATE node_connection_heads SET connection_revision=?,updated_at=? WHERE logical_id=? AND connection_revision=?`, result.ConnectionRevision, nowStr, result.LogicalID, head)
			if err != nil {
				return fmt.Errorf("advance connection head: %w", err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return connectionConflict()
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE nodes SET display_name=?,server=?,port=?,config_json=?,connection_revision=?,updated_at=? WHERE logical_id=?`, result.DisplayName, result.Server, result.Port, configJSON, result.ConnectionRevision, nowStr, result.LogicalID); err != nil {
			return fmt.Errorf("write effective connection: %w", err)
		}
		if err := PruneConnectionVersionsTx(ctx, tx, result.LogicalID); err != nil {
			return err
		}
		if cmd.Audit != nil {
			event := *cmd.Audit
			event.CreatedAt = now
			if err := recordAudit(ctx, tx, &event); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}
