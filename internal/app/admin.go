package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopensieve/internal/adminsock"
	"gopensieve/internal/service"
)

// AdminCommand executes a CLI command (via the admin socket or directly when
// no server is running).
func (a *App) AdminCommand(ctx context.Context, req adminsock.Request) (string, error) {
	switch req.Command {
	case "admin-create":
		u, err := a.Svc.BootstrapAdmin(ctx, service.NewAccount{
			Email: req.Args["email"], Name: req.Args["name"], Password: req.Args["password"], Locale: req.Args["locale"],
		})
		if errors.Is(err, service.ErrAdminExists) {
			return "", errors.New("an administrator already exists; create further accounts in the web interface")
		}
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("administrator %s created (personal workspace ready); sign in at %s/login", u.Email, a.Cfg.BaseURL), nil
	case "status":
		return a.status(ctx)
	case "reindex":
		n, errs := a.Svc.ReindexAll(ctx)
		return fmt.Sprintf("reindexed %d ideas, %d errors", n, errs), nil
	case "backup":
		return a.backup(ctx, req.Args["target"])
	case "quota":
		return a.quota(ctx, req.Args)
	}
	return "", fmt.Errorf("unknown command %q", req.Command)
}

func (a *App) status(ctx context.Context) (string, error) {
	v, err := a.DB.SchemaVersion(ctx)
	if err != nil {
		return "", err
	}
	users, err := a.Store.Users(ctx)
	if err != nil {
		return "", err
	}
	active, err := a.Store.IdeasByStatus(ctx, "active")
	if err != nil {
		return "", err
	}
	stale := 0
	for _, rec := range active {
		head, _ := a.Repos.Head(rec.WorkspaceID, rec.ID)
		if idx, _ := a.Store.IndexedCommit(ctx, rec.ID); idx != head {
			stale++
		}
	}
	q, _ := a.Store.QuarantineCount(ctx)
	var b strings.Builder
	fmt.Fprintf(&b, "version:        %s\n", a.Version)
	fmt.Fprintf(&b, "base url:       %s\n", a.Cfg.BaseURL)
	fmt.Fprintf(&b, "uptime:         %s\n", time.Since(a.Started).Round(time.Second))
	fmt.Fprintf(&b, "schema:         %d\n", v)
	fmt.Fprintf(&b, "registration:   %s\n", a.Cfg.RegistrationMode)
	fmt.Fprintf(&b, "accounts:       %d\n", len(users))
	fmt.Fprintf(&b, "ideas:          %d (%d index stale)\n", len(active), stale)
	fmt.Fprintf(&b, "quarantined:    %d\n", q)
	if open, err := a.Store.OpenJournal(ctx); err == nil {
		fmt.Fprintf(&b, "deletions:      %d pending\n", len(open))
	}
	fmt.Fprintf(&b, "storage:        %s used by repositories, %s free on disk\n", humanBytes(a.Svc.TotalStorage(ctx)), humanBytes(a.Svc.DiskFree()))
	if err := a.Ready(ctx); err != nil {
		fmt.Fprintf(&b, "ready:          no (%v)\n", err)
	} else {
		fmt.Fprintf(&b, "ready:          yes\n")
	}
	return b.String(), nil
}

// quota shows or sets the quota overrides of a workspace.
func (a *App) quota(ctx context.Context, args map[string]string) (string, error) {
	ws := args["workspace"]
	var ideas, storage *int64
	parse := func(key string) (*int64, error) {
		raw, ok := args[key]
		if !ok || raw == "" {
			return nil, nil
		}
		if raw == "default" {
			v := int64(-1)
			return &v, nil
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			return nil, fmt.Errorf("--%s must be a non-negative number or default", key)
		}
		return &v, nil
	}
	var err error
	if ideas, err = parse("max-ideas"); err != nil {
		return "", err
	}
	if storage, err = parse("max-storage-bytes"); err != nil {
		return "", err
	}
	q, err := a.Svc.WorkspaceQuota(ctx, ws, ideas, storage)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("workspace %s (%s)\nideas:   %d of %d%s\nstorage: %s of %s%s", q.ID, q.Name, q.Ideas, q.MaxIdeas, overridden(q.IdeasOverride),
		humanBytes(q.StorageBytes), humanBytes(q.MaxStorageBytes), overridden(q.StorageOverride)), nil
}

func overridden(b bool) string {
	if b {
		return " (set for this workspace)"
	}
	return " (instance default)"
}
