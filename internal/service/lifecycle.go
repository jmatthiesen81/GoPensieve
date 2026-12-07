package service

import (
	"context"
	"database/sql"
	"errors"
	"gopensieve/internal/apperr"
	"strings"
	"time"

	"gopensieve/internal/auth"
	"gopensieve/internal/domain"
	"gopensieve/internal/store"
)

// Notifier sends localized notification mails. Kinds: verify, reset,
// invite, instance_invite, account_exists, password_changed, mfa_reset.
type Notifier interface {
	Configured() bool
	Notify(ctx context.Context, kind, to, locale string, vars map[string]string) error
}

// Lifetimes of one-time tokens (docs/en/security.md).
const (
	VerifyTokenTTL = 48 * time.Hour
	ResetTokenTTL  = time.Hour
	InvitationTTL  = 7 * 24 * time.Hour
)

// Mail throttling (docs/en/security.md: cooldowns, limits per account and instance).
const (
	mailCooldown        = time.Minute
	mailPerHour         = 5
	mailInstancePerHour = 500
)

func (s *Service) link(path string) string { return strings.TrimRight(s.opt.BaseURL, "/") + path }

// notify sends a mail unless throttled. Throttled mails are dropped without
// telling the caller, so responses stay generic.
func (s *Service) notify(ctx context.Context, kind, to, locale string, vars map[string]string) error {
	if s.opt.Notifier == nil || !s.opt.Notifier.Configured() {
		return ErrMailUnavailable
	}
	if !s.mailAllowed(ctx, to, kind) {
		return nil
	}
	if err := s.opt.Notifier.Notify(ctx, kind, to, locale, vars); err != nil {
		s.log.Error("send mail", "kind", kind, "err", err) // never log the address or link
		return ErrMailUnavailable
	}
	return s.st.RecordMail(ctx, to, kind)
}

// mailAllowed applies the cooldown per recipient and kind and the hourly
// limits per recipient and instance.
func (s *Service) mailAllowed(ctx context.Context, to, kind string) bool {
	now := s.now()
	if n, _ := s.st.MailsSince(ctx, to, kind, now.Add(-mailCooldown)); n > 0 {
		s.log.Warn("mail throttled (cooldown)", "kind", kind)
		return false
	}
	if n, _ := s.st.MailsSince(ctx, to, "", now.Add(-time.Hour)); n >= mailPerHour {
		s.log.Warn("mail throttled (per recipient)", "kind", kind)
		return false
	}
	if n, _ := s.st.MailsTotalSince(ctx, now.Add(-time.Hour)); n >= mailInstancePerHour {
		s.log.Error("mail throttled (instance limit reached)", "kind", kind)
		return false
	}
	return true
}

// ErrMailUnavailable means a required mail could not be sent.
var ErrMailUnavailable = errors.New("mail delivery is not available")

// RegistrationMode returns the configured mode.
func (s *Service) RegistrationMode() string { return s.opt.RegistrationMode }

// RegisterRequest is the registration form.
type RegisterRequest struct {
	Email, Name, Password, Locale string
	InviteToken                   string
	IP                            string // client address, for the registration limit
}

// RegisterResult tells the web layer what to show.
type RegisterResult struct {
	// Activated is true if the account can sign in right away (invitation).
	Activated bool
	UserID    string
}

// Register creates an account according to the registration mode
// (docs/en/security.md). Without invitation in public mode, the response does not
// reveal whether the address is already registered.
func (s *Service) Register(ctx context.Context, r RegisterRequest) (*RegisterResult, error) {
	mode := s.opt.RegistrationMode
	if r.InviteToken != "" {
		return s.registerWithInvitation(ctx, r)
	}
	if mode != "public" {
		return nil, ErrForbidden
	}
	// At most 5 self-registrations per address and hour (docs/en/security.md).
	if ok, _ := s.registrations.allow(ipKey(r.IP), s.now()); !ok {
		return nil, ErrLimitExceeded
	}
	email, err := NormalizeEmail(r.Email)
	if err != nil {
		return nil, err
	}
	if err := auth.CheckPolicy(r.Password); err != nil {
		return nil, apperr.New("password_policy", err.Error())
	}
	name := strings.TrimSpace(r.Name)
	if name == "" || len([]rune(name)) > 100 {
		return nil, apperr.New("name_length", "name must have 1 to 100 characters")
	}
	if existing, err := s.st.UserByEmail(ctx, s.st.DB.R, email); err == nil {
		auth.VerifyDummy(r.Password)
		if existing.Status == "pending" {
			_ = s.sendVerification(ctx, existing) // a new link, same generic answer
			return &RegisterResult{}, nil
		}
		// Generic success; tell the owner of the address instead.
		_ = s.notify(ctx, "account_exists", email, existing.Locale, map[string]string{
			"name": existing.Name, "login": s.link("/login"), "reset": s.link("/password/forgot")})
		auth.VerifyDummy(r.Password)
		return &RegisterResult{}, nil
	}
	hash, err := auth.Hash(r.Password, s.opt.PasswordParams)
	if err != nil {
		return nil, err
	}
	u := &store.User{ID: domain.NewID(), Email: email, Name: name, PasswordHash: hash, Status: "pending",
		InstanceRole: "member", Locale: r.Locale, CreatedAt: s.now()}
	err = s.st.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.checkUserLimit(ctx, tx); err != nil {
			return err
		}
		return s.st.CreateUser(ctx, tx, u)
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return &RegisterResult{}, nil // concurrent registration, same generic answer
		}
		return nil, err
	}
	if err := s.sendVerification(ctx, u); err != nil {
		return nil, err
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: u.ID, Action: "register", Result: "pending"})
	return &RegisterResult{UserID: u.ID}, nil
}

func (s *Service) sendVerification(ctx context.Context, u *store.User) error {
	// During the cooldown the link already sent stays valid: a new request
	// must not invalidate it without sending a new one.
	if !s.mailAllowed(ctx, u.Email, "verify") {
		return nil
	}
	token := randomString()
	if err := s.st.InvalidateUserTokens(ctx, s.st.DB.W, u.ID, "verify"); err != nil {
		return err
	}
	if err := s.st.CreateUserToken(ctx, hashToken(token), u.ID, "verify", u.Email, s.now().Add(VerifyTokenTTL)); err != nil {
		return err
	}
	return s.notify(ctx, "verify", u.Email, u.Locale, map[string]string{"name": u.Name, "link": s.link("/verify/" + token)})
}

// ResendVerification sends a new verification link (generic response).
func (s *Service) ResendVerification(ctx context.Context, email string) {
	norm, err := NormalizeEmail(email)
	if err != nil {
		return
	}
	if u, err := s.st.UserByEmail(ctx, s.st.DB.R, norm); err == nil && u.Status == "pending" {
		_ = s.sendVerification(ctx, u)
	}
}

// VerifyEmail activates the account behind a verification link. The
// personal workspace is created exactly once (AC-17).
func (s *Service) VerifyEmail(ctx context.Context, token string) error {
	userID, email, err := s.st.TakeUserToken(ctx, hashToken(token), "verify")
	if err != nil {
		return ErrNotFound
	}
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil || u.Email != email {
		return ErrNotFound
	}
	if err := s.ActivateAccount(ctx, userID); err != nil {
		return err
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: userID, Action: "email.verify", Result: "ok"})
	return nil
}

// InvitationInfo describes an invitation for its landing page.
type InvitationInfo struct {
	Email         string
	WorkspaceID   string
	WorkspaceName string
	Role          string
	InviterName   string
	AccountExists bool
}

func (s *Service) openInvitation(ctx context.Context, q store.Q, token string) (*store.Invitation, error) {
	inv, err := s.st.InvitationByHash(ctx, q, hashToken(token))
	if err != nil || !inv.AcceptedAt.IsZero() || !inv.RevokedAt.IsZero() || s.now().After(inv.ExpiresAt) {
		return nil, ErrNotFound
	}
	return inv, nil
}

// Invitation returns the details of an open invitation.
func (s *Service) Invitation(ctx context.Context, token string) (*InvitationInfo, error) {
	inv, err := s.openInvitation(ctx, s.st.DB.R, token)
	if err != nil {
		return nil, err
	}
	info := &InvitationInfo{Email: inv.Email, WorkspaceID: inv.WorkspaceID, Role: inv.Role, InviterName: inv.InviterName}
	if inv.WorkspaceID != "" {
		if w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, inv.WorkspaceID); err == nil {
			info.WorkspaceName = w.Name
		}
	}
	if _, err := s.st.UserByEmail(ctx, s.st.DB.R, inv.Email); err == nil {
		info.AccountExists = true
	}
	return info, nil
}

// checkInviter verifies, at acceptance time, that the inviter may still
// delegate the role (docs/en/security.md).
func (s *Service) checkInviter(ctx context.Context, q store.Q, inv *store.Invitation) error {
	inviter, err := s.st.UserByID(ctx, q, inv.InvitedBy)
	if err != nil || inviter.Status != "active" {
		return ErrNotFound
	}
	if inv.WorkspaceID == "" {
		if inviter.InstanceRole != "admin" {
			return ErrNotFound
		}
		return nil
	}
	role, err := s.st.Role(ctx, q, inv.WorkspaceID, inv.InvitedBy)
	if err != nil || !canAssign(role, inv.Role) {
		return ErrNotFound
	}
	return nil
}

func (s *Service) registerWithInvitation(ctx context.Context, r RegisterRequest) (*RegisterResult, error) {
	if err := auth.CheckPolicy(r.Password); err != nil {
		return nil, apperr.New("password_policy", err.Error())
	}
	var u *store.User
	err := s.st.Tx(ctx, func(tx *sql.Tx) error {
		inv, err := s.openInvitation(ctx, tx, r.InviteToken)
		if err != nil {
			return err
		}
		if s.opt.RegistrationMode == "disabled" && inv.WorkspaceID != "" {
			return ErrForbidden // only instance admins create accounts
		}
		if err := s.checkInviter(ctx, tx, inv); err != nil {
			return err
		}
		// The invitation is bound to its address; the form cannot change it.
		if u, err = s.createActiveAccount(ctx, tx, NewAccount{Email: inv.Email, Name: r.Name, Password: r.Password, Locale: r.Locale}); err != nil {
			return err
		}
		return s.acceptInvitation(ctx, tx, inv, u.ID)
	})
	if err != nil {
		return nil, err
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: u.ID, Action: "register", Result: "invited"})
	return &RegisterResult{Activated: true, UserID: u.ID}, nil
}

func (s *Service) acceptInvitation(ctx context.Context, tx *sql.Tx, inv *store.Invitation, userID string) error {
	if inv.WorkspaceID != "" {
		if err := s.st.AddMember(ctx, tx, inv.WorkspaceID, userID, inv.Role); err != nil && !errors.Is(err, store.ErrConflict) {
			return err
		}
	}
	return s.st.AcceptInvitation(ctx, tx, inv.ID, userID)
}

// AcceptInvitation lets a signed-in user accept an invitation sent to their
// own address (AC-19: bound to the verified identity, single use).
func (s *Service) AcceptInvitation(ctx context.Context, userID, token string) (string, error) {
	var wsID string
	err := s.st.Tx(ctx, func(tx *sql.Tx) error {
		inv, err := s.openInvitation(ctx, tx, token)
		if err != nil {
			return err
		}
		u, err := s.st.UserByID(ctx, tx, userID)
		if err != nil || u.Status != "active" {
			return ErrForbidden
		}
		if u.Email != inv.Email {
			return ErrForbidden
		}
		if err := s.checkInviter(ctx, tx, inv); err != nil {
			return err
		}
		wsID = inv.WorkspaceID
		return s.acceptInvitation(ctx, tx, inv, userID)
	})
	if err == nil {
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: userID, Action: "invitation.accept", WorkspaceID: wsID, Result: "ok"})
	}
	return wsID, err
}

// InviteResult tells whether a mail was sent or the link must be shared.
type InviteResult struct {
	Sent bool
	// Link is returned only when no mail could be sent, so that the inviter
	// can pass it on personally.
	Link string
}

// InviteToWorkspace invites an email address into a team workspace.
func (s *Service) InviteToWorkspace(ctx context.Context, p Principal, workspaceID, email, role string) (*InviteResult, error) {
	actorRole, w, err := s.manage(ctx, p, workspaceID)
	if err != nil {
		return nil, err
	}
	if !validRole(role) || !canAssign(actorRole, role) {
		return nil, ErrForbidden
	}
	norm, err := NormalizeEmail(email)
	if err != nil {
		return nil, err
	}
	if u, err := s.st.UserByEmail(ctx, s.st.DB.R, norm); err == nil {
		if _, err := s.st.Role(ctx, s.st.DB.R, workspaceID, u.ID); err == nil {
			return nil, apperr.New("already_member", "this person is already a member")
		}
	} else if s.opt.RegistrationMode == "disabled" {
		// Without self-registration the invitation could never be accepted.
		return nil, apperr.New("invite_no_account", "there is no account with this address and self-registration is disabled; ask an administrator to create it")
	}
	inviter, err := s.st.UserByID(ctx, s.st.DB.R, p.UserID)
	if err != nil {
		return nil, ErrForbidden
	}
	return s.invite(ctx, inviter, norm, workspaceID, role, "invite", map[string]string{"workspace": w.Name, "role": role})
}

// InviteToInstance lets an instance admin invite a new user without a team
// workspace (works in every registration mode).
func (s *Service) InviteToInstance(ctx context.Context, adminID, email string) (*InviteResult, error) {
	admin, err := s.st.UserByID(ctx, s.st.DB.R, adminID)
	if err != nil || admin.InstanceRole != "admin" || admin.Status != "active" {
		return nil, ErrForbidden
	}
	norm, err := NormalizeEmail(email)
	if err != nil {
		return nil, err
	}
	if _, err := s.st.UserByEmail(ctx, s.st.DB.R, norm); err == nil {
		return nil, apperr.New("account_exists", "an account with this email address already exists")
	}
	return s.invite(ctx, admin, norm, "", "", "instance_invite", map[string]string{})
}

func (s *Service) invite(ctx context.Context, inviter *store.User, email, workspaceID, role, kind string, vars map[string]string) (*InviteResult, error) {
	token := randomString()
	inv := &store.Invitation{ID: domain.NewID(), TokenHash: hashToken(token), Email: email, WorkspaceID: workspaceID, Role: role,
		InvitedBy: inviter.ID, CreatedAt: s.now(), ExpiresAt: s.now().Add(InvitationTTL)}
	if err := s.st.CreateInvitation(ctx, inv); err != nil {
		return nil, err
	}
	link := s.link("/invite/" + token)
	vars["inviter"], vars["link"] = inviter.Name, link
	locale := inviter.Locale
	if u, err := s.st.UserByEmail(ctx, s.st.DB.R, email); err == nil && u.Locale != "" {
		locale = u.Locale
	}
	res := &InviteResult{}
	_, accErr := s.st.UserByEmail(ctx, s.st.DB.R, email)
	if err := s.notify(ctx, kind, email, locale, vars); err == nil {
		res.Sent = true
	} else if workspaceID != "" && accErr != nil {
		// Registering through the link activates the account at once, so the
		// link must reach the invited address itself (docs/en/security.md: bound to
		// the verified identity). Only instance admins may pass on links.
		_ = s.st.RevokeInvitation(ctx, workspaceID, inv.ID)
		return nil, apperr.New("invite_needs_mail", "the invitation mail could not be sent; new people can only be invited by mail or by an administrator")
	} else {
		res.Link = link
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: inviter.ID, Action: "invitation.create", WorkspaceID: workspaceID, Result: role})
	return res, nil
}

// Invitations lists the open invitations of a workspace.
func (s *Service) Invitations(ctx context.Context, p Principal, workspaceID string) ([]store.Invitation, error) {
	if _, _, err := s.manage(ctx, p, workspaceID); err != nil {
		return nil, err
	}
	return s.st.OpenInvitations(ctx, workspaceID)
}

// RevokeInvitation withdraws an open invitation.
func (s *Service) RevokeInvitation(ctx context.Context, p Principal, workspaceID, id string) error {
	if _, _, err := s.manage(ctx, p, workspaceID); err != nil {
		return err
	}
	if err := s.st.RevokeInvitation(ctx, workspaceID, id); err != nil {
		return ErrNotFound
	}
	return nil
}

// InstanceInvitations lists open instance invitations (admins only).
func (s *Service) InstanceInvitations(ctx context.Context, adminID string) ([]store.Invitation, error) {
	if u, err := s.st.UserByID(ctx, s.st.DB.R, adminID); err != nil || u.InstanceRole != "admin" {
		return nil, ErrForbidden
	}
	return s.st.OpenInvitations(ctx, "")
}

// RequestPasswordReset sends a reset link if an active account exists. The
// response is the same in every case (docs/en/security.md).
func (s *Service) RequestPasswordReset(ctx context.Context, email string) {
	norm, err := NormalizeEmail(email)
	if err != nil {
		return
	}
	u, err := s.st.UserByEmail(ctx, s.st.DB.R, norm)
	if err != nil || u.Status != "active" {
		return
	}
	if !s.mailAllowed(ctx, u.Email, "reset") {
		return // the link sent before stays valid
	}
	token := randomString()
	if err := s.st.InvalidateUserTokens(ctx, s.st.DB.W, u.ID, "reset"); err != nil {
		return
	}
	if err := s.st.CreateUserToken(ctx, hashToken(token), u.ID, "reset", u.Email, s.now().Add(ResetTokenTTL)); err != nil {
		return
	}
	_ = s.notify(ctx, "reset", u.Email, u.Locale, map[string]string{"name": u.Name, "link": s.link("/password/reset/" + token)})
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: u.ID, Action: "password.reset_requested", Result: "ok"})
}

// CheckResetToken reports whether a reset link is still valid.
func (s *Service) CheckResetToken(ctx context.Context, token string) bool {
	_, err := s.st.PeekUserToken(ctx, hashToken(token), "reset")
	return err == nil
}

// ResetPassword sets a new password and ends every session and MCP grant
// of the account (docs/en/security.md).
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if err := auth.CheckPolicy(password); err != nil {
		return apperr.New("password_policy", err.Error())
	}
	userID, email, err := s.st.TakeUserToken(ctx, hashToken(token), "reset")
	if err != nil {
		return ErrNotFound
	}
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil || u.Email != email || u.Status != "active" {
		return ErrNotFound
	}
	if err := s.setPassword(ctx, u.ID, password); err != nil {
		return err
	}
	s.revokeAllAccess(ctx, u.ID)
	_ = s.notify(ctx, "password_changed", u.Email, u.Locale, map[string]string{"name": u.Name})
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: u.ID, Action: "password.reset", Result: "ok"})
	return nil
}

func (s *Service) setPassword(ctx context.Context, userID, password string) error {
	hash, err := auth.Hash(password, s.opt.PasswordParams)
	if err != nil {
		return err
	}
	return s.st.SetPasswordHash(ctx, s.st.DB.W, userID, hash)
}

// revokeAllAccess ends all sessions and OAuth grants of a user.
func (s *Service) revokeAllAccess(ctx context.Context, userID string) {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	_ = s.st.RevokeSessions(ctx, userID, "", "")
	if s.opt.RevokeGrants != nil {
		if err := s.opt.RevokeGrants(ctx, userID); err != nil {
			s.log.Error("revoke grants", "user", userID, "err", err)
		}
	}
}

// ChangePassword sets a new password after checking the current one and
// signs out all other sessions.
func (s *Service) ChangePassword(ctx context.Context, sess *SessionInfo, current, next string) error {
	u, err := s.st.UserByID(ctx, s.st.DB.R, sess.UserID)
	if err != nil {
		return ErrNotFound
	}
	if auth.Verify(current, u.PasswordHash) != nil {
		return apperr.New("current_password_wrong", "the current password is not correct")
	}
	if err := auth.CheckPolicy(next); err != nil {
		return apperr.New("password_policy", err.Error())
	}
	if err := s.setPassword(ctx, u.ID, next); err != nil {
		return err
	}
	_ = s.st.RevokeSessions(ctx, u.ID, "", sess.TokenHash)
	_ = s.notify(ctx, "password_changed", u.Email, u.Locale, map[string]string{"name": u.Name})
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: u.ID, Action: "password.change", Result: "ok"})
	return nil
}

// UpdateProfile changes name and language of the caller.
func (s *Service) UpdateProfile(ctx context.Context, userID, name, locale string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		return apperr.New("name_length", "name must have 1 to 100 characters")
	}
	if locale != "" && locale != "en" && locale != "de" {
		return apperr.New("language", "unsupported language")
	}
	return s.st.SetUserProfile(ctx, userID, name, locale)
}

// UnlockAccount reactivates a locked account (instance admins).
func (s *Service) UnlockAccount(ctx context.Context, adminID, userID string) error {
	admin, err := s.st.UserByID(ctx, s.st.DB.R, adminID)
	if err != nil || admin.InstanceRole != "admin" || admin.Status != "active" {
		return ErrForbidden
	}
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil || u.Status != "locked" {
		return ErrNotFound
	}
	if err := s.st.SetUserStatus(ctx, s.st.DB.W, userID, "active"); err != nil {
		return err
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: adminID, Action: "user.unlock", Target: userID, Result: "ok"})
	return nil
}

// RevokeInstanceInvitation withdraws an open instance invitation.
func (s *Service) RevokeInstanceInvitation(ctx context.Context, adminID, id string) error {
	if u, err := s.st.UserByID(ctx, s.st.DB.R, adminID); err != nil || u.InstanceRole != "admin" {
		return ErrForbidden
	}
	if err := s.st.RevokeInvitation(ctx, "", id); err != nil {
		return ErrNotFound
	}
	return nil
}

// SetNotifier replaces the mail notifier (used by integration tests to
// capture mails instead of sending them).
func (s *Service) SetNotifier(n Notifier) { s.opt.Notifier = n }
