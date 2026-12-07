package service

import (
	"context"
	"database/sql"
	"errors"
	"gopensieve/internal/apperr"
	"strings"

	"gopensieve/internal/domain"
	"gopensieve/internal/store"
)

// Roles in a workspace, from most to least privileged.
var roles = []string{"owner", "admin", "member", "viewer"}

func validRole(r string) bool {
	for _, x := range roles {
		if x == r {
			return true
		}
	}
	return false
}

// WorkspaceInfo is a workspace with the caller's role.
type WorkspaceInfo struct {
	ID, Name, Type, Role string
}

// Workspaces lists the caller's workspaces, limited to the grant for MCP
// clients (docs/en/mcp.md: intersection of memberships and grant targets).
func (s *Service) Workspaces(ctx context.Context, p Principal) ([]WorkspaceInfo, error) {
	if err := p.requireScope(ScopeWorkspacesRead); err != nil {
		return nil, err
	}
	if !s.UserActive(ctx, p.UserID) {
		return nil, nil
	}
	ms, err := s.st.Memberships(ctx, s.st.DB.R, p.UserID)
	if err != nil {
		return nil, err
	}
	var out []WorkspaceInfo
	for _, m := range ms {
		if p.Grant != nil && !contains(p.Grant.Workspaces, m.ID) {
			continue
		}
		out = append(out, WorkspaceInfo{ID: m.ID, Name: m.Name, Type: m.Type, Role: m.Role})
	}
	return out, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Workspace returns one workspace of the caller.
func (s *Service) Workspace(ctx context.Context, p Principal, id string) (WorkspaceInfo, error) {
	role, err := s.access(ctx, p, id)
	if err != nil {
		return WorkspaceInfo{}, err
	}
	w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, id)
	if err != nil {
		return WorkspaceInfo{}, ErrNotFound
	}
	return WorkspaceInfo{ID: w.ID, Name: w.Name, Type: w.Type, Role: role}, nil
}

// CreateTeamWorkspace creates a team workspace owned by the caller. Only
// browser sessions manage workspaces (docs/en/mcp.md).
func (s *Service) CreateTeamWorkspace(ctx context.Context, p Principal, name string) (WorkspaceInfo, error) {
	if p.Grant != nil {
		return WorkspaceInfo{}, ErrForbidden
	}
	if !s.opt.WorkspaceCreationEnabled {
		return WorkspaceInfo{}, ErrForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return WorkspaceInfo{}, apperr.New("workspace_name", "name must have 1 to 80 characters")
	}
	if !s.UserActive(ctx, p.UserID) {
		return WorkspaceInfo{}, ErrForbidden
	}
	w := &store.Workspace{ID: domain.NewID(), Type: "team", Name: name, CreatedAt: s.now()}
	err := s.st.Tx(ctx, func(tx *sql.Tx) error {
		if s.opt.MaxTeamWorkspaces > 0 {
			n, err := s.st.CountTeamWorkspacesOwned(ctx, tx, p.UserID)
			if err != nil {
				return err
			}
			if n >= s.opt.MaxTeamWorkspaces {
				return ErrLimitExceeded
			}
		}
		if err := s.st.CreateWorkspace(ctx, tx, w, p.UserID); err != nil {
			return err
		}
		return s.st.Audit(ctx, tx, store.AuditEntry{UserID: p.UserID, Action: "workspace.create", WorkspaceID: w.ID, Result: "ok"})
	})
	if err != nil {
		return WorkspaceInfo{}, err
	}
	return WorkspaceInfo{ID: w.ID, Name: w.Name, Type: w.Type, Role: "owner"}, nil
}

// manage loads the caller's role and the workspace for member management.
func (s *Service) manage(ctx context.Context, p Principal, workspaceID string) (string, *store.Workspace, error) {
	if p.Grant != nil {
		return "", nil, ErrForbidden
	}
	role, err := s.access(ctx, p, workspaceID)
	if err != nil {
		return "", nil, err
	}
	w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return "", nil, ErrNotFound
	}
	if w.Type == "personal" {
		return "", nil, apperr.New("personal_members", "personal workspaces have exactly one member; use a team workspace to collaborate")
	}
	if role != "owner" && role != "admin" {
		return "", nil, ErrForbidden
	}
	return role, w, nil
}

// canAssign implements the delegation rule: owners assign every role,
// admins only member and viewer (docs/en/security.md).
func canAssign(actorRole, role string) bool {
	if actorRole == "owner" {
		return true
	}
	return actorRole == "admin" && (role == "member" || role == "viewer")
}

// AddMember adds an existing account to a team workspace. Invitations for
// new addresses follow in phase 2.
func (s *Service) AddMember(ctx context.Context, p Principal, workspaceID, email, role string) error {
	actorRole, _, err := s.manage(ctx, p, workspaceID)
	if err != nil {
		return err
	}
	if !validRole(role) || !canAssign(actorRole, role) {
		return ErrForbidden
	}
	norm, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	u, err := s.st.UserByEmail(ctx, s.st.DB.R, norm)
	if err != nil || u.Status != "active" {
		return apperr.New("no_account", "no active account with this email address")
	}
	if err := s.st.AddMember(ctx, s.st.DB.W, workspaceID, u.ID, role); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return apperr.New("already_member", "this person is already a member")
		}
		return err
	}
	return s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: p.UserID, Action: "member.add", WorkspaceID: workspaceID, Target: u.ID, Result: role})
}

// SetRole changes a member's role. The last owner cannot be demoted.
func (s *Service) SetRole(ctx context.Context, p Principal, workspaceID, userID, role string) error {
	actorRole, _, err := s.manage(ctx, p, workspaceID)
	if err != nil {
		return err
	}
	if !validRole(role) {
		return invalid("unknown role %q", role)
	}
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	return s.st.Tx(ctx, func(tx *sql.Tx) error {
		current, err := s.st.Role(ctx, tx, workspaceID, userID)
		if err != nil {
			return ErrNotFound
		}
		if !canAssign(actorRole, role) || !canAssign(actorRole, current) {
			return ErrForbidden
		}
		if current == "owner" && role != "owner" {
			if n, err := s.st.CountOwners(ctx, tx, workspaceID); err != nil || n <= 1 {
				return apperr.New("last_owner", "the last owner cannot be removed; transfer ownership first")
			}
		}
		if err := s.st.SetRole(ctx, tx, workspaceID, userID, role); err != nil {
			return err
		}
		return s.st.Audit(ctx, tx, store.AuditEntry{UserID: p.UserID, Action: "member.role", WorkspaceID: workspaceID, Target: userID, Result: role})
	})
}

// RemoveMember removes a member; their access ends immediately, including
// tokens and writes that were prepared but not yet published (AC-21).
func (s *Service) RemoveMember(ctx context.Context, p Principal, workspaceID, userID string) error {
	actorRole, _, err := s.manage(ctx, p, workspaceID)
	if err != nil && !(errors.Is(err, ErrForbidden) && userID == p.UserID) {
		return err
	}
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	return s.st.Tx(ctx, func(tx *sql.Tx) error {
		current, err := s.st.Role(ctx, tx, workspaceID, userID)
		if err != nil {
			return ErrNotFound
		}
		if userID != p.UserID && !canAssign(actorRole, current) {
			return ErrForbidden
		}
		if current == "owner" {
			if n, err := s.st.CountOwners(ctx, tx, workspaceID); err != nil || n <= 1 {
				return apperr.New("last_owner", "the last owner cannot be removed; transfer ownership first")
			}
		}
		if err := s.st.RemoveMember(ctx, tx, workspaceID, userID); err != nil {
			return err
		}
		return s.st.Audit(ctx, tx, store.AuditEntry{UserID: p.UserID, Action: "member.remove", WorkspaceID: workspaceID, Target: userID, Result: "ok"})
	})
}

// TransferOwnership makes another member owner and the caller admin.
func (s *Service) TransferOwnership(ctx context.Context, p Principal, workspaceID, newOwnerID string) error {
	actorRole, _, err := s.manage(ctx, p, workspaceID)
	if err != nil {
		return err
	}
	if actorRole != "owner" {
		return ErrForbidden
	}
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	return s.st.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.st.Role(ctx, tx, workspaceID, newOwnerID); err != nil {
			return apperr.New("owner_member", "the new owner must already be a member")
		}
		if err := s.st.SetRole(ctx, tx, workspaceID, newOwnerID, "owner"); err != nil {
			return err
		}
		if newOwnerID != p.UserID {
			if err := s.st.SetRole(ctx, tx, workspaceID, p.UserID, "admin"); err != nil {
				return err
			}
		}
		return s.st.Audit(ctx, tx, store.AuditEntry{UserID: p.UserID, Action: "workspace.transfer", WorkspaceID: workspaceID, Target: newOwnerID, Result: "ok"})
	})
}

// Members lists the members of a workspace (any member may see them).
func (s *Service) Members(ctx context.Context, p Principal, workspaceID string) ([]store.Member, error) {
	if p.Grant != nil {
		return nil, ErrForbidden
	}
	if _, err := s.access(ctx, p, workspaceID); err != nil {
		return nil, err
	}
	return s.st.Members(ctx, s.st.DB.R, workspaceID)
}

// SetIdeaRestriction switches concept permissions and grants access
// (workspace owners and admins only, docs/en/security.md).
func (s *Service) SetIdeaRestriction(ctx context.Context, p Principal, workspaceID, ideaID string, restricted bool, access map[string]string) error {
	if p.Grant != nil {
		return ErrForbidden
	}
	role, err := s.access(ctx, p, workspaceID)
	if err != nil {
		return err
	}
	if role != "owner" && role != "admin" {
		return ErrForbidden
	}
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	return s.st.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.st.Idea(ctx, tx, workspaceID, ideaID); err != nil {
			return ErrNotFound
		}
		if err := s.st.SetRestricted(ctx, tx, workspaceID, ideaID, restricted); err != nil {
			return err
		}
		for userID, perm := range access {
			if perm != "" && perm != "owner" && perm != "writer" && perm != "reader" {
				return invalid("unknown permission %q", perm)
			}
			if _, err := s.st.Role(ctx, tx, workspaceID, userID); err != nil {
				return apperr.New("access_member", "only members of the workspace can be granted access")
			}
			if err := s.st.SetIdeaPermission(ctx, tx, workspaceID, ideaID, userID, perm); err != nil {
				return err
			}
		}
		return s.st.Audit(ctx, tx, store.AuditEntry{UserID: p.UserID, Action: "idea.access", WorkspaceID: workspaceID, Target: ideaID, Result: "ok"})
	})
}

// AccessMember is a member with their concept permission for one idea.
type AccessMember struct {
	UserID, Name, Email, Role, Permission string
}

// IdeaAccessInfo returns restriction and permissions of an idea (workspace
// owners and admins only).
type IdeaAccessInfo struct {
	Restricted bool
	Members    []AccessMember
}

// IdeaAccessInfo lists the members with their permissions for one idea.
func (s *Service) IdeaAccessInfo(ctx context.Context, p Principal, workspaceID, ideaID string) (*IdeaAccessInfo, error) {
	if p.Grant != nil {
		return nil, ErrForbidden
	}
	role, err := s.access(ctx, p, workspaceID)
	if err != nil {
		return nil, err
	}
	if role != "owner" && role != "admin" {
		return nil, ErrForbidden
	}
	rec, err := s.st.Idea(ctx, s.st.DB.R, workspaceID, ideaID)
	if err != nil {
		return nil, ErrNotFound
	}
	members, err := s.st.Members(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return nil, err
	}
	out := &IdeaAccessInfo{Restricted: rec.Restricted}
	for _, m := range members {
		perm, _ := s.st.IdeaPermission(ctx, s.st.DB.R, ideaID, m.User.ID)
		out.Members = append(out.Members, AccessMember{UserID: m.User.ID, Name: m.User.Name, Email: m.User.Email, Role: m.Role, Permission: perm})
	}
	return out, nil
}
