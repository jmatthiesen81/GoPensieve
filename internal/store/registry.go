package store

import (
	"context"
	"database/sql"
	"time"
)

// IdeaRecord is the authoritative registry entry of an idea.
type IdeaRecord struct {
	ID          string
	WorkspaceID string
	Status      string // creating | active | deleting
	Restricted  bool
	CreatedBy   string
	CreatedAt   time.Time
}

const ideaCols = `id, workspace_id, status, restricted, created_by, created_at`

func scanIdea(row interface{ Scan(...any) error }) (*IdeaRecord, error) {
	var r IdeaRecord
	var restricted int
	var created string
	if err := row.Scan(&r.ID, &r.WorkspaceID, &r.Status, &restricted, &r.CreatedBy, &created); err != nil {
		return nil, notFound(err)
	}
	r.Restricted, r.CreatedAt = restricted == 1, parseTS(created)
	return &r, nil
}

// ReserveIdea registers a new idea in status creating (docs/en/storage.md).
func (s *Store) ReserveIdea(ctx context.Context, q Q, r *IdeaRecord) error {
	_, err := q.ExecContext(ctx, `INSERT INTO idea_registry (id, workspace_id, status, restricted, created_by, created_at)
		VALUES (?,?,'creating',?,?,?)`, r.ID, r.WorkspaceID, boolInt(r.Restricted), r.CreatedBy, TS(r.CreatedAt))
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SetIdeaStatus changes the registry status.
func (s *Store) SetIdeaStatus(ctx context.Context, q Q, id, status string) error {
	res, err := q.ExecContext(ctx, `UPDATE idea_registry SET status = ? WHERE id = ?`, status, id)
	return affected(res, err)
}

// DeleteIdeaRecord removes a registry entry (failed creation).
func (s *Store) DeleteIdeaRecord(ctx context.Context, q Q, id string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM idea_registry WHERE id = ?`, id)
	return err
}

// Idea loads a registry entry, scoped to a workspace.
func (s *Store) Idea(ctx context.Context, q Q, workspaceID, id string) (*IdeaRecord, error) {
	return scanIdea(q.QueryRowContext(ctx, `SELECT `+ideaCols+` FROM idea_registry WHERE workspace_id = ? AND id = ?`, workspaceID, id))
}

// IdeasByStatus lists registry entries in a status, across workspaces
// (startup recovery and reconciliation only).
func (s *Store) IdeasByStatus(ctx context.Context, status string) ([]IdeaRecord, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+ideaCols+` FROM idea_registry WHERE status = ?`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IdeaRecord
	for rows.Next() {
		r, err := scanIdea(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// CountIdeas counts registered ideas of a workspace (quota).
func (s *Store) CountIdeas(ctx context.Context, q Q, workspaceID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM idea_registry WHERE workspace_id = ? AND status != 'deleting'`, workspaceID).Scan(&n)
	return n, err
}

// IdeaPermission returns the concept permission of a user, "" if none.
func (s *Store) IdeaPermission(ctx context.Context, q Q, ideaID, userID string) (string, error) {
	var p string
	err := q.QueryRowContext(ctx, `SELECT permission FROM idea_access WHERE idea_id = ? AND user_id = ?`, ideaID, userID).Scan(&p)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return p, err
}

// SetRestricted switches concept permissions on or off.
func (s *Store) SetRestricted(ctx context.Context, q Q, workspaceID, id string, restricted bool) error {
	res, err := q.ExecContext(ctx, `UPDATE idea_registry SET restricted = ? WHERE workspace_id = ? AND id = ?`, boolInt(restricted), workspaceID, id)
	return affected(res, err)
}

// SetIdeaPermission grants (or with "" removes) a concept permission.
func (s *Store) SetIdeaPermission(ctx context.Context, q Q, workspaceID, ideaID, userID, perm string) error {
	if perm == "" {
		_, err := q.ExecContext(ctx, `DELETE FROM idea_access WHERE idea_id = ? AND user_id = ?`, ideaID, userID)
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO idea_access (workspace_id, idea_id, user_id, permission) VALUES (?,?,?,?)
		ON CONFLICT (idea_id, user_id) DO UPDATE SET permission = excluded.permission`, workspaceID, ideaID, userID, perm)
	return err
}

// ReadableIdeaIDs returns the active ideas of a workspace a user may read,
// given the workspace role (docs/en/security.md). Owners and admins read all ideas;
// members and viewers read unrestricted ideas and restricted ones they were
// granted.
func (s *Store) ReadableIdeaIDs(ctx context.Context, q Q, workspaceID, userID, role string) ([]string, error) {
	query := `SELECT r.id FROM idea_registry r WHERE r.workspace_id = ? AND r.status = 'active'`
	args := []any{workspaceID}
	if role != "owner" && role != "admin" {
		query += ` AND (r.restricted = 0 OR EXISTS (SELECT 1 FROM idea_access a WHERE a.idea_id = r.id AND a.user_id = ?))`
		args = append(args, userID)
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Quarantine records an unknown repository directory.
func (s *Store) Quarantine(ctx context.Context, path, reason string) error {
	_, err := s.DB.W.ExecContext(ctx, `INSERT INTO quarantine (path, found_at, reason) VALUES (?,?,?) ON CONFLICT (path) DO NOTHING`,
		path, TS(s.Now()), reason)
	return err
}

// QuarantineCount returns the number of quarantined repositories.
func (s *Store) QuarantineCount(ctx context.Context) (int, error) {
	var n int
	err := s.DB.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM quarantine`).Scan(&n)
	return n, err
}
