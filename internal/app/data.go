package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"gopensieve/internal/service"
	"gopensieve/internal/view"
	"gopensieve/internal/web"
)

// web.DataBackend: export, import and deletion.

func (b *backend) userID(ctx context.Context, token string) (string, error) {
	si, err := b.app.Svc.Session(ctx, token)
	if err != nil {
		return "", err
	}
	return si.UserID, nil
}

// dataErr maps service errors for the web layer.
func dataErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, service.ErrNotFound):
		return view.ErrNotFound
	case errors.Is(err, service.ErrForbidden):
		return view.ErrForbidden
	case errors.Is(err, service.ErrLimitExceeded):
		return fmt.Errorf("%w: %s", web.ErrImportLimit, strings.TrimPrefix(err.Error(), "LIMIT_EXCEEDED: "))
	case errors.Is(err, service.ErrInvalid):
		return fmt.Errorf("%w: %s", view.ErrInvalid, strings.TrimPrefix(err.Error(), "INVALID_INPUT: "))
	}
	return err
}

func (b *backend) RequestExport(ctx context.Context, token, kind, ws, idea string) error {
	uid, err := b.userID(ctx, token)
	if err != nil {
		return err
	}
	_, err = b.app.Svc.RequestExport(ctx, uid, kind, ws, idea)
	if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrForbidden) {
		return view.ErrNotFound
	}
	return err
}

func (b *backend) ExportFile(ctx context.Context, token, id string) (string, string, error) {
	uid, err := b.userID(ctx, token)
	if err != nil {
		return "", "", err
	}
	return b.app.Svc.ExportFile(ctx, uid, id)
}

func (b *backend) Import(ctx context.Context, token, ws string, f *os.File, size int64, name string, snapshot bool) (view.ImportResult, error) {
	uid, err := b.userID(ctx, token)
	if err != nil {
		return view.ImportResult{}, err
	}
	res, err := b.app.Svc.Import(ctx, uid, service.ImportRequest{WorkspaceID: ws, FileName: name, File: f, Size: size, Snapshot: snapshot})
	if err != nil {
		return view.ImportResult{}, dataErr(err)
	}
	out := view.ImportResult{Warnings: res.Warnings}
	for _, x := range res.Ideas {
		out.Ideas = append(out.Ideas, view.ImportedIdea{ID: x.IdeaID, Title: x.Title, Snapshot: x.Snapshot})
	}
	return out, nil
}

func (b *backend) ImportMaxBytes() int64 { return b.app.Cfg.ImportMaxBytes }

func (b *backend) DeleteAccount(ctx context.Context, token, password, code, ip string, teams map[string]string) error {
	uid, err := b.userID(ctx, token)
	if err != nil {
		return err
	}
	return viewErr(b.app.Svc.DeleteAccount(ctx, uid, service.DeleteAccountRequest{Password: password, Code: code, IP: ip, Teams: teams}))
}

func (b *backend) DeleteWorkspace(ctx context.Context, token, ws, password, code, ip string) error {
	uid, err := b.userID(ctx, token)
	if err != nil {
		return err
	}
	return viewErr(b.app.Svc.DeleteWorkspace(ctx, uid, ws, password, code, ip))
}

func (b *backend) AdminPurgeNow(ctx context.Context, token, id string) error {
	uid, err := b.userID(ctx, token)
	if err != nil {
		return err
	}
	return b.app.Svc.PurgeNow(ctx, uid, id)
}

// view.Source additions.

func (s *source) Exports(ctx context.Context) ([]view.Export, error) {
	jobs, err := s.app.Svc.UserExports(ctx, s.p.UserID)
	if err != nil {
		return nil, err
	}
	out := make([]view.Export, 0, len(jobs))
	for _, j := range jobs {
		e := j.Error
		if e != "" && e != "too_large" && e != "no_access" && e != "disk_full" {
			e = "other"
		}
		out = append(out, view.Export{ID: j.ID, Kind: j.Kind, Label: j.Label, Status: j.Status, Size: j.Size, Error: e,
			CreatedAt: j.CreatedAt, ExpiresAt: j.ExpiresAt})
	}
	return out, nil
}

func (s *source) DeletionPlan(ctx context.Context) (view.DeletionPlan, error) {
	p, err := s.app.Svc.AccountDeletionPlan(ctx, s.p.UserID)
	if err != nil {
		return view.DeletionPlan{}, viewErr(err)
	}
	out := view.DeletionPlan{PersonalIdeas: p.PersonalIdeas, OtherTeams: p.OtherTeams, PurgeAfter: p.PurgeAfter, NeedsCode: p.NeedsCode}
	for _, t := range p.SoleTeams {
		st := view.SoleTeam{ID: t.ID, Name: t.Name, Ideas: t.Ideas}
		for _, m := range t.Members {
			st.Members = append(st.Members, view.Member{UserID: m.User.ID, Name: m.User.Name, Email: m.User.Email, Role: m.Role})
		}
		out.SoleTeams = append(out.SoleTeams, st)
	}
	return out, nil
}

// lastBackup returns the time of the newest backup in <data>/backups.
func (a *App) lastBackup() time.Time {
	entries, err := os.ReadDir(a.backupDir())
	if err != nil {
		return time.Time{}
	}
	var times []time.Time
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tar.gz") {
			if info, err := e.Info(); err == nil {
				times = append(times, info.ModTime())
			}
		}
	}
	if len(times) == 0 {
		return time.Time{}
	}
	sort.Slice(times, func(i, j int) bool { return times[i].After(times[j]) })
	return times[0]
}
