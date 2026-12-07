package web

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"gopensieve/internal/apperr"
	"gopensieve/internal/oauth"
	"gopensieve/internal/view"
)

// SessionCookie holds the browser session token.
const SessionCookie = "gopensieve_session"

// Session is an authenticated browser session.
type Session struct {
	UserID string
	CSRF   string
	Source view.Source
	// MFAPending: password ok, second factor missing (only /mfa allowed).
	MFAPending bool
	// MFASetupRequired: MFA_REQUIRED applies; only the MFA setup is allowed.
	MFASetupRequired bool
}

func (s *Session) full() bool { return !s.MFAPending && !s.MFASetupRequired }

// ErrLoginLimited is returned by Backend.Login after too many failures.
var ErrLoginLimited = errors.New("too many attempts")

// Backend connects the web interface to the application in production.
// Methods with a token act for the session behind it.
type Backend interface {
	Login(ctx context.Context, email, password, ip, userAgent string) (token string, err error)
	Logout(ctx context.Context, token string) error
	Open(ctx context.Context, token string) (*Session, error)
	RevokeSession(ctx context.Context, token, sessionID string) error
	RevokeGrant(ctx context.Context, token, grantID string) error
	Reindex(ctx context.Context, token string) error
	AccountBackend
	DataBackend
}

// AccountBackend covers registration, recovery, MFA and administration.
type AccountBackend interface {
	RegistrationMode() string
	MailConfigured() bool
	Register(ctx context.Context, email, name, password, locale, invite, ip string) (activated bool, err error)
	VerifyEmail(ctx context.Context, token string) error
	RequestPasswordReset(ctx context.Context, email string)
	CheckResetToken(ctx context.Context, token string) bool
	ResetPassword(ctx context.Context, token, password string) error
	Invitation(ctx context.Context, token string) (*Invitation, error)
	AcceptInvitation(ctx context.Context, token, invite string) (workspaceID string, err error)

	VerifyMFA(ctx context.Context, token, code, ip string) error
	BeginMFA(ctx context.Context, token string) (uri, secret string, err error)
	ConfirmMFA(ctx context.Context, token, code string) ([]string, error)
	RegenerateCodes(ctx context.Context, token, code string) ([]string, error)
	DisableMFA(ctx context.Context, token, password string) error
	UpdateProfile(ctx context.Context, token, name, locale string) error
	ChangePassword(ctx context.Context, token, current, next string) error

	CreateWorkspace(ctx context.Context, token, name string) (string, error)
	Invite(ctx context.Context, token, workspaceID, email, role string) (link string, err error)
	RevokeInvitation(ctx context.Context, token, workspaceID, id string) error
	SetRole(ctx context.Context, token, workspaceID, userID, role string) error
	RemoveMember(ctx context.Context, token, workspaceID, userID string) error
	TransferOwnership(ctx context.Context, token, workspaceID, userID string) error
	IdeaAccess(ctx context.Context, token, workspaceID, ideaID string) (*IdeaAccess, error)
	SetIdeaAccess(ctx context.Context, token, workspaceID, ideaID string, restricted bool, perms map[string]string) error

	AdminInvite(ctx context.Context, token, email string) (link string, err error)
	AdminRevokeInvitation(ctx context.Context, token, id string) error
	AdminLock(ctx context.Context, token, userID string) error
	AdminUnlock(ctx context.Context, token, userID string) error
	AdminResetMFA(ctx context.Context, token, userID string) error
}

// Invitation is shown on the invitation landing page.
type Invitation struct {
	Email, WorkspaceID, WorkspaceName, Role, InviterName string
	AccountExists                                        bool
}

// IdeaAccess is the access management of one idea.
type IdeaAccess struct {
	Idea       view.IdeaSummary
	Restricted bool
	Members    []IdeaAccessMember
}

// IdeaAccessMember is a workspace member with their concept permission.
type IdeaAccessMember struct {
	UserID, Name, Email, Role, Permission string
	Implicit                              bool // owner/admin: always full access
}

// liveFeatures lists the actions implemented in production. Buttons of
// other actions are hidden until the feature is delivered (no dead UI).
var liveFeatures = map[string]bool{
	"logout": true, "session.revoke": true, "grant.revoke": true, "admin.reindex": true,
	"workspace.create": true, "invite": true, "role.change": true, "access.manage": true, "transfer": true,
	"password.change": true, "mfa": true, "preferences": true, "admin.create_user": true, "admin.users": true,
	"export": true, "import": true, "account.data": true, "workspace.delete": true, "deletions": true,
}

// features returns the actions available in this instance and request.
func (s *Server) features() map[string]bool {
	f := map[string]bool{}
	if s.opt.Backend == nil {
		return f
	}
	for k, v := range liveFeatures {
		f[k] = v
	}
	mode := s.opt.Backend.RegistrationMode()
	f["register"] = mode == "public"
	f["password.forgot"] = s.opt.Backend.MailConfigured()
	return f
}

var (
	errNoSession  = errors.New("no session")
	errMFAPending = errors.New("second factor required")
	errMFASetup   = errors.New("MFA setup required")
)

func (s *Server) source(r *http.Request) (view.Source, string, error) {
	if s.opt.Source != nil {
		return s.opt.Source, "", nil
	}
	sess, err := s.session(r)
	if err != nil {
		return nil, "", errNoSession
	}
	switch {
	case sess.MFAPending:
		return nil, "", errMFAPending
	case sess.MFASetupRequired:
		return nil, "", errMFASetup
	}
	return sess.Source, sess.CSRF, nil
}

func (s *Server) session(r *http.Request) (*Session, error) {
	c, err := r.Cookie(SessionCookie)
	if err != nil || s.opt.Backend == nil {
		return nil, errNoSession
	}
	return s.opt.Backend.Open(r.Context(), c.Value)
}

func (s *Server) registerLive() {
	s.mux.HandleFunc("GET /login", s.loginPage)
	s.mux.HandleFunc("POST /login", s.loginSubmit)
	s.mux.HandleFunc("POST /logout", s.logout)
	s.mux.HandleFunc("POST /account/sessions/revoke", s.action(func(ctx context.Context, token string, r *http.Request) error {
		return s.opt.Backend.RevokeSession(ctx, token, r.PostForm.Get("id"))
	}, "/account"))
	s.mux.HandleFunc("POST /account/grants/revoke", s.action(func(ctx context.Context, token string, r *http.Request) error {
		return s.opt.Backend.RevokeGrant(ctx, token, r.PostForm.Get("id"))
	}, "/account"))
	s.mux.HandleFunc("POST /admin/reindex", s.action(func(ctx context.Context, token string, r *http.Request) error {
		return s.opt.Backend.Reindex(ctx, token)
	}, "/admin"))
	s.registerAccounts()
	s.registerData()
}

func (s *Server) redirectToLogin(w http.ResponseWriter, r *http.Request) {
	next := r.URL.RequestURI()
	if r.Method != http.MethodGet {
		next = "/"
	}
	http.Redirect(w, r, "/login?next="+url.QueryEscape(next), http.StatusSeeOther)
}

// sameOrigin rejects cross-site form submissions (CSRF defense in depth,
// together with SameSite cookies and per-session tokens).
func (s *Server) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	if o := r.Header.Get("Origin"); o != "" {
		return s.opt.BaseURL != "" && o == strings.TrimRight(s.opt.BaseURL, "/")
	}
	return true // non-browser clients without Origin; session token still required
}

// clientIP returns the address of the client. X-Forwarded-For is only
// trusted when the connection comes from a configured proxy; then the
// rightmost address that is not a trusted proxy is the client (docs/en/operations.md).
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !s.trusted(host) {
		return host
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		if net.ParseIP(hop) == nil {
			break
		}
		if !s.trusted(hop) {
			return hop
		}
		host = hop
	}
	return host
}

// ClientIP returns the client address of r (see clientIP); used by the
// OAuth server for its per-address limits.
func (s *Server) ClientIP(r *http.Request) string { return s.clientIP(r) }

func (s *Server) trusted(ip string) bool {
	addr := net.ParseIP(ip)
	if addr == nil {
		return false
	}
	for _, n := range s.opt.TrustedProxies {
		if n.Contains(addr) {
			return true
		}
	}
	return false
}

type loginData struct {
	Next  string
	Email string
	Error string
	Mode  string
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if sess, err := s.session(r); err == nil && sess.full() {
		http.Redirect(w, r, localRedirect(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
	}
	s.renderLogin(w, r, loginData{Next: localRedirect(r.URL.Query().Get("next"))}, http.StatusOK)
}

func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, d loginData, status int) {
	p := s.anonPage(r, "auth.login.title")
	p.Data = d
	s.render(w, r, "login", p, status)
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		http.Error(w, "cross-site request rejected", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	email := strings.TrimSpace(r.PostForm.Get("email"))
	next := localRedirect(r.PostForm.Get("next"))
	token, err := s.opt.Backend.Login(r.Context(), email, r.PostForm.Get("password"), s.clientIP(r), r.UserAgent())
	if err != nil {
		L := s.localizer(r, nil)
		msg := L.T("auth.login.failed")
		if errors.Is(err, ErrLoginLimited) {
			msg = L.T("auth.login.limited")
		}
		s.renderLogin(w, r, loginData{Next: next, Email: email, Error: msg}, http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: token, Path: "/", HttpOnly: true,
		Secure: s.opt.SecureCookies, SameSite: http.SameSiteLaxMode, MaxAge: 14 * 24 * 3600})
	if sess, err := s.opt.Backend.Open(r.Context(), token); err == nil {
		switch {
		case sess.MFAPending:
			next = "/mfa?next=" + url.QueryEscape(next)
		case sess.MFASetupRequired:
			next = "/account/mfa"
		}
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookie); err == nil {
		if sess, err := s.opt.Backend.Open(r.Context(), c.Value); err == nil && s.checkCSRF(r, sess) {
			_ = s.opt.Backend.Logout(r.Context(), c.Value)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.opt.SecureCookies, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) checkCSRF(r *http.Request, sess *Session) bool {
	if !s.sameOrigin(r) {
		return false
	}
	if err := r.ParseForm(); err != nil {
		return false
	}
	got := r.PostForm.Get("csrf")
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) == 1
}

// action wraps a state-changing POST: session, CSRF, then redirect back.
func (s *Server) action(fn func(ctx context.Context, token string, r *http.Request) error, back string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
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
		if !s.checkCSRF(r, sess) {
			http.Error(w, "invalid or missing CSRF token", http.StatusForbidden)
			return
		}
		if err := fn(r.Context(), c.Value, r); err != nil {
			if errors.Is(err, errHandled) {
				return
			}
			var to redirectTo
			if errors.As(err, &to) {
				http.Redirect(w, r, string(to), http.StatusSeeOther)
				return
			}
			if _, ok := err.(mismatchError); ok {
				http.Redirect(w, r, withParam(back, "error", "mismatch"), http.StatusSeeOther)
				return
			}
			if key := apperr.Key(err); key != "" {
				http.Redirect(w, r, withParam(back, "error", key), http.StatusSeeOther)
				return
			}
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, withParam(back, "notice", "saved"), http.StatusSeeOther)
	}
}

// ---- OAuth integration: the authorization server uses the browser session
// and renders its consent page with the web templates. ----

// User implements oauth.Authenticator.
func (s *Server) User(r *http.Request) (string, bool) {
	sess, err := s.session(r)
	if err != nil || !sess.full() {
		return "", false
	}
	return sess.UserID, true
}

// RequireLogin implements oauth.Authenticator.
func (s *Server) RequireLogin(w http.ResponseWriter, r *http.Request) {
	if sess, err := s.session(r); err == nil {
		if sess.MFAPending {
			http.Redirect(w, r, "/mfa?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		if sess.MFASetupRequired {
			http.Redirect(w, r, "/account/mfa", http.StatusSeeOther)
			return
		}
	}
	s.redirectToLogin(w, r)
}

// RenderConsent implements oauth.ConsentUI.
func (s *Server) RenderConsent(w http.ResponseWriter, r *http.Request, v oauth.ConsentView) {
	sess, err := s.session(r)
	if err != nil {
		s.redirectToLogin(w, r)
		return
	}
	u, err := sess.Source.CurrentUser(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := &page{L: s.localizer(r, &u), Locales: s.opt.Bundle.Locales(), Version: s.opt.Version, Now: s.opt.Now(), Path: r.URL.RequestURI(), User: &u}
	p.Title = p.L.T("consent.title")
	var wss []view.Workspace
	for _, o := range v.Workspaces {
		wss = append(wss, view.Workspace{ID: o.ID, Name: o.Name, Role: o.Role})
	}
	var read, write []string
	for _, sc := range v.Scopes {
		if strings.HasSuffix(sc, ":read") {
			read = append(read, sc)
		} else {
			write = append(write, sc)
		}
	}
	uri := v.Client.URI
	if uri == "" {
		uri = v.Client.ID
	}
	p.Data = map[string]any{"Client": v.Client.Name, "ClientURI": uri, "Redirect": v.RedirectURI, "Workspaces": wss,
		"Read": read, "Write": write, "Action": v.Action, "Token": v.Token}
	s.render(w, r, "consent", p, http.StatusOK)
}

// RenderError implements oauth.ConsentUI.
func (s *Server) RenderError(w http.ResponseWriter, r *http.Request, status int, message string) {
	p := &page{L: s.localizer(r, nil), Locales: s.opt.Bundle.Locales(), Version: s.opt.Version, Now: s.opt.Now(), Path: r.URL.RequestURI()}
	p.Title = p.L.T("consent.error")
	p.Data = errorData{Code: status, Title: p.L.T("consent.error"), Text: message}
	s.render(w, r, "error", p, status)
}

// withParam appends a query parameter to a local URL.
func withParam(u, k, v string) string {
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	return u + sep + k + "=" + url.QueryEscape(v)
}
