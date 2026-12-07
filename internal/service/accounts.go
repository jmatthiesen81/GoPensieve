package service

import (
	"context"
	"database/sql"
	"errors"
	"gopensieve/internal/apperr"
	"net/mail"
	"strings"

	"golang.org/x/text/unicode/norm"

	"gopensieve/internal/auth"
	"gopensieve/internal/domain"
	"gopensieve/internal/store"
)

// NormalizeEmail lower-cases and validates an email address, so that every
// account is unique regardless of spelling (docs/en/security.md).
func NormalizeEmail(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(norm.NFC.String(s)))
	if len(s) > 254 || strings.ContainsAny(s, " \t\r\n<>") {
		return "", apperr.New("email", "invalid email address")
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || !strings.Contains(s[strings.LastIndex(s, "@")+1:], ".") {
		return "", apperr.New("email", "invalid email address")
	}
	return s, nil
}

// NewAccount describes an account to create.
type NewAccount struct {
	Email    string
	Name     string
	Password string
	Admin    bool
	Locale   string
}

// ErrAdminExists is returned by BootstrapAdmin when an admin already exists.
var ErrAdminExists = errors.New("an active administrator already exists")

// BootstrapAdmin creates the first instance administrator (docs/en/security.md:
// one-time CLI bootstrap, no default credentials).
func (s *Service) BootstrapAdmin(ctx context.Context, a NewAccount) (*store.User, error) {
	var u *store.User
	err := s.st.Tx(ctx, func(tx *sql.Tx) error {
		n, err := s.st.CountActiveAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrAdminExists
		}
		a.Admin = true
		u, err = s.createActiveAccount(ctx, tx, a)
		return err
	})
	if err == nil {
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: u.ID, Action: "admin.bootstrap", Target: u.ID, Result: "ok"})
	}
	return u, err
}

// CreateAccount creates an active account with its personal workspace.
// Used by instance admins; self-registration (phase 2) adds verification.
func (s *Service) CreateAccount(ctx context.Context, a NewAccount) (*store.User, error) {
	var u *store.User
	err := s.st.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		u, err = s.createActiveAccount(ctx, tx, a)
		return err
	})
	return u, err
}

func (s *Service) createActiveAccount(ctx context.Context, tx *sql.Tx, a NewAccount) (*store.User, error) {
	email, err := NormalizeEmail(a.Email)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(a.Name)
	if name == "" || len([]rune(name)) > 100 {
		return nil, apperr.New("name_length", "name must have 1 to 100 characters")
	}
	if err := auth.CheckPolicy(a.Password); err != nil {
		return nil, apperr.New("password_policy", err.Error())
	}
	if err := s.checkUserLimit(ctx, tx); err != nil {
		return nil, err
	}
	hash, err := auth.Hash(a.Password, s.opt.PasswordParams)
	if err != nil {
		return nil, err
	}
	role := "member"
	if a.Admin {
		role = "admin"
	}
	u := &store.User{ID: domain.NewID(), Email: email, Name: name, PasswordHash: hash, Status: "pending",
		InstanceRole: role, Locale: a.Locale, CreatedAt: s.now()}
	if err := s.st.CreateUser(ctx, tx, u); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, apperr.New("account_exists", "an account with this email address already exists")
		}
		return nil, err
	}
	if err := s.activate(ctx, tx, u); err != nil {
		return nil, err
	}
	u.Status = "active"
	return u, nil
}

// activate sets an account active and creates its personal workspace. It is
// idempotent: a second call never creates a second workspace (AC-17).
func (s *Service) activate(ctx context.Context, tx *sql.Tx, u *store.User) error {
	if err := s.st.SetUserStatus(ctx, tx, u.ID, "active"); err != nil {
		return err
	}
	if _, err := s.st.PersonalWorkspace(ctx, tx, u.ID); err == nil {
		return nil
	}
	w := &store.Workspace{ID: domain.NewID(), Type: "personal", Name: "Personal", CreatedAt: s.now()}
	err := s.st.CreateWorkspace(ctx, tx, w, u.ID)
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}

// ActivateAccount activates a pending account (e.g. after email
// verification). Calling it again is harmless.
func (s *Service) ActivateAccount(ctx context.Context, userID string) error {
	return s.st.Tx(ctx, func(tx *sql.Tx) error {
		u, err := s.st.UserByID(ctx, tx, userID)
		if err != nil {
			return ErrNotFound
		}
		if u.Status == "locked" || u.Status == "deleting" {
			return ErrForbidden
		}
		return s.activate(ctx, tx, u)
	})
}

// ErrBadCredentials is the single, generic login error (docs/en/security.md).
var ErrBadCredentials = errors.New("invalid email address or password")

// Authenticate checks email and password. The response time does not reveal
// whether the account exists.
func (s *Service) Authenticate(ctx context.Context, email, password string) (*store.User, error) {
	norm, err := NormalizeEmail(email)
	if err != nil {
		auth.VerifyDummy(password)
		return nil, ErrBadCredentials
	}
	u, err := s.st.UserByEmail(ctx, s.st.DB.R, norm)
	if err != nil || u.PasswordHash == "" {
		auth.VerifyDummy(password)
		return nil, ErrBadCredentials
	}
	if auth.Verify(password, u.PasswordHash) != nil || u.Status != "active" {
		return nil, ErrBadCredentials
	}
	if auth.NeedsRehash(u.PasswordHash, s.opt.PasswordParams) {
		if h, err := auth.Hash(password, s.opt.PasswordParams); err == nil {
			_ = s.st.SetPasswordHash(ctx, s.st.DB.W, u.ID, h)
		}
	}
	return u, nil
}

// LockAccount blocks an account immediately; running writes are rejected
// before they are published (AC-21).
func (s *Service) LockAccount(ctx context.Context, adminID, userID string) error {
	admin, err := s.st.UserByID(ctx, s.st.DB.R, adminID)
	if err != nil || admin.InstanceRole != "admin" || admin.Status != "active" {
		return ErrForbidden
	}
	if adminID == userID {
		return apperr.New("lock_self", "you cannot lock your own account")
	}
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if err := s.st.SetUserStatus(ctx, s.st.DB.W, userID, "locked"); err != nil {
		return ErrNotFound
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: adminID, Action: "user.lock", Target: userID, Result: "ok"})
	return nil
}

// UserActive reports whether an account may be used (OAuth, sessions).
func (s *Service) UserActive(ctx context.Context, userID string) bool {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	return err == nil && u.Status == "active"
}

// User returns an account.
func (s *Service) User(ctx context.Context, userID string) (*store.User, error) {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil {
		return nil, ErrNotFound
	}
	return u, nil
}

// checkUserLimit enforces INSTANCE_MAX_USERS (docs/en/operations.md). Pending and
// active accounts count; purged accounts do not. Call it inside the write
// transaction that creates the account, so parallel registrations cannot
// exceed the limit.
func (s *Service) checkUserLimit(ctx context.Context, q store.Q) error {
	max := s.opt.Quota.InstanceMaxUsers
	if max <= 0 {
		return nil
	}
	n, err := s.st.CountUsers(ctx, q)
	if err != nil {
		return err
	}
	if n >= max {
		return apperr.New("instance_full", "this instance has reached its maximum number of accounts")
	}
	return nil
}
