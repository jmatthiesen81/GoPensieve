package store

import (
	"context"
	"database/sql"
	"time"
)

// Session is a browser session.
type Session struct {
	TokenHash  string
	ID         string
	UserID     string
	CSRFToken  string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	IP         string
	UserAgent  string
	RevokedAt  time.Time
	MFAPending bool
}

const sessCols = `token_hash, id, user_id, csrf_token, created_at, last_seen_at, expires_at, ip, user_agent, revoked_at, mfa_pending`

func scanSession(row interface{ Scan(...any) error }) (*Session, error) {
	var s Session
	var created, seen, exp string
	var revoked sql.NullString
	var pending int
	if err := row.Scan(&s.TokenHash, &s.ID, &s.UserID, &s.CSRFToken, &created, &seen, &exp, &s.IP, &s.UserAgent, &revoked, &pending); err != nil {
		return nil, notFound(err)
	}
	s.CreatedAt, s.LastSeenAt, s.ExpiresAt, s.RevokedAt = parseTS(created), parseTS(seen), parseTS(exp), parseNullTS(revoked)
	s.MFAPending = pending == 1
	return &s, nil
}

// CreateSession stores a new session.
func (s *Store) CreateSession(ctx context.Context, x *Session) error {
	_, err := s.DB.W.ExecContext(ctx, `INSERT INTO sessions (token_hash, id, user_id, csrf_token, created_at, last_seen_at, expires_at, ip, user_agent, mfa_pending)
		VALUES (?,?,?,?,?,?,?,?,?,?)`, x.TokenHash, x.ID, x.UserID, x.CSRFToken, TS(x.CreatedAt), TS(x.LastSeenAt), TS(x.ExpiresAt), x.IP, x.UserAgent, boolInt(x.MFAPending))
	return err
}

// SessionByHash loads a session by token hash.
func (s *Store) SessionByHash(ctx context.Context, hash string) (*Session, error) {
	return scanSession(s.DB.R.QueryRowContext(ctx, `SELECT `+sessCols+` FROM sessions WHERE token_hash = ?`, hash))
}

// TouchSession records activity.
func (s *Store) TouchSession(ctx context.Context, hash string, at time.Time) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`, TS(at), hash)
	return err
}

// UserSessions lists the active sessions of a user, newest activity first.
func (s *Store) UserSessions(ctx context.Context, userID string, now time.Time) ([]Session, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+sessCols+` FROM sessions WHERE user_id = ? AND revoked_at IS NULL AND expires_at > ?
		ORDER BY last_seen_at DESC`, userID, TS(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// RevokeSessions revokes sessions of a user: one by id, all except one, or
// all (id and except empty).
func (s *Store) RevokeSessions(ctx context.Context, userID, id, exceptHash string) error {
	q := `UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`
	args := []any{TS(s.Now()), userID}
	if id != "" {
		q += ` AND id = ?`
		args = append(args, id)
	}
	if exceptHash != "" {
		q += ` AND token_hash != ?`
		args = append(args, exceptHash)
	}
	_, err := s.DB.W.ExecContext(ctx, q, args...)
	return err
}

// RevokeSessionByHash ends one session (logout).
func (s *Store) RevokeSessionByHash(ctx context.Context, hash string) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE sessions SET revoked_at = COALESCE(revoked_at, ?) WHERE token_hash = ?`, TS(s.Now()), hash)
	return err
}

// SetLastLogin records a successful login.
func (s *Store) SetLastLogin(ctx context.Context, userID string, at time.Time) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, TS(at), userID)
	return err
}
