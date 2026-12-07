package store

import (
	"context"
	"database/sql"
	"time"
)

// RecordAuthFailure stores a failed attempt.
func (s *Store) RecordAuthFailure(ctx context.Context, kind, account, ip string, at time.Time) error {
	_, err := s.DB.W.ExecContext(ctx, `INSERT INTO auth_failures (kind, account, ip, at) VALUES (?,?,?,?)`, kind, account, ip, TS(at))
	return err
}

// AuthFailures counts failures since t for an account and, if ip is set,
// only from that address. It also returns the time of the last failure.
func (s *Store) AuthFailures(ctx context.Context, kind, account, ip string, since time.Time) (int, time.Time, error) {
	q := `SELECT COUNT(*), MAX(at) FROM auth_failures WHERE kind = ? AND account = ? AND at > ?`
	args := []any{kind, account, TS(since)}
	if ip != "" {
		q += ` AND ip = ?`
		args = append(args, ip)
	}
	var n int
	var last sql.NullString
	err := s.DB.R.QueryRowContext(ctx, q, args...).Scan(&n, &last)
	return n, parseNullTS(last), err
}

// ClearAuthFailures removes the failures of an account from one address
// after a successful attempt.
func (s *Store) ClearAuthFailures(ctx context.Context, kind, account, ip string) error {
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM auth_failures WHERE kind = ? AND account = ? AND ip = ?`, kind, account, ip)
	return err
}

// PruneAuthFailures deletes failures older than t.
func (s *Store) PruneAuthFailures(ctx context.Context, t time.Time) error {
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM auth_failures WHERE at < ?`, TS(t))
	return err
}

// SuspiciousAccount is an account with many failed attempts.
type SuspiciousAccount struct {
	Kind     string
	Account  string
	Failures int
	IPs      int
	Last     time.Time
}

// SuspiciousAccounts lists accounts with at least min failures since t.
func (s *Store) SuspiciousAccounts(ctx context.Context, since time.Time, min int) ([]SuspiciousAccount, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT kind, account, COUNT(*), COUNT(DISTINCT ip), MAX(at) FROM auth_failures
		WHERE at > ? GROUP BY kind, account HAVING COUNT(*) >= ? ORDER BY COUNT(*) DESC LIMIT 50`, TS(since), min)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SuspiciousAccount
	for rows.Next() {
		var a SuspiciousAccount
		var last string
		if err := rows.Scan(&a.Kind, &a.Account, &a.Failures, &a.IPs, &last); err != nil {
			return nil, err
		}
		a.Last = parseTS(last)
		out = append(out, a)
	}
	return out, rows.Err()
}
