package store

import (
	"context"
	"database/sql"
	"time"
)

// JournalEntry is one deletion of an account or workspace (docs/en/operations.md).
type JournalEntry struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"` // user | workspace
	TargetID    string    `json:"target_id"`
	RequestedBy string    `json:"requested_by"`
	RequestedAt time.Time `json:"requested_at"`
	PurgeAfter  time.Time `json:"purge_after"`
	CompletedAt time.Time `json:"completed_at,omitzero"`
}

const journalCols = `id, kind, target_id, requested_by, requested_at, purge_after, completed_at`

func scanJournal(row interface{ Scan(...any) error }) (*JournalEntry, error) {
	var e JournalEntry
	var req, purge string
	var done sql.NullString
	if err := row.Scan(&e.ID, &e.Kind, &e.TargetID, &e.RequestedBy, &req, &purge, &done); err != nil {
		return nil, notFound(err)
	}
	e.RequestedAt, e.PurgeAfter, e.CompletedAt = parseTS(req), parseTS(purge), parseNullTS(done)
	return &e, nil
}

// AddJournal inserts an entry; an existing ID is left unchanged (replay).
func (s *Store) AddJournal(ctx context.Context, q Q, e JournalEntry) error {
	var done any
	if !e.CompletedAt.IsZero() {
		done = TS(e.CompletedAt)
	}
	_, err := q.ExecContext(ctx, `INSERT INTO deletion_journal (`+journalCols+`) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT (id) DO NOTHING`, e.ID, e.Kind, e.TargetID, e.RequestedBy, TS(e.RequestedAt), TS(e.PurgeAfter), done)
	return err
}

// CompleteJournal marks an entry as done.
func (s *Store) CompleteJournal(ctx context.Context, q Q, id string, at time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE deletion_journal SET completed_at = ? WHERE id = ? AND completed_at IS NULL`, TS(at), id)
	return err
}

// Journal returns an entry by ID.
func (s *Store) Journal(ctx context.Context, id string) (*JournalEntry, error) {
	return scanJournal(s.DB.R.QueryRowContext(ctx, `SELECT `+journalCols+` FROM deletion_journal WHERE id = ?`, id))
}

// OpenJournal lists entries that are not completed, oldest first.
func (s *Store) OpenJournal(ctx context.Context) ([]JournalEntry, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+journalCols+` FROM deletion_journal WHERE completed_at IS NULL ORDER BY purge_after`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEntry
	for rows.Next() {
		e, err := scanJournal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// SetWorkspaceStatus marks a workspace active or deleting. A deleting
// workspace is invisible to every access path (Role requires 'active').
func (s *Store) SetWorkspaceStatus(ctx context.Context, q Q, id, status string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET status = ? WHERE id = ?`, status, id)
	return err
}

// IdeasOfWorkspace lists all registry entries of a workspace, any status.
func (s *Store) IdeasOfWorkspace(ctx context.Context, q Q, workspaceID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM idea_registry WHERE workspace_id = ?`, workspaceID)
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

// PurgeWorkspace deletes every database row of a workspace: index, ACLs,
// registry, operations, invitations, memberships, grant targets and the
// workspace itself. Repositories are removed by the caller first. The audit
// log keeps its pseudonymous entries.
func (s *Store) PurgeWorkspace(ctx context.Context, workspaceID string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		for _, stmt := range []string{
			`DELETE FROM documents_index WHERE workspace_id = ?`,
			`DELETE FROM relations_index WHERE workspace_id = ?`,
			`DELETE FROM ideas_index WHERE workspace_id = ?`,
			`DELETE FROM idea_access WHERE workspace_id = ?`,
			`DELETE FROM operations WHERE workspace_id = ?`,
			`DELETE FROM idea_registry WHERE workspace_id = ?`,
			`DELETE FROM invitations WHERE workspace_id = ?`,
			`DELETE FROM oauth_grant_targets WHERE workspace_id = ?`,
			`DELETE FROM workspace_members WHERE workspace_id = ?`,
			`DELETE FROM export_jobs WHERE workspace_id = ? AND kind IN ('workspace', 'idea_bundle', 'idea_zip')`,
			`DELETE FROM workspaces WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, stmt, workspaceID); err != nil {
				return err
			}
		}
		return nil
	})
}

// AnonymizeUser removes every personal datum of an account and keeps an
// anonymous tombstone row, because team ideas and operations still refer
// to the ID. The address becomes free for a new registration.
func (s *Store) AnonymizeUser(ctx context.Context, userID string, at time.Time) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var email string
		if err := tx.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, userID).Scan(&email); err != nil {
			return notFound(err)
		}
		for _, stmt := range []string{
			`DELETE FROM sessions WHERE user_id = ?`,
			`DELETE FROM user_tokens WHERE user_id = ?`,
			`DELETE FROM user_mfa WHERE user_id = ?`,
			`DELETE FROM mfa_recovery_codes WHERE user_id = ?`,
			`DELETE FROM oauth_consent_requests WHERE user_id = ?`,
			`DELETE FROM oauth_grants WHERE user_id = ?`,
			`DELETE FROM idea_access WHERE user_id = ?`,
			`DELETE FROM workspace_members WHERE user_id = ?`,
			`DELETE FROM export_jobs WHERE user_id = ?`,
			`DELETE FROM invitations WHERE invited_by = ? AND accepted_at IS NULL`,
			`DELETE FROM auth_failures WHERE account = ?`,
		} {
			if _, err := tx.ExecContext(ctx, stmt, userID); err != nil {
				return err
			}
		}
		for _, stmt := range []string{
			`DELETE FROM invitations WHERE email = ? AND accepted_at IS NULL`,
			`DELETE FROM mail_events WHERE recipient = ?`,
			`DELETE FROM auth_failures WHERE account = ?`,
		} {
			if _, err := tx.ExecContext(ctx, stmt, email); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE users SET email = ?, name = '', password_hash = '', locale = '', status = 'deleting',
			last_login_at = NULL, updated_at = ?, deleted_at = ? WHERE id = ?`,
			"deleted+"+userID+"@deleted.invalid", TS(at), TS(at), userID)
		return err
	})
}

// UserDeleted reports whether an account was purged.
func (s *Store) UserDeleted(ctx context.Context, userID string) bool {
	var at sql.NullString
	err := s.DB.R.QueryRowContext(ctx, `SELECT deleted_at FROM users WHERE id = ?`, userID).Scan(&at)
	return err == nil && at.Valid
}

// SoleOwnedTeams lists the team workspaces in which userID is the only
// owner, with the number of other members.
func (s *Store) SoleOwnedTeams(ctx context.Context, q Q, userID string) ([]Membership, []int, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+wsCols+`, m.role,
		(SELECT count(*) FROM workspace_members o WHERE o.workspace_id = w.id AND o.user_id != m.user_id)
		FROM workspace_members m JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.user_id = ? AND m.role = 'owner' AND w.type = 'team' AND w.status = 'active'
		AND (SELECT count(*) FROM workspace_members o WHERE o.workspace_id = w.id AND o.role = 'owner') = 1
		ORDER BY w.name COLLATE NOCASE`, userID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []Membership
	var others []int
	for rows.Next() {
		var m Membership
		var n int
		w, err := scanWorkspace(rows, &m.Role, &n)
		if err != nil {
			return nil, nil, err
		}
		m.Workspace = *w
		out = append(out, m)
		others = append(others, n)
	}
	return out, others, rows.Err()
}

// PrunePendingUsers deletes unverified accounts created before cutoff.
// They own nothing: no workspace, no grant (docs/en/security.md).
func (s *Store) PrunePendingUsers(ctx context.Context, cutoff time.Time) (int64, error) {
	r, err := s.DB.W.ExecContext(ctx, `DELETE FROM users WHERE status = 'pending' AND created_at < ?
		AND NOT EXISTS (SELECT 1 FROM workspace_members m WHERE m.user_id = users.id)
		AND NOT EXISTS (SELECT 1 FROM idea_registry r WHERE r.created_by = users.id)
		AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.actor_user_id = users.id)`, TS(cutoff))
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// SetWorkspaceQuota sets quota overrides; nil leaves a value, -1 resets it
// to the instance default (NULL).
func (s *Store) SetWorkspaceQuota(ctx context.Context, workspaceID string, maxIdeas, maxStorage *int64) error {
	val := func(v *int64) any {
		if *v < 0 {
			return nil
		}
		return *v
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if maxIdeas != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET max_ideas = ? WHERE id = ?`, val(maxIdeas), workspaceID); err != nil {
				return err
			}
		}
		if maxStorage != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET max_storage_bytes = ? WHERE id = ?`, val(maxStorage), workspaceID); err != nil {
				return err
			}
		}
		return nil
	})
}
