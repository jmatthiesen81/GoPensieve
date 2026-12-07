package service

import (
	"context"
	"io/fs"
	"time"

	"path/filepath"
	"syscall"

	"gopensieve/internal/store"
)

// WorkspaceStats are the numbers shown for a workspace.
type WorkspaceStats struct {
	Ideas           int // readable by the caller
	Members         int
	TotalIdeas      int // for the quota
	MaxIdeas        int
	StorageBytes    int64 // all repositories including history
	MaxStorageBytes int64
}

// WorkspaceStats returns counts and quota usage of a workspace.
func (s *Service) WorkspaceStats(ctx context.Context, p Principal, workspaceID string) (WorkspaceStats, error) {
	ids, _, err := s.readableIdeas(ctx, p, workspaceID)
	if err != nil {
		return WorkspaceStats{}, err
	}
	w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return WorkspaceStats{}, ErrNotFound
	}
	st := WorkspaceStats{Ideas: len(ids), MaxIdeas: s.opt.DefaultMaxIdeas, MaxStorageBytes: s.opt.DefaultMaxStorageBytes}
	if w.MaxIdeas.Valid {
		st.MaxIdeas = int(w.MaxIdeas.Int64)
	}
	if w.MaxStorageBytes.Valid {
		st.MaxStorageBytes = w.MaxStorageBytes.Int64
	}
	if st.TotalIdeas, err = s.st.CountIdeas(ctx, s.st.DB.R, workspaceID); err != nil {
		return st, err
	}
	members, err := s.st.Members(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return st, err
	}
	st.Members = len(members)
	st.StorageBytes = s.storageUsed(ctx, workspaceID)
	return st, nil
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// AdminUser is an account row of the instance administration.
type AdminUser struct {
	store.User
	Workspaces int
}

// AdminOverview is the instance state for administrators.
type AdminOverview struct {
	Users        []AdminUser
	Repositories int
	StaleIndexes int
	Quarantined  int
	DiskUsed     int64
	DiskFree     int64
	Suspicious   []store.SuspiciousAccount
}

// AdminOverview returns accounts and system state. Only instance admins;
// it contains no workspace content (AC-26).
func (s *Service) AdminOverview(ctx context.Context, adminID string) (*AdminOverview, error) {
	u, err := s.st.UserByID(ctx, s.st.DB.R, adminID)
	if err != nil || u.InstanceRole != "admin" || u.Status != "active" {
		return nil, ErrForbidden
	}
	users, err := s.st.Users(ctx)
	if err != nil {
		return nil, err
	}
	o := &AdminOverview{}
	for _, x := range users {
		ms, _ := s.st.Memberships(ctx, s.st.DB.R, x.ID)
		o.Users = append(o.Users, AdminUser{User: x, Workspaces: len(ms)})
	}
	active, err := s.st.IdeasByStatus(ctx, "active")
	if err != nil {
		return nil, err
	}
	o.Repositories = len(active)
	for _, rec := range active {
		head, err := s.repos.Head(rec.WorkspaceID, rec.ID)
		indexed, _ := s.st.IndexedCommit(ctx, rec.ID)
		if err != nil || head != indexed {
			o.StaleIndexes++
		}
	}
	o.Quarantined, _ = s.st.QuarantineCount(ctx)
	if sus, err := s.st.SuspiciousAccounts(ctx, s.now().Add(-time.Hour), accountSoftLimit); err == nil {
		for _, a := range sus {
			if a.Kind == "mfa" { // show the email instead of the user id
				if u, err := s.st.UserByID(ctx, s.st.DB.R, a.Account); err == nil {
					a.Account = u.Email
				}
			}
			o.Suspicious = append(o.Suspicious, a)
		}
	}
	root := filepath.Dir(s.repos.Root())
	o.DiskUsed = dirSize(root)
	var fsStat syscall.Statfs_t
	if syscall.Statfs(root, &fsStat) == nil {
		o.DiskFree = int64(fsStat.Bavail) * int64(fsStat.Bsize)
	}
	return o, nil
}

// Reindex rebuilds the search index (instance admins only).
func (s *Service) Reindex(ctx context.Context, adminID string) (int, int, error) {
	u, err := s.st.UserByID(ctx, s.st.DB.R, adminID)
	if err != nil || u.InstanceRole != "admin" || u.Status != "active" {
		return 0, 0, ErrForbidden
	}
	n, errs := s.ReindexAll(ctx)
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: adminID, Action: "index.rebuild", Result: "ok"})
	return n, errs, nil
}
