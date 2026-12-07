package store

import (
	"context"
	"database/sql"
	"time"
)

// User is an account.
type User struct {
	ID           string
	Email        string
	Name         string
	PasswordHash string
	Status       string // pending | active | locked | deleting
	InstanceRole string // admin | member
	Locale       string
	CreatedAt    time.Time
	LastLoginAt  time.Time
}

const userCols = `id, email, name, password_hash, status, instance_role, locale, created_at, last_login_at`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	var created string
	var last sql.NullString
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.Status, &u.InstanceRole, &u.Locale, &created, &last); err != nil {
		return nil, notFound(err)
	}
	u.CreatedAt, u.LastLoginAt = parseTS(created), parseNullTS(last)
	return &u, nil
}

// CreateUser inserts a user. The email must already be normalized.
func (s *Store) CreateUser(ctx context.Context, q Q, u *User) error {
	now := TS(u.CreatedAt)
	_, err := q.ExecContext(ctx, `INSERT INTO users (id, email, name, password_hash, status, instance_role, locale, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, u.ID, u.Email, u.Name, u.PasswordHash, u.Status, u.InstanceRole, u.Locale, now, now)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// UserByID loads a user.
func (s *Store) UserByID(ctx context.Context, q Q, id string) (*User, error) {
	return scanUser(q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// UserByEmail loads a user by normalized email.
func (s *Store) UserByEmail(ctx context.Context, q Q, email string) (*User, error) {
	return scanUser(q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, email))
}

// Users lists all accounts that are not purged (instance administration).
func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+userCols+` FROM users WHERE deleted_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// CountUsers counts accounts that are not purged (INSTANCE_MAX_USERS).
func (s *Store) CountUsers(ctx context.Context, q Q) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE deleted_at IS NULL`).Scan(&n)
	return n, err
}

// CountActiveAdmins counts active instance administrators.
func (s *Store) CountActiveAdmins(ctx context.Context, q Q) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE instance_role = 'admin' AND status = 'active'`).Scan(&n)
	return n, err
}

// SetUserStatus changes the account status.
func (s *Store) SetUserStatus(ctx context.Context, q Q, id, status string) error {
	res, err := q.ExecContext(ctx, `UPDATE users SET status = ?, updated_at = ? WHERE id = ?`, status, TS(s.Now()), id)
	return affected(res, err)
}

// SetPasswordHash stores a new password hash.
func (s *Store) SetPasswordHash(ctx context.Context, q Q, id, hash string) error {
	res, err := q.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, TS(s.Now()), id)
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Workspace is a tenant.
type Workspace struct {
	ID              string
	Type            string // personal | team
	Name            string
	Status          string
	PersonalOwner   string
	MaxIdeas        sql.NullInt64
	MaxStorageBytes sql.NullInt64
	CreatedAt       time.Time
}

// Membership is a workspace with the role of one user.
type Membership struct {
	Workspace
	Role string
}

// CreateWorkspace inserts a workspace and its first owner.
func (s *Store) CreateWorkspace(ctx context.Context, q Q, w *Workspace, ownerID string) error {
	var personal any
	if w.Type == "personal" {
		personal = ownerID
	}
	_, err := q.ExecContext(ctx, `INSERT INTO workspaces (id, type, name, status, personal_owner, created_at) VALUES (?,?,?,?,?,?)`,
		w.ID, w.Type, w.Name, "active", personal, TS(w.CreatedAt))
	if isUnique(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role, joined_at) VALUES (?,?,?,?)`,
		w.ID, ownerID, "owner", TS(w.CreatedAt))
	return err
}

const wsCols = `w.id, w.type, w.name, w.status, COALESCE(w.personal_owner, ''), w.max_ideas, w.max_storage_bytes, w.created_at`

func scanWorkspace(row interface{ Scan(...any) error }, extra ...any) (*Workspace, error) {
	var w Workspace
	var created string
	dest := append([]any{&w.ID, &w.Type, &w.Name, &w.Status, &w.PersonalOwner, &w.MaxIdeas, &w.MaxStorageBytes, &created}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, notFound(err)
	}
	w.CreatedAt = parseTS(created)
	return &w, nil
}

// PersonalWorkspace returns the personal workspace of a user.
func (s *Store) PersonalWorkspace(ctx context.Context, q Q, userID string) (*Workspace, error) {
	return scanWorkspace(q.QueryRowContext(ctx, `SELECT `+wsCols+` FROM workspaces w WHERE w.personal_owner = ?`, userID))
}

// WorkspaceByID loads a workspace.
func (s *Store) WorkspaceByID(ctx context.Context, q Q, id string) (*Workspace, error) {
	return scanWorkspace(q.QueryRowContext(ctx, `SELECT `+wsCols+` FROM workspaces w WHERE w.id = ?`, id))
}

// Memberships lists the active workspaces of a user with roles; personal first.
func (s *Store) Memberships(ctx context.Context, q Q, userID string) ([]Membership, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+wsCols+`, m.role FROM workspace_members m
		JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.user_id = ? AND w.status = 'active'
		ORDER BY w.type = 'team', w.name COLLATE NOCASE`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Membership
	for rows.Next() {
		var m Membership
		w, err := scanWorkspace(rows, &m.Role)
		if err != nil {
			return nil, err
		}
		m.Workspace = *w
		out = append(out, m)
	}
	return out, rows.Err()
}

// Role returns the role of a user in an active workspace.
func (s *Store) Role(ctx context.Context, q Q, workspaceID, userID string) (string, error) {
	var role string
	err := q.QueryRowContext(ctx, `SELECT m.role FROM workspace_members m JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.workspace_id = ? AND m.user_id = ? AND w.status = 'active'`, workspaceID, userID).Scan(&role)
	return role, notFound(err)
}

// Member of a workspace.
type Member struct {
	User     User
	Role     string
	JoinedAt time.Time
}

// Members lists the members of a workspace.
func (s *Store) Members(ctx context.Context, q Q, workspaceID string) ([]Member, error) {
	rows, err := q.QueryContext(ctx, `SELECT u.id, u.email, u.name, u.password_hash, u.status, u.instance_role, u.locale, u.created_at, u.last_login_at,
		m.role, m.joined_at FROM workspace_members m JOIN users u ON u.id = m.user_id WHERE m.workspace_id = ?
		ORDER BY CASE m.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, u.name COLLATE NOCASE`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Member
	for rows.Next() {
		var m Member
		var created, joined string
		var last sql.NullString
		u := &m.User
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.Status, &u.InstanceRole, &u.Locale, &created, &last, &m.Role, &joined); err != nil {
			return nil, err
		}
		u.CreatedAt, u.LastLoginAt, m.JoinedAt = parseTS(created), parseNullTS(last), parseTS(joined)
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddMember adds a user to a workspace.
func (s *Store) AddMember(ctx context.Context, q Q, workspaceID, userID, role string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role, joined_at) VALUES (?,?,?,?)`,
		workspaceID, userID, role, TS(s.Now()))
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// SetRole changes a member's role.
func (s *Store) SetRole(ctx context.Context, q Q, workspaceID, userID, role string) error {
	res, err := q.ExecContext(ctx, `UPDATE workspace_members SET role = ? WHERE workspace_id = ? AND user_id = ?`, role, workspaceID, userID)
	return affected(res, err)
}

// RemoveMember removes a member.
// Concept permissions of the workspace and the workspace in the user's
// OAuth grants go with the membership: a later re-invitation never brings
// back old rights or makes an old token valid again (docs/en/security.md).
func (s *Store) RemoveMember(ctx context.Context, q Q, workspaceID, userID string) error {
	res, err := q.ExecContext(ctx, `DELETE FROM workspace_members WHERE workspace_id = ? AND user_id = ?`, workspaceID, userID)
	if err := affected(res, err); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM idea_access WHERE workspace_id = ? AND user_id = ?`, workspaceID, userID); err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `DELETE FROM oauth_grant_targets WHERE workspace_id = ?
		AND grant_id IN (SELECT id FROM oauth_grants WHERE user_id = ?)`, workspaceID, userID)
	return err
}

// CountOwners counts the owners of a workspace whose accounts are usable.
func (s *Store) CountOwners(ctx context.Context, q Q, workspaceID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_members m JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id = ? AND m.role = 'owner' AND u.status IN ('active', 'pending')`, workspaceID).Scan(&n)
	return n, err
}

// CountTeamWorkspacesOwned counts team workspaces a user owns.
func (s *Store) CountTeamWorkspacesOwned(ctx context.Context, q Q, userID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_members m JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.user_id = ? AND m.role = 'owner' AND w.type = 'team' AND w.status = 'active'`, userID).Scan(&n)
	return n, err
}

// AuditEntry is one security-relevant event (docs/en/security.md).
type AuditEntry struct {
	UserID, ClientID, Action, WorkspaceID, Target, Result, CommitID, Detail string
}

// Audit writes an audit log entry.
func (s *Store) Audit(ctx context.Context, q Q, e AuditEntry) error {
	_, err := q.ExecContext(ctx, `INSERT INTO audit_log (at, user_id, client_id, action, workspace_id, target, result, commit_id, detail)
		VALUES (?,?,?,?,?,?,?,?,?)`, TS(s.Now()), nullStr(e.UserID), nullStr(e.ClientID), e.Action, nullStr(e.WorkspaceID),
		nullStr(e.Target), e.Result, nullStr(e.CommitID), nullStr(e.Detail))
	return err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
