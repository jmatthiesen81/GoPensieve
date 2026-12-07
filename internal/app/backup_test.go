package app

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopensieve/internal/adminsock"
	"gopensieve/internal/config"
	"gopensieve/internal/service"
)

func mcpPrincipal(userID string, ws ...string) service.Principal {
	return service.Principal{UserID: userID, ClientID: "c", Grant: &service.Grant{Workspaces: ws, Scopes: []string{
		service.ScopeIdeasRead, service.ScopeIdeasWrite, service.ScopeDocumentsRead, service.ScopeDocumentsWrite, service.ScopeHistoryRead}}}
}

// AC-12, AC-24, AC-25: a backup restores history, users and rights; data
// written after the backup is replaced, deletions after the backup stay.
func TestBackupAndRestore(t *testing.T) {
	ctx := context.Background()
	h := start(t, "DELETION_GRACE_DAYS", "0")
	a := h.app
	alex, err := a.Svc.CreateAccount(ctx, service.NewAccount{Email: "alex@example.org", Name: "Alex", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	bo, _ := a.Svc.CreateAccount(ctx, service.NewAccount{Email: "bo@example.org", Name: "Bo", Password: "correct horse battery"})
	ws, _ := a.Store.PersonalWorkspace(ctx, a.DB.R, alex.ID)
	p := mcpPrincipal(alex.ID, ws.ID)
	kept, err := a.Svc.CreateIdea(ctx, p, service.CreateIdeaRequest{WorkspaceID: ws.ID, Title: "Kept", Summary: "Before the backup"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Svc.ApplyChangeset(ctx, p, service.ChangesetRequest{WorkspaceID: ws.ID, IdeaID: kept.IdeaID, BaseCommit: kept.Commit,
		Message: "Second", Changes: []service.FileChange{{Path: "notes.md", Operation: "create", Content: "# Notes\n"}}}); err != nil {
		t.Fatal(err)
	}

	out, err := a.AdminCommand(ctx, adminRequest("backup", "target", "nightly"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(a.Cfg.DataDir, "backups", "nightly.tar.gz")
	if !strings.Contains(out, file) {
		t.Fatalf("backup output: %s", out)
	}
	names := tarNames(t, file)
	for _, want := range []string{"manifest.json", "database.sqlite", "keys/secret.key"} {
		if !names[want] {
			t.Fatalf("backup misses %s: %v", want, names)
		}
	}

	// After the backup: a new idea and a deleted account.
	lost, _ := a.Svc.CreateIdea(ctx, p, service.CreateIdeaRequest{WorkspaceID: ws.ID, Title: "Lost", Summary: "After the backup"})
	if err := a.Svc.DeleteAccount(ctx, bo.ID, service.DeleteAccountRequest{Password: "correct horse battery"}); err != nil {
		t.Fatal(err)
	}
	if n, err := a.Svc.RunDeletions(ctx); err != nil || n != 2 {
		t.Fatalf("purge: %d %v", n, err)
	}

	cfg := a.Cfg
	h.srv.Close()
	a.Close()
	if _, err := Restore(ctx, cfg, "test", "nightly.tar.gz", slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	b, err := Open(ctx, cfg, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	d, err := b.Svc.Idea(ctx, service.Session(alex.ID), ws.ID, kept.IdeaID)
	if err != nil || d.Summary.Title != "Kept" {
		t.Fatalf("restored idea: %+v %v", d, err)
	}
	if log, _ := b.Repos.Log(ws.ID, kept.IdeaID, "", 0); len(log) != 2 {
		t.Fatalf("restored history: %d commits", len(log))
	}
	if _, err := b.Svc.Idea(ctx, service.Session(alex.ID), ws.ID, lost.IdeaID); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("idea from after the backup: %v", err)
	}
	if l, err := b.Svc.ListIdeas(ctx, service.Session(alex.ID), ws.ID, service.ListQuery{Text: "notes"}); err != nil || len(l.Items) != 1 {
		t.Fatalf("search after restore: %+v %v", l, err)
	}
	if _, err := b.Svc.Authenticate(ctx, "alex@example.org", "correct horse battery"); err != nil {
		t.Fatalf("restored user cannot sign in: %v", err)
	}
	if _, err := b.Svc.Authenticate(ctx, "bo@example.org", "correct horse battery"); err == nil {
		t.Fatal("account deleted after the backup came back")
	}
	entries, _ := os.ReadDir(cfg.DataDir)
	aside := false
	for _, e := range entries {
		aside = aside || strings.HasPrefix(e.Name(), "pre-restore-")
	}
	if !aside {
		t.Fatal("the replaced data was not kept")
	}
}

func TestRestoreRejectsForeignArchives(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	t.Setenv("PRIVACY_URL", "https://ideas.netinventors.test/privacy")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	evil := filepath.Join(dir, "evil.tar.gz")
	f, _ := os.Create(evil)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "../escape", Mode: 0o600, Size: 1, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	f.Close()
	if _, err := Restore(ctx, cfg, "test", evil, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil || !strings.Contains(err.Error(), "invalid path") {
		t.Fatalf("path traversal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); err == nil {
		t.Fatal("file written outside the data directory")
	}
}

func tarNames(t *testing.T, file string) map[string]bool {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	out := map[string]bool{}
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		out[h.Name] = true
	}
	return out
}

func adminRequest(cmd string, kv ...string) adminsock.Request {
	args := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		args[kv[i]] = kv[i+1]
	}
	return adminsock.Request{Command: cmd, Args: args}
}
