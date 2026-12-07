// Package web serves the read-only web interface (docs/en/web.md).
package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"gopensieve/internal/apperr"
	"gopensieve/internal/i18n"
	"gopensieve/internal/markdown"
	"gopensieve/internal/view"
	assets "gopensieve/web"
)

const langCookie = "gopensieve_lang"

// Options configure the web server.
type Options struct {
	// UploadDir holds uploads while they are imported (default: os.TempDir).
	UploadDir string
	// Source provides the read models. Without a source only health checks
	// and static assets are served.
	Source view.Source
	// Backend provides sessions and live data. Exactly one of Source (demo)
	// and Backend (production) is set; with neither, only health checks and
	// static assets are served.
	Backend Backend
	BaseURL string // public base URL, for same-origin checks
	// TrustedProxies may set X-Forwarded-For; PrivacyURL and ImprintURL
	// are linked on every page (docs/en/operations.md).
	TrustedProxies []*net.IPNet
	PrivacyURL     string
	ImprintURL     string
	Bundle         *i18n.Bundle
	DefaultLocale  string
	Demo           bool
	Version        string
	SecureCookies  bool
	Ready          func(context.Context) error
	Logger         *slog.Logger
	Now            func() time.Time
}

// Server is the HTTP handler of the web interface.
type Server struct {
	opt   Options
	pages map[string]*template.Template
	md    *markdown.Renderer
	mux   *http.ServeMux
}

// New parses all templates and registers the routes.
func New(opt Options) (*Server, error) {
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	s := &Server{opt: opt, md: markdown.New(), mux: http.NewServeMux()}
	if err := s.parseTemplates(); err != nil {
		return nil, err
	}
	s.routes()
	return s, nil
}

func (s *Server) parseTemplates() error {
	pages, err := fs.Glob(assets.Templates, "templates/pages/*.html")
	if err != nil {
		return err
	}
	s.pages = map[string]*template.Template{}
	for _, p := range pages {
		name := strings.TrimSuffix(path.Base(p), ".html")
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(assets.Templates,
			"templates/layout.html", "templates/partials/*.html", p)
		if err != nil {
			return fmt.Errorf("template %s: %w", name, err)
		}
		s.pages[name] = t
	}
	return nil
}

func (s *Server) routes() {
	static, _ := fs.Sub(assets.Static, "static")
	fileServer := http.FileServerFS(static)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(fileServer)))
	s.mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/img/favicon.ico"
		cacheStatic(fileServer).ServeHTTP(w, r2)
	})
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	s.mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if s.opt.Ready != nil {
			if err := s.opt.Ready(r.Context()); err != nil {
				s.opt.Logger.Warn("not ready", "err", err)
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("not ready\n"))
				return
			}
		}
		_, _ = w.Write([]byte("ready\n"))
	})
	if s.opt.Source == nil && s.opt.Backend == nil {
		return
	}
	s.mux.HandleFunc("GET /lang/{code}", s.setLanguage)
	s.mux.HandleFunc("GET /{$}", s.home)
	if s.opt.Demo {
		s.mux.HandleFunc("GET /login", s.authPage("login"))
		s.mux.HandleFunc("GET /register", s.authPage("register"))
		s.mux.HandleFunc("GET /mfa", s.authPage("mfa"))
		s.mux.HandleFunc("GET /oauth/consent", s.consent)
	} else {
		s.registerLive()
	}
	s.mux.HandleFunc("GET /workspaces", s.workspaces)
	s.mux.HandleFunc("GET /w/{ws}/{$}", s.dashboard)
	s.mux.HandleFunc("GET /w/{ws}/ideas", s.ideas)
	s.mux.HandleFunc("GET /w/{ws}/ideas/{id}/{$}", s.idea)
	s.mux.HandleFunc("GET /w/{ws}/ideas/{id}/doc/{path...}", s.document)
	s.mux.HandleFunc("GET /w/{ws}/ideas/{id}/raw/{path...}", s.raw)
	s.mux.HandleFunc("GET /w/{ws}/ideas/{id}/history", s.history)
	s.mux.HandleFunc("GET /w/{ws}/ideas/{id}/commits/{sha}", s.changeset)
	s.mux.HandleFunc("GET /w/{ws}/ideas/{id}/entries/{kind}", s.entries)
	s.mux.HandleFunc("GET /w/{ws}/settings", s.settings)
	s.mux.HandleFunc("GET /account", s.account)
	s.mux.HandleFunc("GET /account/exports", s.exports)
	s.mux.HandleFunc("GET /account/delete", s.deleteAccountPage)
	s.mux.HandleFunc("GET /w/{ws}/delete", s.deleteWorkspacePage)
	s.mux.HandleFunc("GET /w/{ws}/import", s.importPage)
	s.mux.HandleFunc("GET /admin", s.admin)
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { s.notFound(w, r) })
}

// ServeHTTP applies the security headers and recovers from panics.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; "+
		"object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	// Private content: never indexed, also for non-HTML responses.
	h.Set("X-Robots-Tag", "noindex, nofollow")
	defer func() {
		if v := recover(); v != nil {
			s.opt.Logger.Error("panic", "path", r.URL.Path, "panic", v)
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	}()
	s.mux.ServeHTTP(w, r)
}

func cacheStatic(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") != "" {
			// Versioned URL: the content never changes under this URL.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		h.ServeHTTP(w, r)
	})
}

// page is the data passed to every template.
type page struct {
	L          *i18n.Localizer
	Locales    []string
	Title      string
	Section    string
	Chrome     bool
	User       *view.User
	Workspaces []view.Workspace
	WS         *view.Workspace
	Idea       *view.IdeaSummary
	IdeaTab    string
	Demo       bool
	Version    string
	Now        time.Time
	Path       string
	Data       any
	CSRF       string
	// Refresh asks the script to poll the page after n seconds (pending
	// exports); without script the user reloads.
	Refresh    int
	MCPURL     string
	PrivacyURL string
	ImprintURL string
	Notice     string // translated confirmation after an action
	Error      string // translated error after an action
	src        view.Source
	features   map[string]bool
}

// Has reports whether an action is available: in the demo every action is
// shown (disabled), in production only implemented and enabled ones.
func (p *page) Has(feature string) bool { return p.Demo || p.features[feature] }

func (s *Server) localizer(r *http.Request, u *view.User) *i18n.Localizer {
	b := s.opt.Bundle
	if u != nil && b.Has(u.Locale) {
		return b.Localizer(u.Locale)
	}
	if c, err := r.Cookie(langCookie); err == nil && b.Has(c.Value) {
		return b.Localizer(c.Value)
	}
	if code, ok := b.Negotiate(r.Header.Get("Accept-Language")); ok {
		return b.Localizer(code)
	}
	return b.Localizer(s.opt.DefaultLocale)
}

// newPage builds the common page data for a signed-in view.
func (s *Server) newPage(r *http.Request, section string) (*page, error) {
	ctx := r.Context()
	src, csrf, err := s.source(r)
	if err != nil {
		return nil, err
	}
	u, err := src.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	wss, err := src.Workspaces(ctx)
	if err != nil {
		return nil, err
	}
	p := &page{
		L: s.localizer(r, &u), Locales: s.opt.Bundle.Locales(), Section: section, Chrome: true,
		User: &u, Workspaces: wss, Demo: s.opt.Demo, Version: s.opt.Version, Now: s.opt.Now(), Path: r.URL.RequestURI(),
		CSRF: csrf, src: src, MCPURL: s.mcpURL(), features: s.features(),
	}
	p.Notice, p.Error = s.flash(r, p.L)
	if id := r.PathValue("ws"); id != "" {
		for i := range wss {
			if wss[i].ID == id {
				p.WS = &wss[i]
			}
		}
		if p.WS == nil {
			return nil, view.ErrNotFound
		}
	}
	return p, nil
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, p *page, status int) {
	t, ok := s.pages[name]
	if !ok {
		s.fail(w, r, fmt.Errorf("unknown template %q", name))
		return
	}
	p.PrivacyURL, p.ImprintURL = s.opt.PrivacyURL, s.opt.ImprintURL
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout.html", p); err != nil {
		s.fail(w, r, fmt.Errorf("render %s: %w", name, err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Language", p.L.Code())
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errNoSession):
		s.redirectToLogin(w, r)
		return
	case errors.Is(err, errMFAPending):
		http.Redirect(w, r, "/mfa?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return
	case errors.Is(err, errMFASetup):
		http.Redirect(w, r, "/account/mfa", http.StatusSeeOther)
		return
	}
	if errors.Is(err, view.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	s.opt.Logger.Error("request failed", "path", r.URL.Path, "err", err)
	p := &page{L: s.localizer(r, nil), Locales: s.opt.Bundle.Locales(), Demo: s.opt.Demo, Version: s.opt.Version, Now: s.opt.Now(), Path: r.URL.RequestURI()}
	p.Title = p.L.T("error.server.title")
	p.Data = errorData{Code: 500, Title: p.L.T("error.server.title"), Text: p.L.T("error.server.text")}
	if t, ok := s.pages["error"]; ok {
		var buf bytes.Buffer
		if t.ExecuteTemplate(&buf, "layout.html", p) == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = buf.WriteTo(w)
			return
		}
	}
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

type errorData struct {
	Code        int
	Title, Text string
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "")
	if err != nil {
		p = &page{L: s.localizer(r, nil), Locales: s.opt.Bundle.Locales(), Demo: s.opt.Demo, Version: s.opt.Version, Now: s.opt.Now(), Path: r.URL.RequestURI()}
	}
	p.WS = nil
	p.Title = p.L.T("error.notfound.title")
	p.Data = errorData{Code: 404, Title: p.L.T("error.notfound.title"), Text: p.L.T("error.notfound.text")}
	s.render(w, r, "error", p, http.StatusNotFound)
}

// localRedirect accepts only same-site absolute paths.
func localRedirect(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	if u, err := url.Parse(next); err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return next
}

func (s *Server) setLanguage(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if s.opt.Bundle.Has(code) {
		http.SetCookie(w, &http.Cookie{
			Name: langCookie, Value: code, Path: "/", MaxAge: 365 * 24 * 3600,
			HttpOnly: true, Secure: s.opt.SecureCookies, SameSite: http.SameSiteLaxMode,
		})
	}
	http.Redirect(w, r, localRedirect(r.URL.Query().Get("next")), http.StatusSeeOther)
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	src, _, err := s.source(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	wss, err := src.Workspaces(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(wss) == 0 {
		http.Redirect(w, r, "/workspaces", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/w/"+wss[0].ID+"/", http.StatusSeeOther)
}

func (s *Server) authPage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := &page{L: s.localizer(r, nil), Locales: s.opt.Bundle.Locales(), Demo: s.opt.Demo, Version: s.opt.Version, Now: s.opt.Now(), Path: r.URL.RequestURI()}
		p.Title = p.L.T("auth." + name + ".title")
		p.features = map[string]bool{}
		switch name {
		case "register":
			inv := &Invitation{Email: "new.colleague@example.org", WorkspaceName: "Platform Team", Role: "member", InviterName: "Alex Morgan"}
			p.Data = registerData{Mode: "invite", Invite: "demo", Email: inv.Email, EmailFixed: true, Invitation: inv}
		case "mfa":
			p.Data = map[string]string{"Next": "/"}
		default:
			p.Data = loginData{Next: "/", Mode: "invite"}
		}
		s.render(w, r, name, p, http.StatusOK)
	}
}

func (s *Server) consent(w http.ResponseWriter, r *http.Request) {
	p := &page{L: s.localizer(r, nil), Locales: s.opt.Bundle.Locales(), Demo: s.opt.Demo, Version: s.opt.Version, Now: s.opt.Now(), Path: r.URL.RequestURI()}
	u, err := s.opt.Source.CurrentUser(r.Context()) // demo only
	if err != nil {
		s.fail(w, r, err)
		return
	}
	wss, err := s.opt.Source.Workspaces(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.User = &u
	p.L = s.localizer(r, &u)
	p.Title = p.L.T("consent.title")
	p.Data = map[string]any{
		"Client":     "Claude Code",
		"ClientURI":  "https://claude.com/claude-code",
		"Redirect":   "http://127.0.0.1:53682/callback",
		"Workspaces": wss,
		"Read":       []string{"workspaces:read", "ideas:read", "documents:read", "history:read"},
		"Write":      []string{"ideas:write", "documents:write", "progress:write"},
	}
	s.render(w, r, "consent", p, http.StatusOK)
}

func (s *Server) workspaces(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "workspaces")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("workspaces.title")
	s.render(w, r, "workspaces", p, http.StatusOK)
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "dashboard")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := p.src.Dashboard(r.Context(), p.WS.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("dashboard.title")
	p.Data = d
	s.render(w, r, "dashboard", p, http.StatusOK)
}

type ideasData struct {
	Query    view.IdeaQuery
	Result   view.IdeaPage
	Statuses []view.Status
}

func (s *Server) ideas(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "ideas")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	query := view.IdeaQuery{
		Text: strings.TrimSpace(q.Get("q")), Tag: q.Get("tag"), Sort: q.Get("sort"),
		IncludeInactive: q.Get("all") == "1", Page: page, PageSize: 20,
	}
	for _, st := range view.AllStatuses {
		if string(st) == q.Get("status") {
			query.Status = st
		}
	}
	if len(query.Text) > 200 {
		query.Text = query.Text[:200]
	}
	res, err := p.src.Ideas(r.Context(), p.WS.ID, query)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("ideas.title")
	p.Data = ideasData{Query: query, Result: res, Statuses: view.AllStatuses}
	s.render(w, r, "ideas", p, http.StatusOK)
}

func (s *Server) ideaPage(r *http.Request, tab string) (*page, error) {
	p, err := s.newPage(r, "ideas")
	if err != nil {
		return nil, err
	}
	d, err := p.src.Idea(r.Context(), p.WS.ID, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	p.Idea = &d.IdeaSummary
	p.IdeaTab = tab
	p.Data = d
	return p, nil
}

func (s *Server) idea(w http.ResponseWriter, r *http.Request) {
	p, err := s.ideaPage(r, "overview")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.Idea.Title
	s.render(w, r, "idea", p, http.StatusOK)
}

type documentData struct {
	Doc         view.Document
	HTML        template.HTML
	TOC         []view.Heading
	Frontmatter []markdown.Field
	ShowSource  bool
}

func (s *Server) document(w http.ResponseWriter, r *http.Request) {
	p, err := s.ideaPage(r, "documents")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	at := r.URL.Query().Get("at")
	doc, err := p.src.Document(r.Context(), p.WS.ID, p.Idea.ID, r.PathValue("path"), at)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	commitParam := ""
	if doc.Historical {
		commitParam = doc.Commit
	}
	wsID, ideaID := p.WS.ID, p.Idea.ID
	res, err := s.md.Render(doc.Raw, doc.Path, func(target, frag string) string {
		u := docURL(wsID, ideaID, target, commitParam)
		if frag != "" {
			u += "#" + frag
		}
		return u
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = doc.Title + " · " + p.Idea.Title
	// The HTML has been sanitized by the markdown renderer.
	p.Data = documentData{Doc: doc, HTML: template.HTML(res.HTML), TOC: res.TOC, Frontmatter: res.Frontmatter, ShowSource: r.URL.Query().Get("source") == "1"}
	s.render(w, r, "document", p, http.StatusOK)
}

func (s *Server) raw(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "ideas")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	doc, err := p.src.Document(r.Context(), p.WS.ID, r.PathValue("id"), r.PathValue("path"), r.URL.Query().Get("at"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(doc.Path)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(doc.Raw))
}

type historyData struct {
	Path    string
	Commits []view.Commit
	Page    int
	HasMore bool
}

// historyPageSize is the number of commits per history page.
const historyPageSize = 30

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	p, err := s.ideaPage(r, "history")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	filter := r.URL.Query().Get("path")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = min(max(page, 1), 1000)
	hp, err := p.src.History(r.Context(), p.WS.ID, p.Idea.ID, view.HistoryQuery{Path: filter, Page: page, PageSize: historyPageSize})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("history.title") + " · " + p.Idea.Title
	p.Data = struct {
		view.IdeaDetail
		historyData
	}{p.Data.(view.IdeaDetail), historyData{Path: filter, Commits: hp.Commits, Page: hp.Page, HasMore: hp.HasMore}}
	s.render(w, r, "history", p, http.StatusOK)
}

type changesetData struct {
	view.Changeset
	Split bool
	File  string // only this file, without the overview limit
	// Hidden is the number of files not shown because the total limit was reached.
	Hidden int
}

// Diff limits (docs/en/operations.md): large changesets stay fast and readable; a
// truncated file can be opened on its own with a much higher limit.
const (
	diffLinesPerFile = 800
	diffLinesTotal   = 3000
	diffLinesSingle  = 20000
)

// limitDiff truncates the hunks of a file to at most max lines.
func limitDiff(f *view.FileDiff, max int) int {
	n := 0
	for i := range f.Hunks {
		if n+len(f.Hunks[i].Lines) > max {
			f.Hunks[i].Lines = f.Hunks[i].Lines[:max-n]
			f.Hunks = f.Hunks[:i+1]
			if len(f.Hunks[i].Lines) == 0 {
				f.Hunks = f.Hunks[:i]
			}
			f.Truncated = true
			return max
		}
		n += len(f.Hunks[i].Lines)
	}
	return n
}

func (s *Server) changeset(w http.ResponseWriter, r *http.Request) {
	p, err := s.ideaPage(r, "history")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cs, err := p.src.Changeset(r.Context(), p.WS.ID, p.Idea.ID, r.PathValue("sha"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := changesetData{Split: r.URL.Query().Get("view") == "split", File: r.URL.Query().Get("file")}
	if d.File != "" {
		var only []view.FileDiff
		for _, f := range cs.Files {
			if f.Path == d.File {
				limitDiff(&f, diffLinesSingle)
				only = append(only, f)
			}
		}
		if len(only) == 0 {
			s.notFound(w, r)
			return
		}
		cs.Files = only
	} else {
		total := 0
		var shown []view.FileDiff
		for _, f := range cs.Files {
			if total >= diffLinesTotal {
				d.Hidden++
				f.Hunks, f.Truncated = nil, true
				shown = append(shown, f)
				continue
			}
			total += limitDiff(&f, min(diffLinesPerFile, diffLinesTotal-total))
			shown = append(shown, f)
		}
		cs.Files = shown
	}
	d.Changeset = cs
	p.Title = cs.Commit.Message + " · " + p.Idea.Title
	p.Data = d
	s.render(w, r, "changeset", p, http.StatusOK)
}

func (s *Server) entries(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "decisions" && kind != "questions" && kind != "progress" {
		s.notFound(w, r)
		return
	}
	p, err := s.ideaPage(r, kind)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	es, err := p.src.Entries(r.Context(), p.WS.ID, p.Idea.ID, strings.TrimSuffix(kind, "s"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("entries."+kind) + " · " + p.Idea.Title
	p.Data = map[string]any{"Kind": kind, "Entries": es}
	s.render(w, r, "entries", p, http.StatusOK)
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "settings")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ws, err := p.src.WorkspaceSettings(r.Context(), p.WS.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("settings.title")
	p.Data = ws
	s.render(w, r, "settings", p, http.StatusOK)
}

func (s *Server) account(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "account")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := p.src.Account(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("account.title")
	p.Data = a
	s.render(w, r, "account", p, http.StatusOK)
}

func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "admin")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !p.User.InstanceAdm {
		s.notFound(w, r)
		return
	}
	a, err := p.src.Admin(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("admin.title")
	p.Data = a
	s.render(w, r, "admin", p, http.StatusOK)
}

// mcpURL is the MCP endpoint shown in the connect instructions.
func (s *Server) mcpURL() string {
	if s.opt.BaseURL == "" {
		return "https://ideas.example.org/mcp"
	}
	return strings.TrimRight(s.opt.BaseURL, "/") + "/mcp"
}

// flash translates ?notice=<key> and ?error=<key> into messages. Only keys
// present in the catalog are shown, so no text can be injected via the URL.
func (s *Server) flash(r *http.Request, L *i18n.Localizer) (notice, errMsg string) {
	q := r.URL.Query()
	if k := q.Get("notice"); k != "" && s.opt.Bundle.Has(i18n.Reference) {
		if _, ok := s.opt.Bundle.Keys(i18n.Reference)["notice."+k]; ok {
			notice = L.T("notice." + k)
		}
	}
	if k := q.Get("error"); k != "" {
		if _, ok := s.opt.Bundle.Keys(i18n.Reference)["error."+k]; ok {
			errMsg = L.T("error." + k)
		} else {
			errMsg = L.T("error.invalid")
		}
	}
	return notice, errMsg
}

// errorText translates a service error for a form.
func (s *Server) errorText(L *i18n.Localizer, err error) string {
	if key := apperr.Key(err); key != "" {
		if _, ok := s.opt.Bundle.Keys(i18n.Reference)["error."+key]; ok {
			return L.T("error." + key)
		}
	}
	if errors.Is(err, ErrLoginLimited) {
		return L.T("auth.login.limited")
	}
	return L.T("error.invalid")
}
