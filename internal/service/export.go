package service

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopensieve/internal/apperr"
	"gopensieve/internal/domain"
	"gopensieve/internal/store"
)

// Exports (docs/en/operations.md). They run as bounded background jobs: one worker,
// a limited number of open jobs per user and instance, a size limit per
// file and a short retention. Only the requesting user can download the
// result. Exports never contain member data of other people or tokens.

// ExportOptions configure the export jobs.
type ExportOptions struct {
	Dir        string // <data>/exports
	MaxBytes   int64
	MaxPerUser int
	MaxTotal   int
	Retention  time.Duration
}

// ExportFormat identifies GoPensieve archives in their manifest.
const ExportFormat = "gopensieve-export"

// ExportGrant is an MCP authorization in the account export.
type ExportGrant struct {
	Client     string    `json:"client"`
	ClientURI  string    `json:"client_uri,omitempty"`
	Scopes     []string  `json:"scopes"`
	Workspaces []string  `json:"workspaces"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at,omitzero"`
}

// Manifest describes an export archive. It is also read by the import.
type Manifest struct {
	Format     string              `json:"format"`
	Version    int                 `json:"version"`
	Kind       string              `json:"kind"` // workspace | account
	ExportedAt time.Time           `json:"exported_at"`
	Software   string              `json:"software"`
	Workspaces []ManifestWorkspace `json:"workspaces"`
}

// ManifestWorkspace lists the ideas of one workspace in an archive.
type ManifestWorkspace struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Type  string         `json:"type"`
	Ideas []ManifestIdea `json:"ideas"`
}

// ManifestIdea is one idea bundle in an archive.
type ManifestIdea struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	File   string `json:"file"` // path of the bundle inside the archive
}

// RequestExport queues an export. The permission is checked now and again
// when the job runs.
func (s *Service) RequestExport(ctx context.Context, userID, kind, workspaceID, ideaID string) (*store.ExportJob, error) {
	label, err := s.authorizeExport(ctx, userID, kind, workspaceID, ideaID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	j := &store.ExportJob{ID: domain.NewID(), UserID: userID, Kind: kind, WorkspaceID: workspaceID, IdeaID: ideaID, Label: label,
		Status: "queued", CreatedAt: now, ExpiresAt: now.Add(s.opt.Export.Retention)}
	if err := s.st.CreateExportJob(ctx, j, s.opt.Export.MaxPerUser, s.opt.Export.MaxTotal); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, apperr.New("export_limit", "too many exports are running; wait until they are finished")
		}
		return nil, err
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: userID, Action: "export.request", WorkspaceID: workspaceID, Target: ideaID, Result: kind})
	select {
	case s.exportSignal <- struct{}{}:
	default:
	}
	return j, nil
}

// authorizeExport checks the permission and returns a label for the list.
func (s *Service) authorizeExport(ctx context.Context, userID, kind, workspaceID, ideaID string) (string, error) {
	p := Session(userID)
	switch kind {
	case "idea_bundle", "idea_zip":
		if _, err := s.ideaFor(ctx, p, workspaceID, ideaID); err != nil {
			return "", err
		}
		if idx, err := s.st.IndexedIdeas(ctx, []string{ideaID}); err == nil {
			if x, ok := idx[ideaID]; ok {
				return x.Title, nil
			}
		}
		return ideaID, nil
	case "workspace":
		role, err := s.access(ctx, p, workspaceID)
		if err != nil {
			return "", err
		}
		if role != "owner" {
			return "", ErrForbidden
		}
		w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, workspaceID)
		if err != nil {
			return "", ErrNotFound
		}
		return w.Name, nil
	case "account":
		if !s.UserActive(ctx, userID) {
			return "", ErrNotFound
		}
		return "", nil
	}
	return "", invalid("unknown export kind %q", kind)
}

// UserExports lists the caller's exports that have not expired.
func (s *Service) UserExports(ctx context.Context, userID string) ([]store.ExportJob, error) {
	return s.st.UserExportJobs(ctx, userID, s.now())
}

// ExportFile returns the file of a finished export of the caller.
func (s *Service) ExportFile(ctx context.Context, userID, jobID string) (string, string, error) {
	j, err := s.st.ExportJobByID(ctx, jobID)
	if err != nil || j.UserID != userID || j.Status != "ready" || !j.ExpiresAt.After(s.now()) || !s.UserActive(ctx, userID) {
		return "", "", ErrNotFound
	}
	// The current rights apply at download time too (docs/en/mcp.md): an export
	// made before a membership or permission was removed is not handed out.
	if _, err := s.authorizeExport(ctx, userID, j.Kind, j.WorkspaceID, j.IdeaID); err != nil {
		return "", "", ErrNotFound
	}
	return filepath.Join(s.opt.Export.Dir, j.ID), j.FileName, nil
}

// ExportWorker runs export jobs one after another until ctx ends.
func (s *Service) ExportWorker(ctx context.Context) {
	if err := s.st.RequeueRunningExports(ctx); err != nil {
		s.log.Error("requeue exports", "err", err)
	}
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		s.RunExportsOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.exportSignal:
		}
	}
}

// RunExportsOnce processes the queued exports and returns when the queue
// is empty.
func (s *Service) RunExportsOnce(ctx context.Context) {
	for {
		j, err := s.st.ClaimExportJob(ctx)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				s.log.Error("claim export", "err", err)
			}
			return
		}
		s.runExport(ctx, j)
	}
}

func (s *Service) runExport(ctx context.Context, j *store.ExportJob) {
	name, size, err := s.produceExport(ctx, j)
	status, msg := "ready", ""
	if err != nil {
		status = "failed"
		msg = "export failed"
		switch {
		case errors.Is(err, errExportTooLarge):
			msg = "too_large"
		case errors.Is(err, ErrNotFound), errors.Is(err, ErrForbidden):
			msg = "no_access"
		case errors.Is(err, ErrUnavailable):
			msg = "disk_full"
		default:
			s.log.Error("export failed", "job", j.ID, "kind", j.Kind, "err", err)
		}
		_ = os.Remove(filepath.Join(s.opt.Export.Dir, j.ID))
	}
	if err := s.st.FinishExportJob(ctx, j.ID, status, name, size, msg, s.now()); err != nil {
		s.log.Error("finish export", "job", j.ID, "err", err)
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: j.UserID, Action: "export." + j.Kind, WorkspaceID: j.WorkspaceID, Target: j.IdeaID, Result: status})
}

var errExportTooLarge = errors.New("export larger than EXPORT_MAX_BYTES")

// limitedFile fails writes beyond max bytes.
type limitedFile struct {
	f   *os.File
	n   int64
	max int64
}

func (l *limitedFile) Write(p []byte) (int, error) {
	if l.n+int64(len(p)) > l.max {
		return 0, errExportTooLarge
	}
	n, err := l.f.Write(p)
	l.n += int64(n)
	return n, err
}

// produceExport writes the export file and returns its download name.
func (s *Service) produceExport(ctx context.Context, j *store.ExportJob) (string, int64, error) {
	if _, err := s.authorizeExport(ctx, j.UserID, j.Kind, j.WorkspaceID, j.IdeaID); err != nil {
		return "", 0, err
	}
	if s.diskFree() < s.opt.Quota.MinFreeDiskBytes {
		return "", 0, ErrUnavailable
	}
	if err := os.MkdirAll(s.opt.Export.Dir, 0o750); err != nil {
		return "", 0, err
	}
	path := filepath.Join(s.opt.Export.Dir, j.ID)
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp)
	w := &limitedFile{f: f, max: s.opt.Export.MaxBytes}
	stamp := s.now().UTC().Format("20060102")
	var name string
	switch j.Kind {
	case "idea_bundle":
		name = exportName(j.Label, j.IdeaID) + ".bundle"
		err = s.repos.WriteBundle(j.WorkspaceID, j.IdeaID, w)
	case "idea_zip":
		name = exportName(j.Label, j.IdeaID) + ".zip"
		err = s.writeIdeaZip(ctx, j, w)
	case "workspace":
		name = "workspace-" + exportName(j.Label, j.WorkspaceID) + "-" + stamp + ".zip"
		err = s.writeArchive(ctx, j, w)
	case "account":
		name = "gopensieve-account-" + stamp + ".zip"
		err = s.writeArchive(ctx, j, w)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", 0, err
	}
	return name, w.n, nil
}

// exportName builds a file name from a title and an ID.
func exportName(label, id string) string {
	slug := domain.Slugify(label)
	if slug == "" {
		slug = "idea"
	}
	if len(id) >= 8 {
		slug += "-" + id[:8]
	}
	return slug
}

// writeIdeaZip writes the current files of an idea, readable without Git.
func (s *Service) writeIdeaZip(ctx context.Context, j *store.ExportJob, w io.Writer) error {
	tree, head, err := s.repos.Tree(j.WorkspaceID, j.IdeaID, "")
	if err != nil {
		return err
	}
	root := exportName(j.Label, j.IdeaID) + "/"
	zw := zip.NewWriter(w)
	for _, e := range tree {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, _, err := s.repos.ReadFile(j.WorkspaceID, j.IdeaID, head, e.Path)
		if err != nil {
			return err
		}
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: root + e.Path, Method: zip.Deflate, Modified: s.now()})
		if err != nil {
			return err
		}
		if _, err := fw.Write(raw); err != nil {
			return err
		}
	}
	return zw.Close()
}

// writeArchive writes a workspace export (all ideas, owner only) or an
// account export (account data and every idea the user may read).
func (s *Service) writeArchive(ctx context.Context, j *store.ExportJob, w io.Writer) error {
	p := Session(j.UserID)
	m := Manifest{Format: ExportFormat, Version: 1, Kind: j.Kind, ExportedAt: s.now().UTC(), Software: "GoPensieve " + s.opt.Version}
	var workspaces []store.Workspace
	if j.Kind == "workspace" {
		ws, err := s.st.WorkspaceByID(ctx, s.st.DB.R, j.WorkspaceID)
		if err != nil {
			return ErrNotFound
		}
		workspaces = append(workspaces, *ws)
	} else {
		ms, err := s.st.Memberships(ctx, s.st.DB.R, j.UserID)
		if err != nil {
			return err
		}
		for _, x := range ms {
			workspaces = append(workspaces, x.Workspace)
		}
	}
	zw := zip.NewWriter(w)
	for _, ws := range workspaces {
		ids, _, err := s.readableIdeas(ctx, p, ws.ID)
		if err != nil {
			return err
		}
		idx, err := s.st.IndexedIdeas(ctx, ids)
		if err != nil {
			return err
		}
		mw := ManifestWorkspace{ID: ws.ID, Name: ws.Name, Type: ws.Type, Ideas: []ManifestIdea{}}
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			file := "workspaces/" + ws.ID + "/" + id + ".bundle"
			if j.Kind == "workspace" {
				file = "ideas/" + id + ".bundle"
			}
			fw, err := zw.CreateHeader(&zip.FileHeader{Name: file, Method: zip.Store, Modified: s.now()}) // packs are compressed
			if err != nil {
				return err
			}
			if err := s.repos.WriteBundle(ws.ID, id, fw); err != nil {
				return err
			}
			x := idx[id]
			mw.Ideas = append(mw.Ideas, ManifestIdea{ID: id, Title: x.Title, Status: x.Status, File: file})
		}
		m.Workspaces = append(m.Workspaces, mw)
	}
	if j.Kind == "account" {
		data, err := s.accountData(ctx, j.UserID)
		if err != nil {
			return err
		}
		if err := writeJSON(zw, "account.json", data, s.now()); err != nil {
			return err
		}
	}
	if err := writeJSON(zw, "manifest.json", m, s.now()); err != nil {
		return err
	}
	readme := "GoPensieve export\n\nEvery idea is a Git bundle with its complete history. Read one with\n\n" +
		"    git clone <file>.bundle <directory>\n\nor import the archive into another GoPensieve instance (Ideas → Import).\n"
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: "README.txt", Method: zip.Deflate, Modified: s.now()})
	if err != nil {
		return err
	}
	if _, err := io.WriteString(fw, readme); err != nil {
		return err
	}
	return zw.Close()
}

func writeJSON(zw *zip.Writer, name string, v any, at time.Time) error {
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: at})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(fw)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// accountData collects the personal data of an account (docs/en/operations.md):
// profile, memberships, sessions and MCP authorizations, without secrets.
func (s *Service) accountData(ctx context.Context, userID string) (map[string]any, error) {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil {
		return nil, err
	}
	ms, err := s.st.Memberships(ctx, s.st.DB.R, userID)
	if err != nil {
		return nil, err
	}
	type membership struct {
		Workspace string `json:"workspace"`
		Name      string `json:"name"`
		Type      string `json:"type"`
		Role      string `json:"role"`
	}
	memberships := []membership{}
	for _, m := range ms {
		memberships = append(memberships, membership{m.ID, m.Name, m.Type, m.Role})
	}
	type session struct {
		CreatedAt  time.Time `json:"created_at"`
		LastSeenAt time.Time `json:"last_seen_at"`
		IP         string    `json:"ip"`
		UserAgent  string    `json:"user_agent"`
	}
	sessions := []session{}
	if list, err := s.st.UserSessions(ctx, userID, s.now()); err == nil {
		for _, x := range list {
			sessions = append(sessions, session{x.CreatedAt, x.LastSeenAt, x.IP, x.UserAgent})
		}
	}
	grants := []ExportGrant{}
	if s.opt.ListGrants != nil {
		if g, err := s.opt.ListGrants(ctx, userID); err == nil {
			grants = append(grants, g...)
		}
	}
	mfa := false
	if m, err := s.st.UserMFA(ctx, userID); err == nil {
		mfa = m.Enabled
	}
	return map[string]any{
		"account": map[string]any{"id": u.ID, "email": u.Email, "name": u.Name, "locale": u.Locale, "instance_role": u.InstanceRole,
			"created_at": u.CreatedAt, "last_login_at": u.LastLoginAt, "two_factor": mfa},
		"memberships":        memberships,
		"sessions":           sessions,
		"mcp_authorizations": grants,
		"note": "Passwords, second-factor secrets and tokens are never exported. Other members' data is not included; " +
			"commit authors inside the bundles are shown by name as recorded in the history.",
	}, nil
}

// CleanupExports deletes expired exports and orphaned files.
func (s *Service) CleanupExports(ctx context.Context) error {
	if _, err := s.st.DeleteExpiredExports(ctx, s.now()); err != nil {
		return err
	}
	known, err := s.st.ExportJobIDs(ctx)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(s.opt.Export.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name(), ".part")
		if !known[id] {
			if err := os.Remove(filepath.Join(s.opt.Export.Dir, e.Name())); err != nil {
				return fmt.Errorf("remove export %s: %w", e.Name(), err)
			}
		}
	}
	return nil
}
