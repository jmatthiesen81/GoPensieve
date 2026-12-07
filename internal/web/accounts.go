package web

import (
	"context"
	"encoding/base64"
	"html/template"
	"net/http"
	"strings"

	"rsc.io/qr"
)

// registerAccounts adds the account lifecycle and management routes.
func (s *Server) registerAccounts() {
	s.mux.HandleFunc("GET /register", s.registerPage)
	s.mux.HandleFunc("POST /register", s.registerSubmit)
	s.mux.HandleFunc("GET /verify/{token}", s.verify)
	s.mux.HandleFunc("GET /password/forgot", s.forgotPage)
	s.mux.HandleFunc("POST /password/forgot", s.forgotSubmit)
	s.mux.HandleFunc("GET /password/reset/{token}", s.resetPage)
	s.mux.HandleFunc("POST /password/reset/{token}", s.resetSubmit)
	s.mux.HandleFunc("GET /invite/{token}", s.invitePage)
	s.mux.HandleFunc("POST /invite/{token}", s.inviteAccept)
	s.mux.HandleFunc("GET /mfa", s.mfaPage)
	s.mux.HandleFunc("POST /mfa", s.mfaSubmit)
	s.mux.HandleFunc("GET /account/mfa", s.mfaSetupPage)
	s.mux.HandleFunc("POST /account/mfa", s.mfaSetupSubmit)

	s.mux.HandleFunc("POST /account/profile", s.action(func(ctx context.Context, t string, r *http.Request) error {
		return s.opt.Backend.UpdateProfile(ctx, t, r.PostForm.Get("name"), r.PostForm.Get("locale"))
	}, "/account"))
	s.mux.HandleFunc("POST /account/password", s.action(func(ctx context.Context, t string, r *http.Request) error {
		if r.PostForm.Get("new") != r.PostForm.Get("repeat") {
			return errMismatch
		}
		return s.opt.Backend.ChangePassword(ctx, t, r.PostForm.Get("current"), r.PostForm.Get("new"))
	}, "/account"))
	s.mux.HandleFunc("POST /workspaces", s.createWorkspace)
	s.mux.HandleFunc("POST /w/{ws}/invitations", s.inviteSubmit)
	s.mux.HandleFunc("POST /w/{ws}/invitations/revoke", s.wsAction(func(ctx context.Context, t, ws string, r *http.Request) error {
		return s.opt.Backend.RevokeInvitation(ctx, t, ws, r.PostForm.Get("id"))
	}))
	s.mux.HandleFunc("POST /w/{ws}/members/role", s.wsAction(func(ctx context.Context, t, ws string, r *http.Request) error {
		return s.opt.Backend.SetRole(ctx, t, ws, r.PostForm.Get("user"), r.PostForm.Get("role"))
	}))
	s.mux.HandleFunc("POST /w/{ws}/members/remove", s.wsAction(func(ctx context.Context, t, ws string, r *http.Request) error {
		return s.opt.Backend.RemoveMember(ctx, t, ws, r.PostForm.Get("user"))
	}))
	s.mux.HandleFunc("POST /w/{ws}/transfer", s.wsAction(func(ctx context.Context, t, ws string, r *http.Request) error {
		return s.opt.Backend.TransferOwnership(ctx, t, ws, r.PostForm.Get("user"))
	}))
	s.mux.HandleFunc("GET /w/{ws}/ideas/{id}/access", s.accessPage)
	s.mux.HandleFunc("POST /w/{ws}/ideas/{id}/access", s.accessSubmit)

	s.mux.HandleFunc("POST /admin/invitations", s.adminInvite)
	s.mux.HandleFunc("POST /admin/invitations/revoke", s.action(func(ctx context.Context, t string, r *http.Request) error {
		return s.opt.Backend.AdminRevokeInvitation(ctx, t, r.PostForm.Get("id"))
	}, "/admin"))
	s.mux.HandleFunc("POST /admin/users/lock", s.action(func(ctx context.Context, t string, r *http.Request) error {
		return s.opt.Backend.AdminLock(ctx, t, r.PostForm.Get("user"))
	}, "/admin"))
	s.mux.HandleFunc("POST /admin/users/unlock", s.action(func(ctx context.Context, t string, r *http.Request) error {
		return s.opt.Backend.AdminUnlock(ctx, t, r.PostForm.Get("user"))
	}, "/admin"))
	s.mux.HandleFunc("POST /admin/users/reset-mfa", s.action(func(ctx context.Context, t string, r *http.Request) error {
		return s.opt.Backend.AdminResetMFA(ctx, t, r.PostForm.Get("user"))
	}, "/admin"))
}

type mismatchError struct{}

func (mismatchError) Error() string { return "passwords do not match" }

var errMismatch error = mismatchError{}

// anonPage builds page data for pages without a session.
func (s *Server) anonPage(r *http.Request, title string) *page {
	p := &page{L: s.localizer(r, nil), Locales: s.opt.Bundle.Locales(), Version: s.opt.Version, Now: s.opt.Now(),
		Path: r.URL.RequestURI(), features: s.features()}
	p.Title = p.L.T(title)
	p.Notice, p.Error = s.flash(r, p.L)
	return p
}

type noticeData struct {
	Title, Text, Link, LinkText string
	Code                        string // copyable value, e.g. an invitation link
	Codes                       []string
}

func (s *Server) notice(w http.ResponseWriter, r *http.Request, p *page, d noticeData, status int) {
	p.Title = d.Title
	p.Data = d
	s.render(w, r, "notice", p, status)
}

func (s *Server) postForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if !s.sameOrigin(r) || r.ParseForm() != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	return true
}

// ---------- registration and verification ----------

type registerData struct {
	Mode, Invite, Email, Name, Error string
	EmailFixed                       bool
	Invitation                       *Invitation
}

func (s *Server) registerPage(w http.ResponseWriter, r *http.Request) {
	d := registerData{Mode: s.opt.Backend.RegistrationMode(), Invite: r.URL.Query().Get("invite")}
	if d.Invite != "" {
		inv, err := s.opt.Backend.Invitation(r.Context(), d.Invite)
		if err != nil {
			s.invalidLink(w, r)
			return
		}
		d.Invitation, d.Email, d.EmailFixed = inv, inv.Email, true
	} else if d.Mode != "public" {
		s.notFound(w, r)
		return
	}
	p := s.anonPage(r, "auth.register.title")
	p.Data = d
	s.render(w, r, "register", p, http.StatusOK)
}

func (s *Server) registerSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.postForm(w, r) {
		return
	}
	f := r.PostForm
	d := registerData{Mode: s.opt.Backend.RegistrationMode(), Invite: f.Get("invite"), Email: f.Get("email"), Name: f.Get("name")}
	p := s.anonPage(r, "auth.register.title")
	if d.Invite != "" {
		if inv, err := s.opt.Backend.Invitation(r.Context(), d.Invite); err == nil {
			d.Invitation, d.Email, d.EmailFixed = inv, inv.Email, true
		}
	}
	if f.Get("terms") == "" {
		d.Error = p.L.T("error.terms")
	} else if activated, err := s.opt.Backend.Register(r.Context(), d.Email, d.Name, f.Get("password"), p.L.Code(), d.Invite, s.clientIP(r)); err != nil {
		d.Error = s.errorText(p.L, err)
	} else if activated {
		http.Redirect(w, r, "/login?notice=registered", http.StatusSeeOther)
		return
	} else {
		s.notice(w, r, p, noticeData{Title: p.L.T("notice.check_mail.title"), Text: p.L.T("notice.check_mail.text")}, http.StatusOK)
		return
	}
	p.Data = d
	s.render(w, r, "register", p, http.StatusUnprocessableEntity)
}

func (s *Server) invalidLink(w http.ResponseWriter, r *http.Request) {
	p := s.anonPage(r, "notice.invalid_link.title")
	s.notice(w, r, p, noticeData{Title: p.L.T("notice.invalid_link.title"), Text: p.L.T("notice.invalid_link.text"),
		Link: "/login", LinkText: p.L.T("auth.login.title")}, http.StatusNotFound)
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	if err := s.opt.Backend.VerifyEmail(r.Context(), r.PathValue("token")); err != nil {
		s.invalidLink(w, r)
		return
	}
	http.Redirect(w, r, "/login?notice=verified", http.StatusSeeOther)
}

// ---------- password reset ----------

func (s *Server) forgotPage(w http.ResponseWriter, r *http.Request) {
	if !s.opt.Backend.MailConfigured() {
		s.notFound(w, r)
		return
	}
	p := s.anonPage(r, "auth.forgot.title")
	p.Data = map[string]string{}
	s.render(w, r, "password_forgot", p, http.StatusOK)
}

func (s *Server) forgotSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.postForm(w, r) {
		return
	}
	s.opt.Backend.RequestPasswordReset(r.Context(), r.PostForm.Get("email"))
	p := s.anonPage(r, "auth.forgot.title")
	s.notice(w, r, p, noticeData{Title: p.L.T("notice.reset_sent.title"), Text: p.L.T("notice.reset_sent.text"),
		Link: "/login", LinkText: p.L.T("auth.login.title")}, http.StatusOK)
}

func (s *Server) resetPage(w http.ResponseWriter, r *http.Request) {
	if !s.opt.Backend.CheckResetToken(r.Context(), r.PathValue("token")) {
		s.invalidLink(w, r)
		return
	}
	p := s.anonPage(r, "auth.reset.title")
	p.Data = map[string]string{"Action": r.URL.Path}
	s.render(w, r, "password_reset", p, http.StatusOK)
}

func (s *Server) resetSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.postForm(w, r) {
		return
	}
	p := s.anonPage(r, "auth.reset.title")
	var err error
	if r.PostForm.Get("password") != r.PostForm.Get("repeat") {
		err = errMismatch
	} else {
		err = s.opt.Backend.ResetPassword(r.Context(), r.PathValue("token"), r.PostForm.Get("password"))
	}
	if err == nil {
		http.Redirect(w, r, "/login?notice=password_reset", http.StatusSeeOther)
		return
	}
	if _, ok := err.(mismatchError); ok {
		p.Error = p.L.T("error.mismatch")
	} else if strings.Contains(err.Error(), "NOT_FOUND") {
		s.invalidLink(w, r)
		return
	} else {
		p.Error = s.errorText(p.L, err)
	}
	p.Data = map[string]string{"Action": r.URL.Path}
	s.render(w, r, "password_reset", p, http.StatusUnprocessableEntity)
}

// ---------- invitations ----------

type inviteData struct {
	Invitation *Invitation
	Token      string
	SignedIn   bool
	WrongUser  bool
	CSRF       string
	SignedInAs string
}

func (s *Server) invitePage(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	inv, err := s.opt.Backend.Invitation(r.Context(), token)
	if err != nil {
		s.invalidLink(w, r)
		return
	}
	p := s.anonPage(r, "invite.title")
	d := inviteData{Invitation: inv, Token: token}
	if sess, err := s.session(r); err == nil && sess.full() {
		if u, err := sess.Source.CurrentUser(r.Context()); err == nil {
			d.SignedIn, d.CSRF, d.SignedInAs = true, sess.CSRF, u.Email
			d.WrongUser = !strings.EqualFold(u.Email, inv.Email)
		}
	}
	p.Data = d
	s.render(w, r, "invite", p, http.StatusOK)
}

func (s *Server) inviteAccept(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		s.redirectToLogin(w, r)
		return
	}
	sess, err := s.opt.Backend.Open(r.Context(), c.Value)
	if err != nil || !sess.full() || !s.checkCSRF(r, sess) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	ws, err := s.opt.Backend.AcceptInvitation(r.Context(), c.Value, r.PathValue("token"))
	if err != nil {
		s.invalidLink(w, r)
		return
	}
	if ws == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/w/"+ws+"/?notice=joined", http.StatusSeeOther)
}

// ---------- MFA ----------

func (s *Server) mfaPage(w http.ResponseWriter, r *http.Request) {
	sess, err := s.session(r)
	if err != nil || !sess.MFAPending {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	p := s.anonPage(r, "auth.mfa.title")
	p.CSRF = sess.CSRF
	p.Data = map[string]string{"Next": localRedirect(r.URL.Query().Get("next"))}
	s.render(w, r, "mfa", p, http.StatusOK)
}

func (s *Server) mfaSubmit(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	sess, err := s.opt.Backend.Open(r.Context(), c.Value)
	if err != nil || !sess.MFAPending || !s.checkCSRF(r, sess) {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	next := localRedirect(r.PostForm.Get("next"))
	if err := s.opt.Backend.VerifyMFA(r.Context(), c.Value, r.PostForm.Get("code"), s.clientIP(r)); err != nil {
		p := s.anonPage(r, "auth.mfa.title")
		p.CSRF, p.Error = sess.CSRF, s.errorText(p.L, err)
		p.Data = map[string]string{"Next": next}
		s.render(w, r, "mfa", p, http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

type mfaSetupData struct {
	Step     string       // start | scan | codes
	QR       template.URL // server-generated PNG data URI
	Secret   string
	Codes    []string
	Enabled  bool
	Required bool
	Left     int
}

// mfaSetupPage is reachable with full sessions and with sessions that must
// set up MFA first.
func (s *Server) mfaSetupPage(w http.ResponseWriter, r *http.Request) {
	sess, err := s.session(r)
	if err != nil || sess.MFAPending {
		s.redirectToLogin(w, r)
		return
	}
	p, err := s.mfaPageData(r, sess)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "mfa_setup", p, http.StatusOK)
}

func (s *Server) mfaPageData(r *http.Request, sess *Session) (*page, error) {
	u, err := sess.Source.CurrentUser(r.Context())
	if err != nil {
		return nil, err
	}
	acc, err := sess.Source.Account(r.Context())
	if err != nil {
		return nil, err
	}
	p := &page{L: s.localizer(r, &u), Locales: s.opt.Bundle.Locales(), Version: s.opt.Version, Now: s.opt.Now(),
		Path: r.URL.RequestURI(), User: &u, CSRF: sess.CSRF, features: s.features(), Chrome: sess.full(), src: sess.Source}
	if sess.full() {
		if wss, err := sess.Source.Workspaces(r.Context()); err == nil {
			p.Workspaces = wss
		}
	}
	p.Section = "account"
	p.Title = p.L.T("mfa.title")
	p.Notice, p.Error = s.flash(r, p.L)
	p.Data = mfaSetupData{Step: "start", Enabled: acc.User.MFAEnabled, Required: acc.MFARequired, Left: acc.RecoveryCodes}
	return p, nil
}

// qrDataURI renders a QR code as PNG data URI. The value is generated
// entirely on the server, so marking it as a safe URL is correct.
func qrDataURI(text string) template.URL {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return ""
	}
	c.Scale = 6
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG()))
}

func (s *Server) mfaSetupSubmit(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		s.redirectToLogin(w, r)
		return
	}
	sess, err := s.opt.Backend.Open(r.Context(), c.Value)
	if err != nil || sess.MFAPending || !s.checkCSRF(r, sess) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p, err := s.mfaPageData(r, sess)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := p.Data.(mfaSetupData)
	ctx, token := r.Context(), c.Value
	switch r.PostForm.Get("step") {
	case "begin":
		uri, secret, err := s.opt.Backend.BeginMFA(ctx, token)
		if err != nil {
			p.Error = s.errorText(p.L, err)
			break
		}
		d.Step, d.QR, d.Secret = "scan", qrDataURI(uri), secret
	case "confirm":
		codes, err := s.opt.Backend.ConfirmMFA(ctx, token, r.PostForm.Get("code"))
		if err != nil {
			p.Error = s.errorText(p.L, err)
			uri, secret, err2 := s.opt.Backend.BeginMFA(ctx, token) // fresh secret, scan again
			if err2 == nil {
				d.Step, d.QR, d.Secret = "scan", qrDataURI(uri), secret
			}
			break
		}
		d.Step, d.Codes, d.Enabled = "codes", codes, true
		p.Chrome = true
	case "codes":
		codes, err := s.opt.Backend.RegenerateCodes(ctx, token, r.PostForm.Get("code"))
		if err != nil {
			p.Error = s.errorText(p.L, err)
			break
		}
		d.Step, d.Codes = "codes", codes
	case "disable":
		if err := s.opt.Backend.DisableMFA(ctx, token, r.PostForm.Get("password")); err != nil {
			p.Error = s.errorText(p.L, err)
			break
		}
		http.Redirect(w, r, "/account?notice=mfa_disabled", http.StatusSeeOther)
		return
	}
	if p.Chrome && len(p.Workspaces) == 0 {
		if wss, err := sess.Source.Workspaces(ctx); err == nil {
			p.Workspaces = wss
		}
	}
	w.Header().Set("Cache-Control", "no-store") // recovery codes and secrets
	p.Data = d
	s.render(w, r, "mfa_setup", p, http.StatusOK)
}

// ---------- workspaces, members, access ----------

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request) {
	s.action(func(ctx context.Context, t string, r *http.Request) error {
		id, err := s.opt.Backend.CreateWorkspace(ctx, t, r.PostForm.Get("name"))
		if err == nil {
			http.Redirect(w, r, "/w/"+id+"/settings?notice=workspace_created", http.StatusSeeOther)
			return errHandled
		}
		return err
	}, "/workspaces")(w, r)
}

// errHandled tells action() that the handler already wrote a response.
var errHandled = handledError{}

type handledError struct{}

func (handledError) Error() string { return "handled" }

// wsAction is an action on a workspace that returns to its settings.
func (s *Server) wsAction(fn func(ctx context.Context, token, ws string, r *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws := r.PathValue("ws")
		s.action(func(ctx context.Context, t string, r *http.Request) error { return fn(ctx, t, ws, r) }, "/w/"+ws+"/settings")(w, r)
	}
}

func (s *Server) inviteSubmit(w http.ResponseWriter, r *http.Request) {
	ws := r.PathValue("ws")
	s.action(func(ctx context.Context, t string, r *http.Request) error {
		link, err := s.opt.Backend.Invite(ctx, t, ws, r.PostForm.Get("email"), r.PostForm.Get("role"))
		if err != nil {
			return err
		}
		if link == "" {
			http.Redirect(w, r, "/w/"+ws+"/settings?notice=invited", http.StatusSeeOther)
			return errHandled
		}
		s.showLink(w, r, link, "/w/"+ws+"/settings")
		return errHandled
	}, "/w/"+ws+"/settings")(w, r)
}

func (s *Server) adminInvite(w http.ResponseWriter, r *http.Request) {
	s.action(func(ctx context.Context, t string, r *http.Request) error {
		link, err := s.opt.Backend.AdminInvite(ctx, t, r.PostForm.Get("email"))
		if err != nil {
			return err
		}
		if link == "" {
			http.Redirect(w, r, "/admin?notice=invited", http.StatusSeeOther)
			return errHandled
		}
		s.showLink(w, r, link, "/admin")
		return errHandled
	}, "/admin")(w, r)
}

// showLink displays an invitation link once, when no mail could be sent.
func (s *Server) showLink(w http.ResponseWriter, r *http.Request, link, back string) {
	p, err := s.newPage(r, "settings")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.notice(w, r, p, noticeData{Title: p.L.T("notice.invite_link.title"), Text: p.L.T("notice.invite_link.text"),
		Code: link, Link: back, LinkText: p.L.T("notice.back")}, http.StatusOK)
}

func (s *Server) accessPage(w http.ResponseWriter, r *http.Request) {
	p, err := s.ideaPage(r, "overview")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c, _ := r.Cookie(SessionCookie)
	if c == nil || s.opt.Backend == nil {
		s.notFound(w, r)
		return
	}
	acc, err := s.opt.Backend.IdeaAccess(r.Context(), c.Value, p.WS.ID, p.Idea.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title = p.L.T("access.title") + " · " + p.Idea.Title
	p.Data = acc
	s.render(w, r, "access", p, http.StatusOK)
}

func (s *Server) accessSubmit(w http.ResponseWriter, r *http.Request) {
	ws, id := r.PathValue("ws"), r.PathValue("id")
	back := "/w/" + ws + "/ideas/" + id + "/access"
	s.action(func(ctx context.Context, t string, r *http.Request) error {
		perms := map[string]string{}
		for k, v := range r.PostForm {
			if user, ok := strings.CutPrefix(k, "perm."); ok && len(v) == 1 {
				perms[user] = v[0]
			}
		}
		return s.opt.Backend.SetIdeaAccess(ctx, t, ws, id, r.PostForm.Get("restricted") == "1", perms)
	}, back)(w, r)
}
