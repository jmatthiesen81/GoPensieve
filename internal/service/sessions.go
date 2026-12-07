package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"time"

	"gopensieve/internal/store"
)

// Session lifetimes (docs/en/security.md).
const (
	SessionMaxAge   = 14 * 24 * time.Hour
	SessionIdleTime = 3 * 24 * time.Hour
)

// SessionInfo is a validated browser session.
type SessionInfo struct {
	ID        string
	UserID    string
	CSRFToken string
	TokenHash string
	// MFAPending: password ok, second factor still missing.
	MFAPending bool
	// MFASetupRequired: MFA_REQUIRED applies but MFA is not set up yet;
	// the session may only open the MFA setup.
	MFASetupRequired bool
}

// Full reports whether the session may use the application.
func (si *SessionInfo) Full() bool { return !si.MFAPending && !si.MFASetupRequired }

func randomString() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// Login checks credentials and creates a new session. A new token is issued
// on every login (session rotation). Errors are generic.
func (s *Service) Login(ctx context.Context, email, password, ip, userAgent string) (token string, info *SessionInfo, err error) {
	now := s.now()
	account := accountKey("login", email)
	if err := s.checkThrottle(ctx, "login", account, ip); err != nil {
		return "", nil, err
	}
	u, err := s.Authenticate(ctx, email, password)
	if err != nil {
		s.recordFailure(ctx, "login", account, ip)
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{Action: "login", Result: "failed", Detail: ip})
		return "", nil, ErrBadCredentials
	}
	s.clearFailures(ctx, "login", account, ip)
	token = randomString()
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	m, mErr := s.st.UserMFA(ctx, u.ID)
	pending := mErr == nil && m.Enabled
	x := &store.Session{TokenHash: hashToken(token), ID: randomString()[:16], UserID: u.ID, CSRFToken: randomString(),
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(SessionMaxAge), IP: ip, UserAgent: userAgent, MFAPending: pending}
	if err := s.st.CreateSession(ctx, x); err != nil {
		return "", nil, err
	}
	_ = s.st.SetLastLogin(ctx, u.ID, now)
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: u.ID, Action: "login", Result: "ok", Detail: ip})
	info = &SessionInfo{ID: x.ID, UserID: u.ID, CSRFToken: x.CSRFToken, TokenHash: x.TokenHash, MFAPending: pending}
	info.MFASetupRequired = !pending && s.mfaRequired(u)
	return token, info, nil
}

// Session validates a session token. Expired, idle, revoked sessions and
// sessions of inactive accounts are rejected.
func (s *Service) Session(ctx context.Context, token string) (*SessionInfo, error) {
	if token == "" || len(token) > 100 {
		return nil, ErrNotFound
	}
	hash := hashToken(token)
	x, err := s.st.SessionByHash(ctx, hash)
	if err != nil {
		return nil, ErrNotFound
	}
	now := s.now()
	if !x.RevokedAt.IsZero() || now.After(x.ExpiresAt) || now.Sub(x.LastSeenAt) > SessionIdleTime || !s.UserActive(ctx, x.UserID) {
		return nil, ErrNotFound
	}
	if x.MFAPending && now.Sub(x.CreatedAt) > 10*time.Minute {
		return nil, ErrNotFound // the second factor must follow promptly
	}
	if now.Sub(x.LastSeenAt) > time.Minute {
		_ = s.st.TouchSession(ctx, hash, now)
	}
	info := &SessionInfo{ID: x.ID, UserID: x.UserID, CSRFToken: x.CSRFToken, TokenHash: hash, MFAPending: x.MFAPending}
	if !x.MFAPending {
		if u, err := s.st.UserByID(ctx, s.st.DB.R, x.UserID); err == nil && s.mfaRequired(u) {
			m, err := s.st.UserMFA(ctx, x.UserID)
			info.MFASetupRequired = err != nil || !m.Enabled
		}
	}
	return info, nil
}

// Logout ends a session.
func (s *Service) Logout(ctx context.Context, token string) error {
	return s.st.RevokeSessionByHash(ctx, hashToken(token))
}

// Sessions lists the active sessions of a user.
func (s *Service) Sessions(ctx context.Context, userID string) ([]store.Session, error) {
	return s.st.UserSessions(ctx, userID, s.now())
}

// RevokeSession ends one of the caller's sessions, or all others with id "".
func (s *Service) RevokeSession(ctx context.Context, current *SessionInfo, id string) error {
	if id == "" {
		return s.st.RevokeSessions(ctx, current.UserID, "", current.TokenHash)
	}
	return s.st.RevokeSessions(ctx, current.UserID, id, "")
}
