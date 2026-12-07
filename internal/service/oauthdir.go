package service

import (
	"context"

	"gopensieve/internal/oauth"
)

// OAuthDirectory adapts the services to the authorization server.
type OAuthDirectory struct{ S *Service }

// Workspaces lists the workspaces a user can grant to a client.
func (d OAuthDirectory) Workspaces(ctx context.Context, userID string) ([]oauth.WorkspaceOption, error) {
	ws, err := d.S.Workspaces(ctx, Session(userID))
	if err != nil {
		return nil, err
	}
	out := make([]oauth.WorkspaceOption, 0, len(ws))
	for _, w := range ws {
		out = append(out, oauth.WorkspaceOption{ID: w.ID, Name: w.Name, Role: w.Role})
	}
	return out, nil
}

// UserActive reports whether the account may still use MCP access.
func (d OAuthDirectory) UserActive(ctx context.Context, userID string) bool {
	return d.S.UserActive(ctx, userID)
}
