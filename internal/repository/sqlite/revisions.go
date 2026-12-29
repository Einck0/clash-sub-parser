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

type revisionRepository struct {
	db *sql.DB
}

// NewRevisionRepository constructs a SQLite implementation of domain.RevisionRepository.
func NewRevisionRepository(db *sql.DB) domain.RevisionRepository {
	return &revisionRepository{db: db}
}

func (r *revisionRepository) GetByID(ctx context.Context, id string) (*domain.ConfigurationRevision, error) {
	const query = `
	SELECT id, parent_id, content_digest, state, created_at
	FROM configuration_revisions
	WHERE id = ?;`

	var rev domain.ConfigurationRevision
	var parentID sql.NullString
	var stateStr, createdStr string

	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&rev.ID,
		&parentID,
		&rev.ContentDigest,
		&stateStr,
		&createdStr,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.NewNotFoundError("revision_not_found", fmt.Sprintf("configuration revision %s not found", id))
		}
		return nil, fmt.Errorf("failed to query configuration revision %s: %w", id, err)
	}

	if parentID.Valid && parentID.String != "" {
		rev.ParentID = &parentID.String
	}
	rev.State = domain.ConfigurationRevisionState(stateStr)
	rev.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)

	return &rev, nil
}

func (r *revisionRepository) GetActive(ctx context.Context) (*domain.ConfigurationRevision, error) {
	const query = `
	SELECT id, parent_id, content_digest, state, created_at
	FROM configuration_revisions
	WHERE state = 'active'
	ORDER BY created_at DESC
	LIMIT 1;`

	var rev domain.ConfigurationRevision
	var parentID sql.NullString
	var stateStr, createdStr string

	err := rulebookDB(ctx, r.db).QueryRowContext(ctx, query).Scan(
		&rev.ID,
		&parentID,
		&rev.ContentDigest,
		&stateStr,
		&createdStr,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.NewNotFoundError("active_revision_not_found", "no active configuration revision exists")
		}
		return nil, fmt.Errorf("failed to query active configuration revision: %w", err)
	}

	if parentID.Valid && parentID.String != "" {
		rev.ParentID = &parentID.String
	}
	rev.State = domain.ConfigurationRevisionState(stateStr)
	rev.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)

	return &rev, nil
}

func (r *revisionRepository) List(ctx context.Context, filter domain.RevisionFilter) ([]domain.ConfigurationRevision, int, error) {
	page := filter.Pagination.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.Pagination.PageSize
	if pageSize < 1 {
		pageSize = 50
	} else if pageSize > 100 {
		pageSize = 100
	}

	whereClauses := make([]string, 0, 1)
	args := make([]any, 0, 1)
	if filter.State != nil && *filter.State != "" {
		whereClauses = append(whereClauses, "state = ?")
		args = append(args, string(*filter.State))
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM configuration_revisions %s;", whereSQL)
	var total int
	if err := rulebookDB(ctx, r.db).QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count configuration revisions: %w", err)
	}

	selectQuery := fmt.Sprintf(`
		SELECT id, parent_id, content_digest, state, created_at
		FROM configuration_revisions
		%s
		ORDER BY created_at DESC, id DESC
		LIMIT ? OFFSET ?;`, whereSQL)

	queryArgs := append(args, pageSize, (page-1)*pageSize)
	rows, err := rulebookDB(ctx, r.db).QueryContext(ctx, selectQuery, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list configuration revisions: %w", err)
	}
	defer rows.Close()

	items := make([]domain.ConfigurationRevision, 0)
	for rows.Next() {
		var rev domain.ConfigurationRevision
		var parentID sql.NullString
		var stateStr, createdStr string
		if err := rows.Scan(&rev.ID, &parentID, &rev.ContentDigest, &stateStr, &createdStr); err != nil {
			return nil, 0, fmt.Errorf("failed to scan configuration revision: %w", err)
		}
		if parentID.Valid && parentID.String != "" {
			rev.ParentID = &parentID.String
		}
		rev.State = domain.ConfigurationRevisionState(stateStr)
		rev.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		items = append(items, rev)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("failed to iterate configuration revisions: %w", err)
	}
	return items, total, nil
}

func (r *revisionRepository) Create(ctx context.Context, rev *domain.ConfigurationRevision) error {
	const query = `
	INSERT INTO configuration_revisions (id, parent_id, content_digest, state, created_at)
	VALUES (?, ?, ?, ?, ?);`

	var parentStr sql.NullString
	if rev.ParentID != nil && *rev.ParentID != "" {
		parentStr = sql.NullString{String: *rev.ParentID, Valid: true}
	}

	createdStr := rev.CreatedAt.Format(time.RFC3339)
	if rev.CreatedAt.IsZero() {
		createdStr = domain.NowUTC().Format(time.RFC3339)
	}

	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, query, rev.ID, parentStr, rev.ContentDigest, string(rev.State), createdStr); err != nil {
			return err
		}
		if err := CapturePolicyRevisionSnapshot(ctx, tx, rev.ID); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT content_digest FROM configuration_revisions WHERE id=?`, rev.ID).Scan(&rev.ContentDigest)
	})
}

// CreateActive rolls back the new revision and previous active state if activation fails.
func (r *revisionRepository) CreateActive(ctx context.Context, rev *domain.ConfigurationRevision) error {
	return withRulebookTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		var parent sql.NullString
		if rev.ParentID != nil && *rev.ParentID != "" {
			parent = sql.NullString{String: *rev.ParentID, Valid: true}
		}
		created := rev.CreatedAt
		if created.IsZero() {
			created = domain.NowUTC()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO configuration_revisions (id, parent_id, content_digest, state, created_at) VALUES (?, ?, ?, 'draft', ?);`,
			rev.ID, parent, rev.ContentDigest, created.Format(time.RFC3339)); err != nil {
			return fmt.Errorf("failed to insert configuration revision: %w", err)
		}
		if err := CapturePolicyRevisionSnapshot(ctx, tx, rev.ID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT content_digest FROM configuration_revisions WHERE id=?`, rev.ID).Scan(&rev.ContentDigest); err != nil {
			return err
		}
		return setActiveRevision(ctx, tx, rev.ID)
	})
}

// CreateActiveWithSeed inserts, activates, and seeds default policy rules for an initial revision in one transaction.
// If any step fails, the entire transaction (revision, snapshot, rules) rolls back cleanly.
func (r *revisionRepository) CreateActiveWithSeed(ctx context.Context, rev *domain.ConfigurationRevision) error {
	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		var parent sql.NullString
		if rev.ParentID != nil && *rev.ParentID != "" {
			parent = sql.NullString{String: *rev.ParentID, Valid: true}
		}
		created := rev.CreatedAt
		if created.IsZero() {
			created = domain.NowUTC()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO configuration_revisions (id, parent_id, content_digest, state, created_at) VALUES (?, ?, ?, 'draft', ?);`,
			rev.ID, parent, rev.ContentDigest, created.Format(time.RFC3339)); err != nil {
			return fmt.Errorf("failed to insert configuration revision: %w", err)
		}
		if err := CapturePolicyRevisionSnapshot(ctx, tx, rev.ID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT content_digest FROM configuration_revisions WHERE id=?`, rev.ID).Scan(&rev.ContentDigest); err != nil {
			return err
		}
		if err := setActiveRevision(ctx, tx, rev.ID); err != nil {
			return err
		}
		if _, err := SeedDefaultPolicyRulesTx(ctx, tx, rev.ID, ""); err != nil {
			return fmt.Errorf("failed to seed initial default policy rules: %w", err)
		}
		return nil
	})
}

func (r *revisionRepository) SetActive(ctx context.Context, id string) error {
	return WithTx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		return setActiveRevision(ctx, tx, id)
	})
}

func setActiveRevision(ctx context.Context, tx *sql.Tx, id string) error {
	// Repeat the stale-draft check in the same transaction as activation: a
	// service-level check alone can race another graph writer.
	var captured string
	err := tx.QueryRowContext(ctx, `SELECT groups_json FROM policy_revision_snapshots WHERE revision_id=?`, id).Scan(&captured)
	if err == nil {
		var snapshot []domain.NodeGroup
		if err := json.Unmarshal([]byte(captured), &snapshot); err != nil {
			return err
		}
		want, err := policyGroupsDigest(snapshot)
		if err != nil {
			return err
		}
		if err := withPolicyGroups(ctx, tx, func(current []domain.NodeGroup) error {
			if len(current) != len(snapshot) {
				return domain.NewConflictError("revision_conflict", "policy group set changed since revision creation")
			}
			vector := make(map[string]int64, len(snapshot))
			for _, g := range snapshot {
				vector[g.ID] = g.Revision
			}
			for _, g := range current {
				if want, ok := vector[g.ID]; !ok || want != g.Revision {
					return domain.NewConflictError("revision_conflict", "policy changed since revision creation")
				}
			}
			got, err := policyGroupsDigest(current)
			if err != nil {
				return err
			}
			if got != want {
				return domain.NewConflictError("revision_graph_changed", "policy graph changed since draft creation; create a new revision")
			}
			return nil
		}); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// Archive previously active revisions
	_, err = tx.ExecContext(ctx, "UPDATE configuration_revisions SET state = 'archived' WHERE state = 'active';")
	if err != nil {
		return fmt.Errorf("failed to archive previously active revisions: %w", err)
	}

	res, err := tx.ExecContext(ctx, "UPDATE configuration_revisions SET state = 'active' WHERE id = ?;", id)
	if err != nil {
		return fmt.Errorf("failed to activate revision %s: %w", id, err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return domain.NewNotFoundError("revision_not_found", fmt.Sprintf("configuration revision %s not found", id))
	}

	return nil
}
