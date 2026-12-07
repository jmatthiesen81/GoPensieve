package web

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"gopensieve/internal/demo"
	"gopensieve/internal/i18n"
	"gopensieve/internal/view"
	assets "gopensieve/web"
)

const (
	wsTeam  = "019a8b2c-0000-7000-8000-0000000000b2"
	ideaSSH = "019a8b2c-0000-7000-8000-000000000001"
	ideaRAG = "019a8b2c-0000-7000-8000-00000000000a" // in another workspace
)

type missingRecorder struct {
	mu   sync.Mutex
	keys map[string]bool
}

func (m *missingRecorder) record(locale, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[locale+":"+key] = true
}

func newTestServer(t *testing.T) (*Server, *missingRecorder) {
	t.Helper()
	b, err := i18n.Load(i18n.Reference)
	if err != nil {
		t.Fatal(err)
	}
	rec := &missingRecorder{keys: map[string]bool{}}
	b.OnMissing = rec.record
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	s, err := New(Options{
		Source: demo.New(now, "test"), Bundle: b, DefaultLocale: "en", Demo: true, Version: "test",
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, rec
}

func get(t *testing.T, h http.Handler, path, lang string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr.Result()
}

func firstCommit(t *testing.T, s *Server) string {
	t.Helper()
	hp, err := s.opt.Source.History(t.Context(), wsTeam, ideaSSH, view.HistoryQuery{Page: 1, PageSize: 30})
	if err != nil || len(hp.Commits) < 2 {
		t.Fatalf("history: %v", err)
	}
	return hp.Commits[1].ID
}

// TestAllPagesRenderInAllLanguages renders every view in English and German
// and fails on errors or missing translations (docs/en/web.md, AC-29).
func TestAllPagesRenderInAllLanguages(t *testing.T) {
	s, rec := newTestServer(t)
	sha := firstCommit(t, s)
	idea := "/w/" + wsTeam + "/ideas/" + ideaSSH
	pages := []string{
		"/login", "/register", "/mfa", "/oauth/consent", "/workspaces",
		"/w/" + wsTeam + "/", "/w/" + wsTeam + "/ideas", "/w/" + wsTeam + "/ideas?q=zugriff&all=1",
		"/w/" + wsTeam + "/ideas?status=archived", "/w/" + wsTeam + "/ideas?q=nothingmatches",
		idea + "/", idea + "/doc/README.md", idea + "/doc/decisions/0001-ssh-certificates.md",
		idea + "/doc/requirements.md?source=1", idea + "/doc/README.md?at=" + sha,
		idea + "/history", idea + "/history?path=requirements.md",
		idea + "/commits/" + sha, idea + "/commits/" + sha + "?view=split", idea + "/commits/" + sha + "?file=requirements.md",
		idea + "/history?page=2",
		idea + "/entries/decisions", idea + "/entries/questions", idea + "/entries/progress",
		"/w/" + wsTeam + "/settings", "/w/019a8b2c-0000-7000-8000-0000000000a1/settings",
		"/account", "/admin", "/account/exports", "/account/delete",
		"/w/019a8b2c-0000-7000-8000-0000000000d4/delete", "/w/019a8b2c-0000-7000-8000-0000000000d4/settings",
		"/w/019a8b2c-0000-7000-8000-0000000000d4/", "/w/" + wsTeam + "/import",
	}
	for _, lang := range []string{"en", "de"} {
		for _, p := range pages {
			resp := get(t, s, p, lang)
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("%s %s: status %d\n%s", lang, p, resp.StatusCode, body)
				continue
			}
			if got := resp.Header.Get("Content-Language"); got != lang {
				t.Errorf("%s %s: Content-Language %q", lang, p, got)
			}
		}
	}
	for k := range rec.keys {
		t.Errorf("missing translation %s", k)
	}
}

func TestSecurityHeaders(t *testing.T) {
	s, _ := newTestServer(t)
	resp := get(t, s, "/w/"+wsTeam+"/", "")
	csp := resp.Header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff")
	}
}

// TestForeignObjectsAreNotFound checks that ideas of another workspace and
// unknown objects return the same neutral 404 (docs/en/security.md).
func TestForeignObjectsAreNotFound(t *testing.T) {
	s, _ := newTestServer(t)
	for _, p := range []string{
		"/w/" + wsTeam + "/ideas/" + ideaRAG + "/",
		"/w/" + wsTeam + "/ideas/" + ideaRAG + "/doc/README.md",
		"/w/unknown-workspace/",
		"/w/" + wsTeam + "/ideas/" + ideaSSH + "/doc/../../etc/passwd",
		"/w/" + wsTeam + "/ideas/" + ideaSSH + "/doc/missing.md",
		"/w/" + wsTeam + "/ideas/" + ideaSSH + "/commits/deadbeef",
		"/w/" + wsTeam + "/ideas/" + ideaSSH + "/entries/secrets",
	} {
		resp := get(t, s, p, "")
		// Paths with ".." are first redirected to their cleaned form, which
		// must stay inside the idea and then be a 404 as well.
		for i := 0; i < 3 && resp.StatusCode >= 300 && resp.StatusCode < 400; i++ {
			loc := resp.Header.Get("Location")
			if !strings.HasPrefix(loc, "/w/") {
				t.Fatalf("%s: redirect to %q leaves the workspace", p, loc)
			}
			resp = get(t, s, loc, "")
		}
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, resp.StatusCode)
		}
	}
}

func TestLanguageSwitchRejectsOpenRedirect(t *testing.T) {
	s, _ := newTestServer(t)
	for next, want := range map[string]string{
		"/w/x/ideas":         "/w/x/ideas",
		"https://evil.test/": "/",
		"//evil.test/":       "/",
		"/\\evil.test":       "/",
	} {
		resp := get(t, s, "/lang/de?next="+next, "")
		if loc := resp.Header.Get("Location"); loc != want {
			t.Errorf("next=%q: Location %q, want %q", next, loc, want)
		}
		if c := resp.Cookies(); len(c) != 1 || c[0].Value != "de" || !c[0].HttpOnly {
			t.Errorf("language cookie not set correctly: %+v", c)
		}
	}
}

func TestDocumentEscapesAndBlocksImages(t *testing.T) {
	s, _ := newTestServer(t)
	resp := get(t, s, "/w/"+wsTeam+"/ideas/"+ideaSSH+"/doc/architecture.md", "en")
	body, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(body), "<img src=\"http") {
		t.Error("external image rendered")
	}
	if !strings.Contains(string(body), `<table>`) {
		t.Error("GFM table not rendered")
	}
}

var (
	literalKey = regexp.MustCompile(`\.(?:T|N)[ (]"([a-z0-9_.:]+)"`)
	dynamicKey = regexp.MustCompile(`print "([a-z_.]+\.)"`)
	goKey      = regexp.MustCompile(`"((?:auth|entries|error|format|time|notice|mail)\.[a-z_.]*)"`)
)

// TestNoUnusedTranslationKeys fails if the reference catalog contains a key
// that no template or Go file uses (docs/en/web.md).
func TestNoUnusedTranslationKeys(t *testing.T) {
	used := map[string]bool{}
	var prefixes []string
	scan := func(src string) {
		for _, m := range literalKey.FindAllStringSubmatch(src, -1) {
			used[m[1]] = true
		}
		for _, m := range dynamicKey.FindAllStringSubmatch(src, -1) {
			prefixes = append(prefixes, m[1])
		}
		for _, m := range goKey.FindAllStringSubmatch(src, -1) {
			if strings.HasSuffix(m[1], ".") {
				prefixes = append(prefixes, m[1])
			} else {
				used[m[1]] = true
			}
		}
	}
	_ = fs.WalkDir(assets.Templates, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := fs.ReadFile(assets.Templates, p)
			scan(string(b))
		}
		return nil
	})
	for _, dir := range []string{".", "../i18n", "../app"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, _ := os.ReadFile(f)
			scan(string(b))
		}
	}
	b, _ := i18n.Load(i18n.Reference)
	for key := range b.Keys(i18n.Reference) {
		base := strings.TrimSuffix(strings.TrimSuffix(key, ".one"), ".other")
		if used[key] || used[base] {
			continue
		}
		dynamic := false
		for _, p := range prefixes {
			if strings.HasPrefix(key, p) {
				dynamic = true
				break
			}
		}
		if !dynamic {
			t.Errorf("translation key %q is not used", key)
		}
	}
}

func TestLimitDiff(t *testing.T) {
	f := view.FileDiff{Hunks: []view.Hunk{{Lines: make([]view.DiffLine, 5)}, {Lines: make([]view.DiffLine, 5)}, {Lines: make([]view.DiffLine, 5)}}}
	if n := limitDiff(&f, 7); n != 7 || !f.Truncated || len(f.Hunks) != 2 || len(f.Hunks[1].Lines) != 2 {
		t.Fatalf("n=%d truncated=%v hunks=%d", n, f.Truncated, len(f.Hunks))
	}
	g := view.FileDiff{Hunks: []view.Hunk{{Lines: make([]view.DiffLine, 3)}}}
	if n := limitDiff(&g, 10); n != 3 || g.Truncated {
		t.Fatal("small diff truncated")
	}
}
