package web

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"gopensieve/internal/view"
)

// DataBackend covers export, import and deletion (docs/en/operations.md).
type DataBackend interface {
	RequestExport(ctx context.Context, token, kind, workspaceID, ideaID string) error
	ExportFile(ctx context.Context, token, id string) (path, name string, err error)
	Import(ctx context.Context, token, workspaceID string, f *os.File, size int64, name string, snapshot bool) (view.ImportResult, error)
	ImportMaxBytes() int64
	DeleteAccount(ctx context.Context, token, password, code, ip string, teams map[string]string) error
	DeleteWorkspace(ctx context.Context, token, workspaceID, password, code, ip string) error
	AdminPurgeNow(ctx context.Context, token, id string) error
}

// ErrImportLimit is returned by Import for quota and size limits.
var ErrImportLimit = errors.New("import limit")

// registerData adds the live routes of export, import and deletion.
func (s *Server) registerData() {
	s.mux.HandleFunc("POST /w/{ws}/ideas/{id}/export", s.wsAction(func(ctx context.Context, t, ws string, r *http.Request) error {
		kind := "idea_zip"
		if r.PostForm.Get("format") == "bundle" {
			kind = "idea_bundle"
		}
		if err := s.opt.Backend.RequestExport(ctx, t, kind, ws, r.PathValue("id")); err != nil {
			return err
		}
		return redirectTo("/account/exports?notice=export_queued")
	}))
	s.mux.HandleFunc("POST /w/{ws}/export", s.wsAction(func(ctx context.Context, t, ws string, r *http.Request) error {
		if err := s.opt.Backend.RequestExport(ctx, t, "workspace", ws, ""); err != nil {
			return err
		}
		return redirectTo("/account/exports?notice=export_queued")
	}))
	s.mux.HandleFunc("POST /account/export", s.action(func(ctx context.Context, t string, r *http.Request) error {
		if err := s.opt.Backend.RequestExport(ctx, t, "account", "", ""); err != nil {
			return err
		}
		return redirectTo("/account/exports?notice=export_queued")
	}, "/account"))
	s.mux.HandleFunc("GET /exports/{id}", s.download)
	s.mux.HandleFunc("POST /account/delete", s.deleteAccountSubmit)
	s.mux.HandleFunc("POST /w/{ws}/delete", s.deleteWorkspaceSubmit)
	s.mux.HandleFunc("POST /w/{ws}/import", s.importSubmit)
	s.mux.HandleFunc("POST /admin/deletions/purge", s.action(func(ctx context.Context, t string, r *http.Request) error {
		return s.opt.Backend.AdminPurgeNow(ctx, t, r.PostForm.Get("id"))
	}, "/admin"))
}

// redirectTo makes an action redirect somewhere else than back.
type redirectTo string

func (r redirectTo) Error() string { return "redirect to " + string(r) }

// ---------- exports ----------

type exportsData struct {
	Exports []view.Export
}

func (s *Server) exports(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "account")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := p.src.Exports(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, e := range list {
		if e.Pending() {
			p.Refresh = 3 // app.js polls the list (no meta refresh: WCAG 2.2.1)
		}
	}
	p.Title = p.L.T("exports.title")
	p.Data = exportsData{Exports: list}
	s.render(w, r, "exports", p, http.StatusOK)
}

// download streams a finished export to its owner.
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		s.redirectToLogin(w, r)
		return
	}
	sess, err := s.opt.Backend.Open(r.Context(), c.Value)
	if err != nil || !sess.full() {
		s.redirectToLogin(w, r)
		return
	}
	path, name, err := s.opt.Backend.ExportFile(r.Context(), c.Value, r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		s.notFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctype := "application/zip"
	if strings.HasSuffix(name, ".bundle") {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, st.ModTime(), f)
}

// ---------- account deletion ----------

type deleteAccountData struct {
	Plan  view.DeletionPlan
	Error string
}

func (s *Server) deleteAccountPage(w http.ResponseWriter, r *http.Request) {
	s.renderDeleteAccount(w, r, "", http.StatusOK)
}

func (s *Server) renderDeleteAccount(w http.ResponseWriter, r *http.Request, errMsg string, status int) {
	p, err := s.newPage(r, "account")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	plan, err := p.src.DeletionPlan(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("delete.title")
	p.Data = deleteAccountData{Plan: plan, Error: errMsg}
	s.render(w, r, "account_delete", p, status)
}

func (s *Server) deleteAccountSubmit(w http.ResponseWriter, r *http.Request) {
	token, sess, ok := s.formSession(w, r, 16<<10)
	if !ok {
		return
	}
	_ = sess
	f := r.PostForm
	L := s.localizer(r, nil)
	if f.Get("confirm") != "yes" {
		s.renderDeleteAccount(w, r, L.T("delete.confirm_required"), http.StatusBadRequest)
		return
	}
	teams := map[string]string{}
	for k, v := range f {
		if id, ok := strings.CutPrefix(k, "team-"); ok && len(v) == 1 {
			teams[id] = v[0]
		}
	}
	if err := s.opt.Backend.DeleteAccount(r.Context(), token, f.Get("password"), f.Get("code"), s.clientIP(r), teams); err != nil {
		if errors.Is(err, view.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		s.renderDeleteAccount(w, r, s.errorText(L, err), http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.opt.SecureCookies, SameSite: http.SameSiteLaxMode})
	p := s.anonPage(r, "delete.done_title")
	s.notice(w, r, p, noticeData{Title: p.L.T("delete.done_title"), Text: p.L.T("delete.done_text"), Link: "/login", LinkText: p.L.T("auth.login.title")}, http.StatusOK)
}

// formSession checks session and CSRF of a form POST and returns the token.
func (s *Server) formSession(w http.ResponseWriter, r *http.Request, limit int64) (string, *Session, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		s.redirectToLogin(w, r)
		return "", nil, false
	}
	sess, err := s.opt.Backend.Open(r.Context(), c.Value)
	if err != nil || !sess.full() {
		s.redirectToLogin(w, r)
		return "", nil, false
	}
	if !s.checkCSRF(r, sess) {
		http.Error(w, "invalid or missing CSRF token", http.StatusForbidden)
		return "", nil, false
	}
	return c.Value, sess, true
}

// ---------- workspace deletion ----------

type deleteWorkspaceData struct {
	Settings   view.WorkspaceSettings
	NeedsCode  bool
	PurgeAfter string
	Error      string
}

func (s *Server) deleteWorkspacePage(w http.ResponseWriter, r *http.Request) {
	s.renderDeleteWorkspace(w, r, "", http.StatusOK)
}

func (s *Server) renderDeleteWorkspace(w http.ResponseWriter, r *http.Request, errMsg string, status int) {
	p, err := s.newPage(r, "settings")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.WS.Type != "team" || p.WS.Role != "owner" {
		s.notFound(w, r)
		return
	}
	ws, err := p.src.WorkspaceSettings(r.Context(), p.WS.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	plan, err := p.src.DeletionPlan(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("wsdelete.title")
	p.Data = deleteWorkspaceData{Settings: ws, NeedsCode: plan.NeedsCode, PurgeAfter: p.L.Date(plan.PurgeAfter), Error: errMsg}
	s.render(w, r, "workspace_delete", p, status)
}

func (s *Server) deleteWorkspaceSubmit(w http.ResponseWriter, r *http.Request) {
	token, _, ok := s.formSession(w, r, 16<<10)
	if !ok {
		return
	}
	f := r.PostForm
	L := s.localizer(r, nil)
	if f.Get("confirm") != "yes" {
		s.renderDeleteWorkspace(w, r, L.T("delete.confirm_required"), http.StatusBadRequest)
		return
	}
	if err := s.opt.Backend.DeleteWorkspace(r.Context(), token, r.PathValue("ws"), f.Get("password"), f.Get("code"), s.clientIP(r)); err != nil {
		if errors.Is(err, view.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		s.renderDeleteWorkspace(w, r, s.errorText(L, err), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/workspaces?notice=workspace_deleted", http.StatusSeeOther)
}

// ---------- import ----------

type importData struct {
	MaxBytes int64
	Result   *view.ImportResult
	Error    string
	Detail   string
}

func (s *Server) importPage(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage(r, "ideas")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.WS.Role == "viewer" {
		s.notFound(w, r)
		return
	}
	p.Title = p.L.T("import.title")
	p.Data = importData{MaxBytes: s.importLimit()}
	s.render(w, r, "import", p, http.StatusOK)
}

func (s *Server) importLimit() int64 {
	if s.opt.Backend != nil {
		return s.opt.Backend.ImportMaxBytes()
	}
	return 50 << 20
}

func (s *Server) importSubmit(w http.ResponseWriter, r *http.Request) {
	max := s.importLimit()
	r.Body = http.MaxBytesReader(w, r.Body, max+1<<20)
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		s.redirectToLogin(w, r)
		return
	}
	sess, err := s.opt.Backend.Open(r.Context(), c.Value)
	if err != nil || !sess.full() {
		s.redirectToLogin(w, r)
		return
	}
	p, err := s.newPage(r, "ideas")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("import.title")
	d := importData{MaxBytes: max}
	fail := func(msg, detail string, status int) {
		d.Error, d.Detail = msg, detail
		p.Data = d
		s.render(w, r, "import", p, status)
	}
	// The multipart body is parsed to a temporary file outside memory.
	mr, err := r.MultipartReader()
	if err != nil || !s.sameOrigin(r) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var csrf, name string
	snapshot := false
	var tmp *os.File
	defer func() {
		if tmp != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	var size int64
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			fail(p.L.T("import.too_large", "max", p.L.Bytes(max)), "", http.StatusRequestEntityTooLarge)
			return
		}
		switch part.FormName() {
		case "csrf":
			b, _ := io.ReadAll(io.LimitReader(part, 256))
			csrf = string(b)
		case "snapshot":
			snapshot = true
		case "file":
			if tmp != nil {
				continue
			}
			name = filepath.Base(part.FileName())
			if tmp, err = os.CreateTemp(s.opt.UploadDir, "upload-*"); err != nil {
				s.fail(w, r, err)
				return
			}
			n, err := io.Copy(tmp, io.LimitReader(part, max+1))
			if err != nil {
				fail(p.L.T("import.too_large", "max", p.L.Bytes(max)), "", http.StatusRequestEntityTooLarge)
				return
			}
			if n > max {
				fail(p.L.T("import.too_large", "max", p.L.Bytes(max)), "", http.StatusRequestEntityTooLarge)
				return
			}
			size = n
		}
		part.Close()
	}
	if csrf == "" || csrf != sess.CSRF {
		http.Error(w, "invalid or missing CSRF token", http.StatusForbidden)
		return
	}
	if tmp == nil || size == 0 {
		fail(p.L.T("import.no_file"), "", http.StatusBadRequest)
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.opt.Backend.Import(r.Context(), c.Value, p.WS.ID, tmp, size, name, snapshot)
	if err != nil {
		switch {
		case errors.Is(err, view.ErrNotFound):
			s.notFound(w, r)
		case errors.Is(err, view.ErrForbidden):
			fail(p.L.T("error.forbidden"), "", http.StatusForbidden)
		case errors.Is(err, ErrImportLimit):
			fail(p.L.T("import.limit"), err.Error(), http.StatusBadRequest)
		case errors.Is(err, view.ErrInvalid):
			fail(p.L.T("import.invalid"), err.Error(), http.StatusBadRequest)
		default:
			s.fail(w, r, err)
		}
		return
	}
	d.Result = &res
	p.Data = d
	p.Notice = p.L.N("import.done", len(res.Ideas))
	s.render(w, r, "import", p, http.StatusOK)
}
