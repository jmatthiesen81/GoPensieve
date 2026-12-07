package store

import (
	"context"
	"database/sql"
	"time"
)

// CreateUserToken stores a one-time token hash.
func (s *Store) CreateUserToken(ctx context.Context, hash, userID, purpose, email string, exp time.Time) error {
	_, err := s.DB.W.ExecContext(ctx, `INSERT INTO user_tokens (token_hash, user_id, purpose, email, created_at, expires_at)
		VALUES (?,?,?,?,?,?)`, hash, userID, purpose, email, TS(s.Now()), TS(exp))
	return err
}

// TakeUserToken consumes a valid, unused, unexpired token and returns the
// user id and the email it was sent to.
func (s *Store) TakeUserToken(ctx context.Context, hash, purpose string) (userID, email string, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		var exp string
		var used sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT user_id, email, expires_at, used_at FROM user_tokens WHERE token_hash = ? AND purpose = ?`,
			hash, purpose).Scan(&userID, &email, &exp, &used); err != nil {
			return notFound(err)
		}
		if used.Valid || parseTS(exp).Before(s.Now()) {
			return ErrNotFound
		}
		_, err := tx.ExecContext(ctx, `UPDATE user_tokens SET used_at = ? WHERE token_hash = ?`, TS(s.Now()), hash)
		return err
	})
	return userID, email, err
}

// PeekUserToken checks a token without consuming it (to show a form).
func (s *Store) PeekUserToken(ctx context.Context, hash, purpose string) (string, error) {
	var userID, exp string
	var used sql.NullString
	err := s.DB.R.QueryRowContext(ctx, `SELECT user_id, expires_at, used_at FROM user_tokens WHERE token_hash = ? AND purpose = ?`,
		hash, purpose).Scan(&userID, &exp, &used)
	if err != nil {
		return "", notFound(err)
	}
	if used.Valid || parseTS(exp).Before(s.Now()) {
		return "", ErrNotFound
	}
	return userID, nil
}

// InvalidateUserTokens marks all open tokens of a purpose as used.
func (s *Store) InvalidateUserTokens(ctx context.Context, q Q, userID, purpose string) error {
	_, err := q.ExecContext(ctx, `UPDATE user_tokens SET used_at = ? WHERE user_id = ? AND purpose = ? AND used_at IS NULL`,
		TS(s.Now()), userID, purpose)
	return err
}

// Invitation to the instance or a workspace.
type Invitation struct {
	ID          string
	TokenHash   string
	Email       string
	WorkspaceID string
	Role        string
	InvitedBy   string
	InviterName string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	AcceptedAt  time.Time
	RevokedAt   time.Time
}

const invCols = `i.id, i.token_hash, i.email, COALESCE(i.workspace_id,''), COALESCE(i.role,''), i.invited_by, u.name,
	i.created_at, i.expires_at, i.accepted_at, i.revoked_at`

func scanInvitation(row interface{ Scan(...any) error }) (*Invitation, error) {
	var x Invitation
	var created, exp string
	var acc, rev sql.NullString
	if err := row.Scan(&x.ID, &x.TokenHash, &x.Email, &x.WorkspaceID, &x.Role, &x.InvitedBy, &x.InviterName, &created, &exp, &acc, &rev); err != nil {
		return nil, notFound(err)
	}
	x.CreatedAt, x.ExpiresAt, x.AcceptedAt, x.RevokedAt = parseTS(created), parseTS(exp), parseNullTS(acc), parseNullTS(rev)
	return &x, nil
}

// CreateInvitation stores an invitation.
func (s *Store) CreateInvitation(ctx context.Context, x *Invitation) error {
	_, err := s.DB.W.ExecContext(ctx, `INSERT INTO invitations (id, token_hash, email, workspace_id, role, invited_by, created_at, expires_at)
		VALUES (?,?,?,?,?,?,?,?)`, x.ID, x.TokenHash, x.Email, nullStr(x.WorkspaceID), nullStr(x.Role), x.InvitedBy, TS(x.CreatedAt), TS(x.ExpiresAt))
	return err
}

// InvitationByHash loads an invitation by token hash.
func (s *Store) InvitationByHash(ctx context.Context, q Q, hash string) (*Invitation, error) {
	return scanInvitation(q.QueryRowContext(ctx, `SELECT `+invCols+` FROM invitations i JOIN users u ON u.id = i.invited_by WHERE i.token_hash = ?`, hash))
}

// OpenInvitations lists pending invitations of a workspace ("" = instance).
func (s *Store) OpenInvitations(ctx context.Context, workspaceID string) ([]Invitation, error) {
	q := `SELECT ` + invCols + ` FROM invitations i JOIN users u ON u.id = i.invited_by
		WHERE i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > ? AND `
	args := []any{TS(s.Now())}
	if workspaceID == "" {
		q += `i.workspace_id IS NULL`
	} else {
		q += `i.workspace_id = ?`
		args = append(args, workspaceID)
	}
	rows, err := s.DB.R.QueryContext(ctx, q+` ORDER BY i.created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Invitation
	for rows.Next() {
		x, err := scanInvitation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// AcceptInvitation marks an invitation as used (single use).
func (s *Store) AcceptInvitation(ctx context.Context, q Q, id, userID string) error {
	res, err := q.ExecContext(ctx, `UPDATE invitations SET accepted_at = ?, accepted_by = ? WHERE id = ? AND accepted_at IS NULL AND revoked_at IS NULL`,
		TS(s.Now()), userID, id)
	return affected(res, err)
}

// RevokeInvitation withdraws an invitation of a workspace ("" = instance).
func (s *Store) RevokeInvitation(ctx context.Context, workspaceID, id string) error {
	q := `UPDATE invitations SET revoked_at = ? WHERE id = ? AND accepted_at IS NULL AND revoked_at IS NULL AND `
	args := []any{TS(s.Now()), id}
	if workspaceID == "" {
		q += `workspace_id IS NULL`
	} else {
		q += `workspace_id = ?`
		args = append(args, workspaceID)
	}
	res, err := s.DB.W.ExecContext(ctx, q, args...)
	return affected(res, err)
}

// MFA is the TOTP state of a user.
type MFA struct {
	SecretEnc string
	Enabled   bool
	LastStep  int64
}

// UserMFA loads the MFA state; ErrNotFound if none.
func (s *Store) UserMFA(ctx context.Context, userID string) (*MFA, error) {
	var m MFA
	var enabled sql.NullString
	err := s.DB.R.QueryRowContext(ctx, `SELECT secret_enc, enabled_at, last_step FROM user_mfa WHERE user_id = ?`, userID).
		Scan(&m.SecretEnc, &enabled, &m.LastStep)
	if err != nil {
		return nil, notFound(err)
	}
	m.Enabled = enabled.Valid
	return &m, nil
}

// SetMFASecret starts (or restarts) an unconfirmed setup.
func (s *Store) SetMFASecret(ctx context.Context, userID, secretEnc string) error {
	_, err := s.DB.W.ExecContext(ctx, `INSERT INTO user_mfa (user_id, secret_enc) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET secret_enc = excluded.secret_enc, enabled_at = NULL, last_step = 0
		WHERE user_mfa.enabled_at IS NULL`, userID, secretEnc)
	return err
}

// EnableMFA confirms the setup and stores recovery code hashes.
func (s *Store) EnableMFA(ctx context.Context, userID string, step int64, codeHashes []string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE user_mfa SET enabled_at = ?, last_step = ? WHERE user_id = ? AND enabled_at IS NULL`,
			TS(s.Now()), step, userID)
		if err := affected(res, err); err != nil {
			return err
		}
		return replaceCodes(ctx, tx, userID, codeHashes)
	})
}

func replaceCodes(ctx context.Context, tx *sql.Tx, userID string, hashes []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mfa_recovery_codes (user_id, code_hash) VALUES (?,?)`, userID, h); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceRecoveryCodes stores a new set of recovery codes.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes []string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error { return replaceCodes(ctx, tx, userID, hashes) })
}

// AdvanceMFAStep records an accepted TOTP step; false if it was not newer
// than the last accepted one (replay).
func (s *Store) AdvanceMFAStep(ctx context.Context, userID string, step int64) (bool, error) {
	res, err := s.DB.W.ExecContext(ctx, `UPDATE user_mfa SET last_step = ? WHERE user_id = ? AND last_step < ?`, step, userID, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// UseRecoveryCode consumes a recovery code.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, hash string) (bool, error) {
	res, err := s.DB.W.ExecContext(ctx, `UPDATE mfa_recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
		TS(s.Now()), userID, hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RecoveryCodesLeft counts unused recovery codes.
func (s *Store) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.DB.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM mfa_recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}

// DeleteMFA removes MFA (reset by an admin or disabled by the user).
func (s *Store) DeleteMFA(ctx context.Context, userID string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM user_mfa WHERE user_id = ?`, userID)
		return err
	})
}

// RecordMail logs a sent mail for throttling.
func (s *Store) RecordMail(ctx context.Context, recipient, kind string) error {
	_, err := s.DB.W.ExecContext(ctx, `INSERT INTO mail_events (recipient, kind, sent_at) VALUES (?,?,?)`, recipient, kind, TS(s.Now()))
	return err
}

// MailsSince counts mails of a kind to a recipient since t ("" kind = all).
func (s *Store) MailsSince(ctx context.Context, recipient, kind string, t time.Time) (int, error) {
	q := `SELECT COUNT(*) FROM mail_events WHERE recipient = ? AND sent_at > ?`
	args := []any{recipient, TS(t)}
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	var n int
	err := s.DB.R.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// MailsTotalSince counts all mails since t (instance-wide limit).
func (s *Store) MailsTotalSince(ctx context.Context, t time.Time) (int, error) {
	var n int
	err := s.DB.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM mail_events WHERE sent_at > ?`, TS(t)).Scan(&n)
	return n, err
}

// SetSessionMFADone upgrades a session after the second factor.
func (s *Store) SetSessionMFADone(ctx context.Context, hash string) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE sessions SET mfa_pending = 0 WHERE token_hash = ?`, hash)
	return err
}

// SetUserProfile changes name and preferred language.
func (s *Store) SetUserProfile(ctx context.Context, userID, name, locale string) error {
	res, err := s.DB.W.ExecContext(ctx, `UPDATE users SET name = ?, locale = ?, updated_at = ? WHERE id = ?`, name, locale, TS(s.Now()), userID)
	return affected(res, err)
}
