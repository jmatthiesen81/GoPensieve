package app

import (
	"context"
	"errors"

	"gopensieve/internal/service"
	"gopensieve/internal/web"
)

// backend implements web.Backend on top of the services.
type backend struct{ app *App }

func (b *backend) Login(ctx context.Context, email, password, ip, ua string) (string, error) {
	token, _, err := b.app.Svc.Login(ctx, email, password, ip, ua)
	if errors.Is(err, service.ErrLimitExceeded) {
		return "", web.ErrLoginLimited
	}
	return token, err
}

func (b *backend) Logout(ctx context.Context, token string) error {
	return b.app.Svc.Logout(ctx, token)
}

func (b *backend) Open(ctx context.Context, token string) (*web.Session, error) {
	si, err := b.app.Svc.Session(ctx, token)
	if err != nil {
		return nil, err
	}
	return &web.Session{UserID: si.UserID, CSRF: si.CSRFToken, Source: &source{app: b.app, sess: si, p: service.Session(si.UserID)},
		MFAPending: si.MFAPending, MFASetupRequired: si.MFASetupRequired}, nil
}

func (b *backend) RevokeSession(ctx context.Context, token, id string) error {
	si, err := b.app.Svc.Session(ctx, token)
	if err != nil {
		return err
	}
	return b.app.Svc.RevokeSession(ctx, si, id)
}

func (b *backend) RevokeGrant(ctx context.Context, token, grantID string) error {
	si, err := b.app.Svc.Session(ctx, token)
	if err != nil {
		return err
	}
	if err := b.app.OAuth.RevokeUserGrant(ctx, si.UserID, grantID); err != nil {
		return service.ErrNotFound
	}
	return nil
}

func (b *backend) Reindex(ctx context.Context, token string) error {
	si, err := b.app.Svc.Session(ctx, token)
	if err != nil {
		return err
	}
	_, _, err = b.app.Svc.Reindex(ctx, si.UserID)
	return err
}
