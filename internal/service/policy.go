package service

import (
	"context"
	"errors"
	"slices"

	"gopensieve/internal/store"
)

// Principal is the authenticated caller. UserID is always set by the
// server, never taken from client input (docs/en/security.md).
type Principal struct {
	UserID string
	// ClientID identifies the MCP client; empty for browser sessions.
	ClientID string
	// Grant limits an MCP client to workspaces and scopes. Nil for browser
	// sessions, which may read but never write content (docs/en/architecture.md).
	Grant *Grant
}

// Grant is the part of an OAuth grant relevant for authorization.
type Grant struct {
	Workspaces []string
	Scopes     []string
}

// Session returns a principal for a browser session.
func Session(userID string) Principal { return Principal{UserID: userID} }

// Scopes (docs/en/mcp.md).
const (
	ScopeWorkspacesRead = "workspaces:read"
	ScopeIdeasRead      = "ideas:read"
	ScopeIdeasWrite     = "ideas:write"
	ScopeDocumentsRead  = "documents:read"
	ScopeDocumentsWrite = "documents:write"
	ScopeHistoryRead    = "history:read"
	ScopeProgressWrite  = "progress:write"
)

// requireScope checks the token scopes of MCP callers. Browser sessions
// have no scopes; content writes are refused for them separately.
func (p Principal) requireScope(scope string) error {
	if p.Grant == nil {
		return nil
	}
	if !slices.Contains(p.Grant.Scopes, scope) {
		return ErrForbidden
	}
	return nil
}

// access returns the caller's role in a workspace. Unknown workspaces,
// missing memberships, inactive accounts and workspaces outside the grant
// all return ErrNotFound.
func (s *Service) access(ctx context.Context, p Principal, workspaceID string) (string, error) {
	if p.UserID == "" {
		return "", ErrNotFound
	}
	if p.Grant != nil && !slices.Contains(p.Grant.Workspaces, workspaceID) {
		return "", ErrNotFound
	}
	u, err := s.st.UserByID(ctx, s.st.DB.R, p.UserID)
	if err != nil || u.Status != "active" {
		return "", ErrNotFound
	}
	role, err := s.st.Role(ctx, s.st.DB.R, workspaceID, p.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return role, nil
}

// ideaAccess describes what the caller may do with one idea.
type ideaAccess struct {
	record   *store.IdeaRecord
	role     string
	canWrite bool
}

// ideaFor checks read access to an active idea and computes write access.
func (s *Service) ideaFor(ctx context.Context, p Principal, workspaceID, ideaID string) (*ideaAccess, error) {
	role, err := s.access(ctx, p, workspaceID)
	if err != nil {
		return nil, err
	}
	rec, err := s.st.Idea(ctx, s.st.DB.R, workspaceID, ideaID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && rec.Status != "active") {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a := &ideaAccess{record: rec, role: role}
	switch role {
	case "owner", "admin":
		a.canWrite = true
	case "member", "viewer":
		perm := ""
		if rec.Restricted {
			if perm, err = s.st.IdeaPermission(ctx, s.st.DB.R, ideaID, p.UserID); err != nil {
				return nil, err
			}
			if perm == "" {
				return nil, ErrNotFound
			}
		}
		// Concept permissions never extend the workspace role.
		a.canWrite = role == "member" && (!rec.Restricted || perm == "owner" || perm == "writer")
	default:
		return nil, ErrNotFound
	}
	return a, nil
}

// readableIdeas lists the ideas of a workspace the caller may read.
func (s *Service) readableIdeas(ctx context.Context, p Principal, workspaceID string) ([]string, string, error) {
	role, err := s.access(ctx, p, workspaceID)
	if err != nil {
		return nil, "", err
	}
	ids, err := s.st.ReadableIdeaIDs(ctx, s.st.DB.R, workspaceID, p.UserID, role)
	return ids, role, err
}

// requireContentWrite allows content changes only through authorized MCP
// clients with the given scope (docs/en/architecture.md: the web UI is read-only).
func requireContentWrite(p Principal, scope string) error {
	if p.Grant == nil {
		return ErrForbidden
	}
	return p.requireScope(scope)
}
