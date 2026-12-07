package app

import (
	"context"
	"errors"

	"gopensieve/internal/apperr"
	"gopensieve/internal/service"
	"gopensieve/internal/view"
	"gopensieve/internal/web"
)

// webErr maps service errors to what the web layer shows: neutral 404 for
// unknown objects, translated messages for everything the user can fix.
func webErr(err error) error {
	switch {
	case err == nil:
		return nil
	case apperr.Key(err) != "":
		return err
	case errors.Is(err, service.ErrNotFound):
		return view.ErrNotFound
	case errors.Is(err, service.ErrForbidden):
		return apperr.New("forbidden", "forbidden")
	case errors.Is(err, service.ErrLimitExceeded):
		return apperr.New("limit", err.Error())
	case errors.Is(err, service.ErrInvalid):
		return apperr.New("invalid", err.Error())
	}
	return err
}

func (b *backend) sess(ctx context.Context, token string) (*service.SessionInfo, error) {
	si, err := b.app.Svc.Session(ctx, token)
	if err != nil {
		return nil, view.ErrNotFound
	}
	return si, nil
}

// full returns the session only if MFA is complete.
func (b *backend) full(ctx context.Context, token string) (*service.SessionInfo, error) {
	si, err := b.sess(ctx, token)
	if err != nil || !si.Full() {
		return nil, view.ErrNotFound
	}
	return si, nil
}

func (b *backend) RegistrationMode() string { return b.app.Svc.RegistrationMode() }
func (b *backend) MailConfigured() bool     { return b.app.Cfg.SMTPConfigured() }

func (b *backend) Register(ctx context.Context, email, name, password, locale, invite, ip string) (bool, error) {
	res, err := b.app.Svc.Register(ctx, service.RegisterRequest{Email: email, Name: name, Password: password, Locale: locale, InviteToken: invite, IP: ip})
	if errors.Is(err, service.ErrLimitExceeded) {
		return false, web.ErrLoginLimited
	}
	if err != nil {
		if errors.Is(err, service.ErrMailUnavailable) {
			return false, apperr.New("invalid", "mail unavailable")
		}
		return false, webErr(err)
	}
	return res.Activated, nil
}

func (b *backend) VerifyEmail(ctx context.Context, token string) error {
	return webErr(b.app.Svc.VerifyEmail(ctx, token))
}

func (b *backend) RequestPasswordReset(ctx context.Context, email string) {
	b.app.Svc.RequestPasswordReset(ctx, email)
}

func (b *backend) CheckResetToken(ctx context.Context, token string) bool {
	return b.app.Svc.CheckResetToken(ctx, token)
}

func (b *backend) ResetPassword(ctx context.Context, token, password string) error {
	err := b.app.Svc.ResetPassword(ctx, token, password)
	if errors.Is(err, service.ErrNotFound) {
		return errors.New("NOT_FOUND")
	}
	return webErr(err)
}

func (b *backend) Invitation(ctx context.Context, token string) (*web.Invitation, error) {
	inv, err := b.app.Svc.Invitation(ctx, token)
	if err != nil {
		return nil, webErr(err)
	}
	return &web.Invitation{Email: inv.Email, WorkspaceID: inv.WorkspaceID, WorkspaceName: inv.WorkspaceName, Role: inv.Role,
		InviterName: inv.InviterName, AccountExists: inv.AccountExists}, nil
}

func (b *backend) AcceptInvitation(ctx context.Context, token, invite string) (string, error) {
	si, err := b.full(ctx, token)
	if err != nil {
		return "", err
	}
	ws, err := b.app.Svc.AcceptInvitation(ctx, si.UserID, invite)
	return ws, webErr(err)
}

func (b *backend) VerifyMFA(ctx context.Context, token, code, ip string) error {
	si, err := b.sess(ctx, token)
	if err != nil {
		return err
	}
	err = b.app.Svc.VerifySecondFactor(ctx, si, code, ip)
	if errors.Is(err, service.ErrLimitExceeded) {
		return web.ErrLoginLimited
	}
	return webErr(err)
}

func (b *backend) BeginMFA(ctx context.Context, token string) (string, string, error) {
	si, err := b.sess(ctx, token)
	if err != nil || si.MFAPending {
		return "", "", view.ErrNotFound
	}
	setup, err := b.app.Svc.BeginMFASetup(ctx, si.UserID)
	if err != nil {
		return "", "", webErr(err)
	}
	return setup.URI, setup.Secret, nil
}

func (b *backend) ConfirmMFA(ctx context.Context, token, code string) ([]string, error) {
	si, err := b.sess(ctx, token)
	if err != nil || si.MFAPending {
		return nil, view.ErrNotFound
	}
	codes, err := b.app.Svc.ConfirmMFASetup(ctx, si, code)
	return codes, webErr(err)
}

func (b *backend) RegenerateCodes(ctx context.Context, token, code string) ([]string, error) {
	si, err := b.full(ctx, token)
	if err != nil {
		return nil, err
	}
	codes, err := b.app.Svc.RegenerateRecoveryCodes(ctx, si.UserID, code)
	return codes, webErr(err)
}

func (b *backend) DisableMFA(ctx context.Context, token, password string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.DisableMFA(ctx, si.UserID, password))
}

func (b *backend) UpdateProfile(ctx context.Context, token, name, locale string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.UpdateProfile(ctx, si.UserID, name, locale))
}

func (b *backend) ChangePassword(ctx context.Context, token, current, next string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.ChangePassword(ctx, si, current, next))
}

func (b *backend) CreateWorkspace(ctx context.Context, token, name string) (string, error) {
	si, err := b.full(ctx, token)
	if err != nil {
		return "", err
	}
	w, err := b.app.Svc.CreateTeamWorkspace(ctx, service.Session(si.UserID), name)
	return w.ID, webErr(err)
}

func (b *backend) Invite(ctx context.Context, token, ws, email, role string) (string, error) {
	si, err := b.full(ctx, token)
	if err != nil {
		return "", err
	}
	res, err := b.app.Svc.InviteToWorkspace(ctx, service.Session(si.UserID), ws, email, role)
	if err != nil {
		return "", webErr(err)
	}
	return res.Link, nil
}

func (b *backend) RevokeInvitation(ctx context.Context, token, ws, id string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.RevokeInvitation(ctx, service.Session(si.UserID), ws, id))
}

func (b *backend) SetRole(ctx context.Context, token, ws, userID, role string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.SetRole(ctx, service.Session(si.UserID), ws, userID, role))
}

func (b *backend) RemoveMember(ctx context.Context, token, ws, userID string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.RemoveMember(ctx, service.Session(si.UserID), ws, userID))
}

func (b *backend) TransferOwnership(ctx context.Context, token, ws, userID string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.TransferOwnership(ctx, service.Session(si.UserID), ws, userID))
}

func (b *backend) IdeaAccess(ctx context.Context, token, ws, ideaID string) (*web.IdeaAccess, error) {
	si, err := b.full(ctx, token)
	if err != nil {
		return nil, err
	}
	acc, err := b.app.Svc.IdeaAccessInfo(ctx, service.Session(si.UserID), ws, ideaID)
	if err != nil {
		return nil, webErr(err)
	}
	out := &web.IdeaAccess{Restricted: acc.Restricted}
	for _, m := range acc.Members {
		out.Members = append(out.Members, web.IdeaAccessMember{UserID: m.UserID, Name: m.Name, Email: m.Email, Role: m.Role,
			Permission: m.Permission, Implicit: m.Role == "owner" || m.Role == "admin"})
	}
	return out, nil
}

func (b *backend) SetIdeaAccess(ctx context.Context, token, ws, ideaID string, restricted bool, perms map[string]string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.SetIdeaRestriction(ctx, service.Session(si.UserID), ws, ideaID, restricted, perms))
}

func (b *backend) AdminInvite(ctx context.Context, token, email string) (string, error) {
	si, err := b.full(ctx, token)
	if err != nil {
		return "", err
	}
	res, err := b.app.Svc.InviteToInstance(ctx, si.UserID, email)
	if err != nil {
		return "", webErr(err)
	}
	return res.Link, nil
}

func (b *backend) AdminRevokeInvitation(ctx context.Context, token, id string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.RevokeInstanceInvitation(ctx, si.UserID, id))
}

func (b *backend) AdminLock(ctx context.Context, token, userID string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.LockAccount(ctx, si.UserID, userID))
}

func (b *backend) AdminUnlock(ctx context.Context, token, userID string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.UnlockAccount(ctx, si.UserID, userID))
}

func (b *backend) AdminResetMFA(ctx context.Context, token, userID string) error {
	si, err := b.full(ctx, token)
	if err != nil {
		return err
	}
	return webErr(b.app.Svc.AdminResetMFA(ctx, si.UserID, userID))
}
