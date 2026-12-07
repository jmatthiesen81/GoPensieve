// Package app wires configuration, storage, services and the HTTP adapters
// (web, OAuth, MCP) into the running application (docs/en/development.md).
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopensieve/internal/adminsock"
	"gopensieve/internal/auth"
	"gopensieve/internal/config"
	"gopensieve/internal/i18n"
	"gopensieve/internal/instancelock"
	"gopensieve/internal/mail"
	"gopensieve/internal/mcpserver"
	"gopensieve/internal/oauth"
	"gopensieve/internal/service"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/storage/sqlitedb"
	"gopensieve/internal/store"
	"gopensieve/internal/web"
)

// App is the running application.
type App struct {
	Cfg     *config.Config
	Log     *slog.Logger
	Version string
	DB      *sqlitedb.DB
	Repos   *gitrepo.Store
	Store   *store.Store
	Svc     *service.Service
	OAuth   *oauth.Server
	Web     *web.Server
	Started time.Time

	lock *instancelock.Lock
	mux  *http.ServeMux
}

// Open acquires the instance lock, opens storage, runs migrations and
// recovery, and builds the HTTP handlers.
func Open(ctx context.Context, cfg *config.Config, version string, log *slog.Logger) (*App, error) {
	lock, err := instancelock.Acquire(cfg.DataDir, version)
	if err != nil {
		return nil, err
	}
	a := &App{Cfg: cfg, Log: log, Version: version, lock: lock, Started: time.Now()}
	if err := a.open(ctx); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

func (a *App) open(ctx context.Context) error {
	var err error
	if a.DB, err = sqlitedb.Open(ctx, a.Cfg.DBPath); err != nil {
		return err
	}
	if a.Repos, err = gitrepo.New(a.Cfg.GitPath, filepath.Join(a.Cfg.DataDir, "tmp")); err != nil {
		return err
	}
	a.Store = store.New(a.DB)
	bundle, err := i18n.Load(i18n.Reference)
	if err != nil {
		return err
	}
	bundle.OnMissing = func(locale, key string) { a.Log.Warn("missing translation", "locale", locale, "key", key) }
	base := strings.TrimRight(a.Cfg.BaseURL.String(), "/")
	key, err := auth.LoadOrCreateKey(a.Cfg.SecretKeyFile)
	if err != nil {
		return fmt.Errorf("secret key: %w", err)
	}
	box, err := auth.NewSecretBox(key)
	if err != nil {
		return err
	}
	sender, err := mail.NewSMTP(mail.Config{Host: a.Cfg.SMTPHost, Port: a.Cfg.SMTPPort, From: a.Cfg.SMTPFrom,
		Username: a.Cfg.SMTPUsername, Password: a.Cfg.SMTPPassword, TLS: a.Cfg.SMTPTLS})
	if err != nil {
		return err
	}
	a.Svc = service.New(a.Store, a.Repos, service.Options{
		DefaultMaxIdeas:        a.Cfg.WorkspaceMaxIdeas,
		DefaultMaxStorageBytes: a.Cfg.WorkspaceMaxStorageBytes,
		MaxTeamWorkspaces:      a.Cfg.UserMaxTeamWorkspaces,
		Limits: service.Limits{MaxFileBytes: a.Cfg.MaxFileBytes, MaxChangesetBytes: a.Cfg.MaxChangesetBytes,
			MaxChangesetFiles: a.Cfg.MaxChangesetFiles},
		Quota: service.QuotaOptions{IdeaMaxFiles: a.Cfg.IdeaMaxFiles, InstanceMaxStorageBytes: a.Cfg.InstanceMaxStorageBytes,
			InstanceMaxUsers: a.Cfg.InstanceMaxUsers, MinFreeDiskBytes: a.Cfg.MinFreeDiskBytes,
			RequestsPerMinute: a.Cfg.RateLimitRequestsPerMin, WritesPerMinute: a.Cfg.RateLimitWritesPerMin,
			MaxParallelWrites: a.Cfg.MaxParallelWrites},
		DeletionGrace: time.Duration(a.Cfg.DeletionGraceDays) * 24 * time.Hour,
		JournalPath:   filepath.Join(a.Cfg.DataDir, "deletion-journal.jsonl"),
		TempDir:       filepath.Join(a.Cfg.DataDir, "tmp"),
		Export: service.ExportOptions{Dir: filepath.Join(a.Cfg.DataDir, "exports"), MaxBytes: a.Cfg.ExportMaxBytes,
			MaxPerUser: a.Cfg.ExportMaxJobsPerUser, MaxTotal: 100, Retention: time.Duration(a.Cfg.ExportRetentionHours) * time.Hour},
		ListGrants: func(ctx context.Context, userID string) ([]service.ExportGrant, error) {
			if a.OAuth == nil {
				return nil, nil
			}
			gs, err := a.OAuth.UserGrants(ctx, userID)
			if err != nil {
				return nil, err
			}
			out := make([]service.ExportGrant, 0, len(gs))
			for _, g := range gs {
				out = append(out, service.ExportGrant{Client: g.ClientName, ClientURI: g.ClientURI, Scopes: g.Scopes,
					Workspaces: g.Workspaces, CreatedAt: g.CreatedAt, LastUsedAt: g.LastUsedAt})
			}
			return out, nil
		},
		Version:                  a.Version,
		WorkspaceCreationEnabled: a.Cfg.WorkspaceCreationEnabled,
		RegistrationMode:         string(a.Cfg.RegistrationMode),
		MFARequired:              string(a.Cfg.MFARequired),
		BaseURL:                  base,
		Notifier:                 &notifier{sender: sender, bundle: bundle, fallback: a.Cfg.DefaultLocale, base: base},
		SecretBox:                box,
		RevokeGrants: func(ctx context.Context, userID string) error {
			if a.OAuth == nil {
				return nil
			}
			return a.OAuth.RevokeAllUserGrants(ctx, userID)
		},
		Logger: a.Log,
	})
	if _, err := a.Svc.Recover(ctx); err != nil {
		return fmt.Errorf("recovery: %w", err)
	}
	be := &backend{app: a}
	if a.Web, err = web.New(web.Options{
		Backend: be, BaseURL: base, UploadDir: filepath.Join(a.Cfg.DataDir, "tmp"), TrustedProxies: a.Cfg.TrustedProxies, PrivacyURL: a.Cfg.PrivacyURL, ImprintURL: a.Cfg.ImprintURL,
		Bundle: bundle, DefaultLocale: a.Cfg.DefaultLocale, Version: a.Version,
		SecureCookies: a.Cfg.BaseURL.Scheme == "https", Logger: a.Log, Ready: a.Ready,
	}); err != nil {
		return err
	}
	if a.OAuth, err = oauth.New(oauth.Config{Issuer: base, Resource: base + mcpserver.Path, Logger: a.Log, ClientIP: a.Web.ClientIP},
		a.DB, service.OAuthDirectory{S: a.Svc}, a.Web, a.Web); err != nil {
		return err
	}
	a.mux = http.NewServeMux()
	a.OAuth.Register(a.mux)
	mcpserver.Register(a.mux, mcpserver.Options{BaseURL: base, Version: a.Version, Verifier: a.OAuth.Verifier,
		Scopes: oauth.Scopes, Service: a.Svc, Logger: a.Log})
	a.mux.Handle("/", a.Web)
	return nil
}

// Handler returns the HTTP handler of the application.
func (a *App) Handler() http.Handler { return a.mux }

// Ready reports readiness: instance lock held, schema current, storage writable.
func (a *App) Ready(ctx context.Context) error {
	if !a.lock.Held() {
		return errors.New("instance lock lost")
	}
	if v, err := a.DB.SchemaVersion(ctx); err != nil || v != sqlitedb.LatestVersion() {
		return errors.New("database schema not current")
	}
	f, err := os.CreateTemp(filepath.Join(a.Cfg.DataDir, "tmp"), "ready-*")
	if err != nil {
		return errors.New("data directory not writable")
	}
	f.Close()
	return os.Remove(f.Name())
}

// Background runs periodic reconciliation and the admin socket until ctx ends.
func (a *App) Background(ctx context.Context) {
	go func() {
		if err := adminsock.Serve(ctx, a.Cfg.DataDir, a.AdminCommand, a.Log); err != nil {
			a.Log.Error("admin socket stopped", "err", err)
		}
	}()
	go a.Svc.ExportWorker(ctx)
	go func() {
		// Deletion job: due purges run every minute and once at startup.
		run := func() {
			if n, err := a.Svc.RunDeletions(ctx); err != nil {
				a.Log.Error("deletion job", "err", err)
			} else if n > 0 {
				a.Log.Info("deletions purged", "count", n)
			}
		}
		run()
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				run()
			}
		}
	}()
	go func() {
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if n, errs := a.Svc.Reconcile(ctx); n > 0 || errs > 0 {
					a.Log.Info("reconciliation", "reindexed", n, "errors", errs)
				}
				if err := a.Svc.PruneAuthFailures(ctx); err != nil {
					a.Log.Error("prune failed attempts", "err", err)
				}
				if n, err := a.OAuth.PruneClients(ctx, 24*time.Hour); err != nil {
					a.Log.Error("prune OAuth clients", "err", err)
				} else if n > 0 {
					a.Log.Info("unused OAuth clients removed", "count", n)
				}
				if err := a.Svc.CleanupExports(ctx); err != nil {
					a.Log.Error("clean up exports", "err", err)
				}
				if n, err := a.Svc.PrunePendingAccounts(ctx, time.Duration(a.Cfg.PendingAccountDays)*24*time.Hour); err != nil {
					a.Log.Error("prune unverified accounts", "err", err)
				} else if n > 0 {
					a.Log.Info("unverified accounts removed", "count", n)
				}
			}
		}
	}()
}

// Close releases all resources and the instance lock.
func (a *App) Close() {
	if a.DB != nil {
		_ = a.DB.Close()
	}
	_ = a.lock.Release()
}
