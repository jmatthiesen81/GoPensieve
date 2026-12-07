package app

import (
	"context"
	"encoding/base32"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"gopensieve/internal/adminsock"
	"gopensieve/internal/auth"
)

type mailbox struct {
	mu   sync.Mutex
	last map[string]map[string]string // kind -> vars
}

func (m *mailbox) Configured() bool { return true }
func (m *mailbox) Notify(_ context.Context, kind, to, _ string, vars map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := map[string]string{"to": to}
	for k, x := range vars {
		v[k] = x
	}
	m.last[kind] = v
	return nil
}
func (m *mailbox) link(t *testing.T, kind string) string {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.last[kind]
	if !ok {
		t.Fatalf("no %s mail", kind)
	}
	u, _ := url.Parse(v["link"])
	return u.Path
}

func (h *harness) mail() *mailbox {
	mb := &mailbox{last: map[string]map[string]string{}}
	h.app.Svc.SetNotifier(mb)
	return mb
}

func (h *harness) newBrowser() {
	jar, _ := cookiejar.New(nil)
	h.c.Jar = jar
}

func (h *harness) csrf(path string) string {
	h.t.Helper()
	_, body, _ := h.get(path)
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		h.t.Fatalf("no CSRF token on %s", path)
	}
	return m[1]
}

var secretRe = regexp.MustCompile(`<code class="secret">([A-Z2-7]+)</code>`)

// AC-31 through the web: admins must set up MFA first; afterwards every
// login needs the second factor.
func TestMFAEnforcedForAdminsThroughWeb(t *testing.T) {
	h := start(t, "MFA_REQUIRED", "admins")
	h.app.AdminCommand(context.Background(), adminsock.Request{Command: "admin-create",
		Args: map[string]string{"email": "admin@example.org", "name": "Ada", "password": "correct horse battery"}})
	code, _, hdr := h.post("/login", url.Values{"email": {"admin@example.org"}, "password": {"correct horse battery"}})
	if code != 303 || hdr.Get("Location") != "/account/mfa" {
		t.Fatalf("login: %d %s", code, hdr.Get("Location"))
	}
	if code, _, hdr := h.get("/workspaces"); code != 303 || hdr.Get("Location") != "/account/mfa" {
		t.Fatalf("app reachable without MFA setup: %d %s", code, hdr.Get("Location"))
	}
	csrf := h.csrf("/account/mfa")
	_, body, _ := h.post("/account/mfa", url.Values{"csrf": {csrf}, "step": {"begin"}})
	m := secretRe.FindStringSubmatch(body)
	if m == nil || !strings.Contains(body, "data:image/png;base64,") {
		t.Fatalf("no QR code / secret:\n%s", body)
	}
	secret, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(m[1])
	_, body, _ = h.post("/account/mfa", url.Values{"csrf": {csrf}, "step": {"confirm"}, "code": {auth.TOTPCode(secret, auth.TOTPStep(time.Now()))}})
	if strings.Count(body, `<li><code>`) != 10 {
		t.Fatalf("recovery codes not shown:\n%s", body)
	}
	if code, _, _ := h.get("/workspaces"); code != 200 {
		t.Fatalf("after setup: %d", code)
	}
	// New browser: password, then second factor.
	h.newBrowser()
	code, _, hdr = h.post("/login", url.Values{"email": {"admin@example.org"}, "password": {"correct horse battery"}, "next": {"/admin"}})
	if code != 303 || !strings.HasPrefix(hdr.Get("Location"), "/mfa?next=") {
		t.Fatalf("second login: %d %s", code, hdr.Get("Location"))
	}
	if code, _, _ := h.get("/admin"); code != 303 {
		t.Fatal("admin page reachable without second factor")
	}
	_, mfaPage, _ := h.get("/mfa?next=%2Fadmin")
	csrf = csrfRe.FindStringSubmatch(mfaPage)[1]
	if code, _, _ := h.post("/mfa", url.Values{"csrf": {csrf}, "code": {"000000"}, "next": {"/admin"}}); code != 401 {
		t.Fatalf("wrong code: %d", code)
	}
	next := auth.TOTPCode(secret, auth.TOTPStep(time.Now())+1) // the current step was used during setup
	if code, _, hdr := h.post("/mfa", url.Values{"csrf": {csrf}, "code": {next}, "next": {"/admin"}}); code != 303 || hdr.Get("Location") != "/admin" {
		t.Fatalf("second factor: %d %s", code, hdr.Get("Location"))
	}
	if code, _, _ := h.get("/admin"); code != 200 {
		t.Fatalf("admin after MFA: %d", code)
	}
}

func TestPublicRegistrationThroughWeb(t *testing.T) {
	h := start(t, "REGISTRATION_MODE", "public", "MFA_REQUIRED", "admins", "IMPRINT_URL", "https://ideas.netinventors.test/imprint", "SMTP_HOST", "localhost", "SMTP_FROM", "noreply@example.org", "SMTP_TLS", "none")
	mb := h.mail()
	_, login, _ := h.get("/login")
	if !strings.Contains(login, `href="/register"`) || !strings.Contains(login, `href="/password/forgot"`) {
		t.Fatal("register / forgot links missing in public mode")
	}
	for _, link := range []string{"https://ideas.netinventors.test/privacy", "https://ideas.netinventors.test/imprint"} {
		if !strings.Contains(login, link) {
			t.Errorf("legal link %s missing on the login page", link)
		}
	}
	if _, reg, _ := h.get("/register"); !strings.Contains(reg, `href="https://ideas.netinventors.test/privacy"`) {
		t.Error("privacy link missing at the registration checkbox")
	}
	code, body, _ := h.post("/register", url.Values{"name": {"Neo"}, "email": {"neo@example.org"}, "password": {"correct horse battery"}, "terms": {"1"}})
	if code != 200 || !strings.Contains(body, "inbox") {
		t.Fatalf("register: %d", code)
	}
	if code, _, _ := h.post("/login", url.Values{"email": {"neo@example.org"}, "password": {"correct horse battery"}}); code != 401 {
		t.Fatal("unverified account signed in")
	}
	if code, _, hdr := h.get(mb.link(t, "verify")); code != 303 || !strings.Contains(hdr.Get("Location"), "notice=verified") {
		t.Fatalf("verify: %d %s", code, hdr.Get("Location"))
	}
	if code, _, _ := h.get(mb.link(t, "verify")); code != 404 {
		t.Fatal("verification link usable twice")
	}
	if code, _, _ := h.post("/login", url.Values{"email": {"neo@example.org"}, "password": {"correct horse battery"}}); code != 303 {
		t.Fatal("verified account cannot sign in")
	}
	// Password reset through the web.
	h.newBrowser()
	h.post("/password/forgot", url.Values{"email": {"neo@example.org"}})
	reset := mb.link(t, "reset")
	if code, _, _ := h.get(reset); code != 200 {
		t.Fatal("reset page")
	}
	if code, _, _ := h.post(reset, url.Values{"password": {"a new passphrase!"}, "repeat": {"different passphrase"}}); code != 422 {
		t.Fatal("mismatching passwords accepted")
	}
	if code, _, hdr := h.post(reset, url.Values{"password": {"a new passphrase!"}, "repeat": {"a new passphrase!"}}); code != 303 || !strings.Contains(hdr.Get("Location"), "password_reset") {
		t.Fatalf("reset: %d", code)
	}
	if code, _, _ := h.post("/login", url.Values{"email": {"neo@example.org"}, "password": {"a new passphrase!"}}); code != 303 {
		t.Fatal("new password does not work")
	}
}

func TestTeamInvitationThroughWeb(t *testing.T) {
	h := start(t, "REGISTRATION_MODE", "invite")
	mb := h.mail()
	h.app.AdminCommand(context.Background(), adminsock.Request{Command: "admin-create",
		Args: map[string]string{"email": "owner@example.org", "name": "Olga", "password": "correct horse battery"}})
	h.post("/login", url.Values{"email": {"owner@example.org"}, "password": {"correct horse battery"}})
	csrf := h.csrf("/workspaces")
	code, _, hdr := h.post("/workspaces", url.Values{"csrf": {csrf}, "name": {"Platform Team"}})
	if code != 303 || !strings.Contains(hdr.Get("Location"), "/settings") {
		t.Fatalf("create workspace: %d %s", code, hdr.Get("Location"))
	}
	settings := strings.Split(hdr.Get("Location"), "?")[0]
	ws := strings.Split(settings, "/")[2]
	if code, _, hdr := h.post("/w/"+ws+"/invitations", url.Values{"csrf": {csrf}, "email": {"kim@example.org"}, "role": {"member"}}); code != 303 ||
		!strings.Contains(hdr.Get("Location"), "notice=invited") {
		t.Fatalf("invite: %d %s", code, hdr.Get("Location"))
	}
	if _, body, _ := h.get(settings); !strings.Contains(body, "kim@example.org") {
		t.Fatal("open invitation not listed")
	}
	invite := mb.link(t, "invite")
	h.newBrowser()
	if _, body, _ := h.get(invite); !strings.Contains(body, "Platform Team") || !strings.Contains(body, "/register?invite=") {
		t.Fatalf("invitation page:\n%s", body)
	}
	token := strings.TrimPrefix(invite, "/invite/")
	code, _, hdr = h.post("/register", url.Values{"invite": {token}, "name": {"Kim"}, "email": {"evil@example.org"}, "password": {"correct horse battery"}, "terms": {"1"}})
	if code != 303 || !strings.Contains(hdr.Get("Location"), "registered") {
		t.Fatalf("register via invitation: %d %s", code, hdr.Get("Location"))
	}
	if code, _, _ := h.post("/login", url.Values{"email": {"kim@example.org"}, "password": {"correct horse battery"}}); code != 303 {
		t.Fatal("invited account cannot sign in with the invited address")
	}
	if code, body, _ := h.get("/w/" + ws + "/settings"); code != 200 || !strings.Contains(body, "Kim") {
		t.Fatalf("new member cannot open the team: %d", code)
	}
	// Members cannot change roles.
	csrf = h.csrf("/account")
	code, _, hdr = h.post("/w/"+ws+"/members/role", url.Values{"csrf": {csrf}, "user": {"x"}, "role": {"owner"}})
	if code != 303 || !strings.Contains(hdr.Get("Location"), "error=forbidden") {
		t.Fatalf("member changed a role: %d %s", code, hdr.Get("Location"))
	}
	_ = http.StatusOK
}
