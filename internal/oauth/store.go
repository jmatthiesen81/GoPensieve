package oauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gopensieve/internal/storage/sqlitedb"
)

// Client is a registered OAuth client.
type Client struct {
	ID              string
	Kind            string // dcr | cimd
	Name            string
	URI             string
	RedirectURIs    []string
	GrantTypes      []string
	TokenAuthMethod string
	SecretHash      string
	CreatedAt       time.Time
	FetchedAt       time.Time
}

// Public reports whether the client authenticates without a secret.
func (c *Client) Public() bool { return c.TokenAuthMethod == "none" }

// AllowsRefresh reports whether the client may receive refresh tokens.
func (c *Client) AllowsRefresh() bool {
	for _, g := range c.GrantTypes {
		if g == "refresh_token" {
			return true
		}
	}
	return false
}

// Grant is a user's authorization of a client.
type Grant struct {
	ID         string
	UserID     string
	ClientID   string
	Scopes     []string
	Resource   string
	Workspaces []string
	CreatedAt  time.Time
	RevokedAt  time.Time
}

type store struct {
	db  *sqlitedb.DB
	now func() time.Time
}

const tsFormat = time.RFC3339Nano

func ts(t time.Time) string { return t.UTC().Format(tsFormat) }

func parseTS(s sql.NullString) time.Time {
	if !s.Valid {
		return time.Time{}
	}
	t, _ := time.Parse(tsFormat, s.String)
	return t
}

var errNotFound = errors.New("not found")

func (s *store) saveClient(ctx context.Context, c *Client) error {
	ru, _ := json.Marshal(c.RedirectURIs)
	gt, _ := json.Marshal(c.GrantTypes)
	var secret, fetched any
	if c.SecretHash != "" {
		secret = c.SecretHash
	}
	if !c.FetchedAt.IsZero() {
		fetched = ts(c.FetchedAt)
	}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO oauth_clients
		(client_id, kind, name, client_uri, redirect_uris, grant_types, token_auth_method, secret_hash, created_at, fetched_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (client_id) DO UPDATE SET name = excluded.name, client_uri = excluded.client_uri,
			redirect_uris = excluded.redirect_uris, grant_types = excluded.grant_types,
			token_auth_method = excluded.token_auth_method, fetched_at = excluded.fetched_at`,
		c.ID, c.Kind, c.Name, c.URI, string(ru), string(gt), c.TokenAuthMethod, secret, ts(c.CreatedAt), fetched)
	return err
}

func (s *store) client(ctx context.Context, id string) (*Client, error) {
	var c Client
	var ru, gt string
	var secret, created, fetched sql.NullString
	err := s.db.R.QueryRowContext(ctx, `SELECT client_id, kind, name, client_uri, redirect_uris, grant_types,
		token_auth_method, secret_hash, created_at, fetched_at FROM oauth_clients WHERE client_id = ?`, id).
		Scan(&c.ID, &c.Kind, &c.Name, &c.URI, &ru, &gt, &c.TokenAuthMethod, &secret, &created, &fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(ru), &c.RedirectURIs)
	_ = json.Unmarshal([]byte(gt), &c.GrantTypes)
	c.SecretHash = secret.String
	c.CreatedAt = parseTS(created)
	c.FetchedAt = parseTS(fetched)
	return &c, nil
}

func (s *store) saveConsent(ctx context.Context, tokenHash, userID, clientID string, params []byte, exp time.Time) error {
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO oauth_consent_requests (token_hash, user_id, client_id, params, expires_at)
		VALUES (?,?,?,?,?)`, tokenHash, userID, clientID, string(params), ts(exp))
	return err
}

// takeConsent returns and deletes a pending consent request (single use).
func (s *store) takeConsent(ctx context.Context, tokenHash, userID string) ([]byte, error) {
	tx, err := s.db.W.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var params string
	var exp sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT params, expires_at FROM oauth_consent_requests WHERE token_hash = ? AND user_id = ?`,
		tokenHash, userID).Scan(&params, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_consent_requests WHERE token_hash = ? OR expires_at < ?`,
		tokenHash, ts(s.now())); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if parseTS(exp).Before(s.now()) {
		return nil, errNotFound
	}
	return []byte(params), nil
}

// createGrantWithCode stores a grant, its workspace targets and the code.
func (s *store) createGrantWithCode(ctx context.Context, g *Grant, codeHash, redirectURI, challenge string, codeExp time.Time) error {
	tx, err := s.db.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO oauth_grants (id, user_id, client_id, scopes, resource, created_at)
		VALUES (?,?,?,?,?,?)`, g.ID, g.UserID, g.ClientID, strings.Join(g.Scopes, " "), g.Resource, ts(g.CreatedAt)); err != nil {
		return err
	}
	for _, w := range g.Workspaces {
		if _, err := tx.ExecContext(ctx, `INSERT INTO oauth_grant_targets (grant_id, workspace_id) VALUES (?,?)`, g.ID, w); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO oauth_codes (code_hash, grant_id, redirect_uri, code_challenge, expires_at)
		VALUES (?,?,?,?,?)`, codeHash, g.ID, redirectURI, challenge, ts(codeExp)); err != nil {
		return err
	}
	return tx.Commit()
}

type codeRecord struct {
	grant       *Grant
	redirectURI string
	challenge   string
	expires     time.Time
	alreadyUsed bool
}

// useCode marks a code as used and returns it. A second use reports
// alreadyUsed so that the caller can revoke the grant (RFC 6749 4.1.2).
func (s *store) useCode(ctx context.Context, codeHash string) (*codeRecord, error) {
	tx, err := s.db.W.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var rec codeRecord
	var grantID string
	var exp, used sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT grant_id, redirect_uri, code_challenge, expires_at, used_at FROM oauth_codes WHERE code_hash = ?`,
		codeHash).Scan(&grantID, &rec.redirectURI, &rec.challenge, &exp, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	rec.expires = parseTS(exp)
	rec.alreadyUsed = used.Valid
	if !rec.alreadyUsed {
		if _, err := tx.ExecContext(ctx, `UPDATE oauth_codes SET used_at = ? WHERE code_hash = ?`, ts(s.now()), codeHash); err != nil {
			return nil, err
		}
	}
	if rec.grant, err = loadGrant(ctx, tx, grantID); err != nil {
		return nil, err
	}
	return &rec, tx.Commit()
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func loadGrant(ctx context.Context, q querier, id string) (*Grant, error) {
	var g Grant
	var scopes string
	var created, revoked sql.NullString
	err := q.QueryRowContext(ctx, `SELECT id, user_id, client_id, scopes, resource, created_at, revoked_at FROM oauth_grants WHERE id = ?`, id).
		Scan(&g.ID, &g.UserID, &g.ClientID, &scopes, &g.Resource, &created, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	g.Scopes = strings.Fields(scopes)
	g.CreatedAt = parseTS(created)
	g.RevokedAt = parseTS(revoked)
	rows, err := q.QueryContext(ctx, `SELECT workspace_id FROM oauth_grant_targets WHERE grant_id = ? ORDER BY workspace_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err != nil {
			return nil, err
		}
		g.Workspaces = append(g.Workspaces, w)
	}
	return &g, rows.Err()
}

func (s *store) saveToken(ctx context.Context, hash, grantID, kind string, exp time.Time) error {
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO oauth_tokens (token_hash, grant_id, kind, created_at, expires_at) VALUES (?,?,?,?,?)`,
		hash, grantID, kind, ts(s.now()), ts(exp))
	return err
}

type tokenRecord struct {
	grant   *Grant
	kind    string
	expires time.Time
	rotated bool
	revoked bool
}

func (s *store) token(ctx context.Context, hash string) (*tokenRecord, error) {
	var rec tokenRecord
	var grantID string
	var exp, rotated, revoked sql.NullString
	err := s.db.R.QueryRowContext(ctx, `SELECT grant_id, kind, expires_at, rotated_at, revoked_at FROM oauth_tokens WHERE token_hash = ?`, hash).
		Scan(&grantID, &rec.kind, &exp, &rotated, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	rec.expires, rec.rotated, rec.revoked = parseTS(exp), rotated.Valid, revoked.Valid
	if rec.grant, err = loadGrant(ctx, s.db.R, grantID); err != nil {
		return nil, err
	}
	return &rec, nil
}

// rotateRefresh marks a refresh token as exchanged. It returns false if the
// token was already rotated or revoked (reuse).
func (s *store) rotateRefresh(ctx context.Context, hash string) (bool, error) {
	res, err := s.db.W.ExecContext(ctx, `UPDATE oauth_tokens SET rotated_at = ?
		WHERE token_hash = ? AND kind = 'refresh' AND rotated_at IS NULL AND revoked_at IS NULL`, ts(s.now()), hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// revokeGrant ends a grant and all of its tokens immediately.
func (s *store) revokeGrant(ctx context.Context, grantID string) error {
	tx, err := s.db.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := ts(s.now())
	if _, err := tx.ExecContext(ctx, `UPDATE oauth_grants SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?`, now, grantID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE oauth_tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE grant_id = ?`, now, grantID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) revokeToken(ctx context.Context, hash string) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE oauth_tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE token_hash = ?`, ts(s.now()), hash)
	return err
}

func (s *store) touchGrant(ctx context.Context, grantID string) {
	_, _ = s.db.W.ExecContext(ctx, `UPDATE oauth_grants SET last_used_at = ? WHERE id = ?`, ts(s.now()), grantID)
}

// GrantSummary describes an active grant for the account page.
type GrantSummary struct {
	ID         string
	ClientID   string
	ClientName string
	ClientURI  string
	Scopes     []string
	Workspaces []string
	CreatedAt  time.Time
	LastUsedAt time.Time
}

func (s *store) userGrants(ctx context.Context, userID string) ([]GrantSummary, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT g.id, g.client_id, c.name, c.client_uri, g.scopes, g.created_at, g.last_used_at
		FROM oauth_grants g JOIN oauth_clients c ON c.client_id = g.client_id
		WHERE g.user_id = ? AND g.revoked_at IS NULL
		  AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.revoked_at IS NULL AND t.expires_at > ?)
		ORDER BY COALESCE(g.last_used_at, g.created_at) DESC`, userID, ts(s.now()))
	if err != nil {
		return nil, err
	}
	var out []GrantSummary
	for rows.Next() {
		var g GrantSummary
		var scopes string
		var created, used sql.NullString
		if err := rows.Scan(&g.ID, &g.ClientID, &g.ClientName, &g.ClientURI, &scopes, &created, &used); err != nil {
			rows.Close()
			return nil, err
		}
		g.Scopes, g.CreatedAt, g.LastUsedAt = strings.Fields(scopes), parseTS(created), parseTS(used)
		out = append(out, g)
	}
	rows.Close()
	for i := range out {
		full, err := loadGrant(ctx, s.db.R, out[i].ID)
		if err == nil {
			out[i].Workspaces = full.Workspaces
		}
	}
	return out, rows.Err()
}

// grantOwner returns the user of a grant.
func (s *store) grantOwner(ctx context.Context, grantID string) (string, error) {
	var u string
	err := s.db.R.QueryRowContext(ctx, `SELECT user_id FROM oauth_grants WHERE id = ?`, grantID).Scan(&u)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	return u, err
}

func (s *store) revokeUserGrants(ctx context.Context, userID string) error {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id FROM oauth_grants WHERE user_id = ? AND revoked_at IS NULL`, userID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := s.revokeGrant(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
