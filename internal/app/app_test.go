package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopensieve/internal/adminsock"
	"gopensieve/internal/config"
	"gopensieve/internal/service"
)

type harness struct {
	t   *testing.T
	app *App
	srv *httptest.Server
	c   *http.Client
}

func start(t *testing.T, extra ...string) *harness {
	t.Helper()
	dir := t.TempDir()
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	env := map[string]string{"DATA_DIR": dir, "APP_BASE_URL": base, "MFA_REQUIRED": "none",
		"PRIVACY_URL": "https://ideas.netinventors.test/privacy"}
	for i := 0; i+1 < len(extra); i += 2 {
		env[extra[i]] = extra[i+1]
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	a, err := Open(context.Background(), cfg, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	srv.Config.Handler = a.Handler()
	srv.Start()
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &harness{t: t, app: a, srv: srv, c: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (h *harness) get(path string) (int, string, http.Header) {
	h.t.Helper()
	resp, err := h.c.Get(h.srv.URL + path)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func (h *harness) post(path string, form url.Values) (int, string, http.Header) {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", h.srv.URL)
	resp, err := h.c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

var csrfRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func TestEndToEndAdminLoginAndRealData(t *testing.T) {
	h := start(t)
	ctx := context.Background()
	out, err := h.app.AdminCommand(ctx, adminsock.Request{Command: "admin-create",
		Args: map[string]string{"email": "Admin@Example.org", "name": "Ada Admin", "password": "correct horse battery"}})
	if err != nil || !strings.Contains(out, "admin@example.org") {
		t.Fatalf("admin create: %q %v", out, err)
	}
	if _, err := h.app.AdminCommand(ctx, adminsock.Request{Command: "admin-create",
		Args: map[string]string{"email": "x@example.org", "name": "X", "password": "correct horse battery"}}); err == nil {
		t.Fatal("second bootstrap allowed")
	}

	// Without a session every page leads to the login.
	if code, _, hdr := h.get("/"); code != http.StatusSeeOther || !strings.HasPrefix(hdr.Get("Location"), "/login") {
		t.Fatalf("anonymous /: %d %s", code, hdr.Get("Location"))
	}
	if code, body, _ := h.post("/login", url.Values{"email": {"admin@example.org"}, "password": {"wrong password!!"}}); code != 401 ||
		!strings.Contains(body, "incorrect") {
		t.Fatalf("wrong password: %d", code)
	}
	if code, _, _ := h.post("/login", url.Values{"email": {"admin@example.org"}, "password": {"correct horse battery"}, "next": {"/workspaces"}}); code != 303 {
		t.Fatalf("login: %d", code)
	}

	// Content written through the services (as an MCP client would) shows up.
	u, _ := h.app.Store.UserByEmail(ctx, h.app.DB.R, "admin@example.org")
	ws, _ := h.app.Svc.Workspaces(ctx, service.Session(u.ID))
	p := service.Principal{UserID: u.ID, ClientID: "test", Grant: &service.Grant{Workspaces: []string{ws[0].ID},
		Scopes: []string{"ideas:write", "documents:write", "ideas:read"}}}
	res, err := h.app.Svc.CreateIdea(ctx, p, service.CreateIdeaRequest{WorkspaceID: ws[0].ID, Title: "Zugriffsverwaltung", Summary: "Rollen und Rechte"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.Svc.ApplyChangeset(ctx, p, service.ChangesetRequest{WorkspaceID: ws[0].ID, IdeaID: res.IdeaID, BaseCommit: res.Commit,
		Message: "Add decision", Changes: []service.FileChange{{Path: "decisions/0001-roles.md", Operation: "create",
			Content: "---\nschema_version: 1\nid: D-0001\ntitle: Four roles\nstatus: proposed\ndate: 2026-12-06\ndecided_by: null\n---\n\nOwner, admin, member, viewer.\n"}}}); err != nil {
		t.Fatal(err)
	}
	wsPath := "/w/" + ws[0].ID
	for _, path := range []string{"/workspaces", wsPath + "/", wsPath + "/ideas", wsPath + "/ideas?q=zugriff",
		wsPath + "/ideas/" + res.IdeaID + "/", wsPath + "/ideas/" + res.IdeaID + "/doc/README.md",
		wsPath + "/ideas/" + res.IdeaID + "/history", wsPath + "/ideas/" + res.IdeaID + "/entries/decisions",
		wsPath + "/ideas/" + res.IdeaID + "/commits/" + res.Commit, wsPath + "/settings", "/account", "/admin"} {
		code, body, _ := h.get(path)
		if code != 200 {
			t.Fatalf("%s: %d\n%s", path, code, body)
		}
		if strings.Contains(path, "/ideas") && !strings.Contains(path, "settings") && !strings.Contains(body, "Zugriffsverwaltung") {
			t.Errorf("%s does not show the idea", path)
		}
	}
	if _, body, _ := h.get(wsPath + "/ideas/" + res.IdeaID + "/entries/decisions"); !strings.Contains(body, "Four roles") {
		t.Error("decision not shown")
	}
	// Demo-only pages do not exist in production.
	if code, _, _ := h.get("/register"); code != 404 {
		t.Errorf("/register in production: %d", code)
	}

	// Actions need the CSRF token of the session.
	_, page, _ := h.get("/account")
	m := csrfRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no CSRF token on the account page")
	}
	if code, _, _ := h.post("/admin/reindex", url.Values{"csrf": {"forged"}}); code != 403 {
		t.Fatalf("forged CSRF accepted: %d", code)
	}
	if code, _, _ := h.post("/admin/reindex", url.Values{"csrf": {m[1]}}); code != 303 {
		t.Fatalf("reindex: %d", code)
	}
	if code, _, _ := h.post("/logout", url.Values{"csrf": {m[1]}}); code != 303 {
		t.Fatalf("logout: %d", code)
	}
	if code, _, _ := h.get("/account"); code != 303 {
		t.Fatalf("session still valid after logout: %d", code)
	}
}

func TestOAuthConsentUsesSessionAndTemplates(t *testing.T) {
	h := start(t)
	ctx := context.Background()
	h.app.AdminCommand(ctx, adminsock.Request{Command: "admin-create",
		Args: map[string]string{"email": "admin@example.org", "name": "Ada", "password": "correct horse battery"}})
	resp, err := h.c.Post(h.srv.URL+"/oauth/register", "application/json",
		strings.NewReader(`{"client_name":"Test Client","redirect_uris":["http://127.0.0.1:9/cb"],"token_endpoint_auth_method":"none"}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	clientID := regexp.MustCompile(`"client_id":"([^"]+)"`).FindStringSubmatch(string(b))[1]
	auth := "/oauth/authorize?" + url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"http://127.0.0.1:9/cb"},
		"code_challenge": {strings.Repeat("a", 43)}, "code_challenge_method": {"S256"}, "scope": {"workspaces:read ideas:read"}}.Encode()
	if code, _, hdr := h.get(auth); code != 303 || !strings.HasPrefix(hdr.Get("Location"), "/login?next=") {
		t.Fatalf("authorize without session: %d %s", code, hdr.Get("Location"))
	}
	h.post("/login", url.Values{"email": {"admin@example.org"}, "password": {"correct horse battery"}})
	code, body, _ := h.get(auth)
	if code != 200 || !strings.Contains(body, "Test Client") || !strings.Contains(body, `name="consent_token"`) || !strings.Contains(body, "Personal") {
		t.Fatalf("consent page: %d\n%s", code, body)
	}
}

func TestCLIWithoutRunningServer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	t.Setenv("PRIVACY_URL", "")
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "PRIVACY_URL is required") {
		t.Fatalf("missing PRIVACY_URL must stop the start: %v", err)
	}
	t.Setenv("PRIVACY_URL", "https://ideas.netinventors.test/privacy")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	a, err := Open(context.Background(), cfg, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.AdminCommand(context.Background(), adminsock.Request{Command: "backup", Args: map[string]string{"target": "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", "b.tar.gz")); err != nil {
		t.Fatalf("backup missing: %s", out)
	}
	if _, err := a.AdminCommand(context.Background(), adminsock.Request{Command: "backup", Args: map[string]string{"target": "../x"}}); err == nil {
		t.Fatal("path traversal in backup target")
	}
	// A second instance on the same data directory is refused (AC-33).
	if _, err := Open(context.Background(), cfg, "test", slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("second instance opened the data directory")
	}
	a.Close()
}
