package service

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"gopensieve/internal/auth"
)

type sentMail struct {
	Kind, To, Locale string
	Vars             map[string]string
}

type recorder struct {
	mu   sync.Mutex
	sent []sentMail
	off  bool
}

func (r *recorder) Configured() bool { return !r.off }
func (r *recorder) Notify(_ context.Context, kind, to, locale string, vars map[string]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, sentMail{kind, to, locale, vars})
	return nil
}
func (r *recorder) last(t *testing.T, kind string) sentMail {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.sent) - 1; i >= 0; i-- {
		if r.sent[i].Kind == kind {
			return r.sent[i]
		}
	}
	t.Fatalf("no %s mail sent", kind)
	return sentMail{}
}

var tokenRe = regexp.MustCompile(`/(verify|invite|password/reset)/([A-Za-z0-9_-]+)$`)

func token(t *testing.T, link string) string {
	t.Helper()
	m := tokenRe.FindStringSubmatch(link)
	if m == nil {
		t.Fatalf("no token in %q", link)
	}
	return m[2]
}

func withAccounts(t *testing.T, mode, mfa string) (*env, *recorder) {
	e := newEnv(t)
	rec := &recorder{}
	key, err := auth.LoadOrCreateKey(filepath.Join(e.dir, "keys", "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	box, _ := auth.NewSecretBox(key)
	e.svc.opt.RegistrationMode, e.svc.opt.MFARequired, e.svc.opt.BaseURL = mode, mfa, "https://ideas.example.org"
	e.svc.opt.Notifier, e.svc.opt.SecretBox = rec, box
	return e, rec
}

// AC-17: public registration needs verification; unverified accounts have
// no workspace; repeated verification creates no second workspace.
func TestPublicRegistration(t *testing.T) {
	e, rec := withAccounts(t, "public", "none")
	res, err := e.svc.Register(ctx, RegisterRequest{Email: "New@Example.org", Name: "New", Password: "correct horse battery"})
	if err != nil || res.Activated {
		t.Fatalf("register: %+v %v", res, err)
	}
	if _, err := e.svc.Authenticate(ctx, "new@example.org", "correct horse battery"); err == nil {
		t.Fatal("unverified account can sign in")
	}
	if ws, _ := e.svc.Workspaces(ctx, Session(res.UserID)); len(ws) != 0 {
		t.Fatal("unverified account has a workspace")
	}
	tok := token(t, rec.last(t, "verify").Vars["link"])
	if err := e.svc.VerifyEmail(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.VerifyEmail(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatal("verification link usable twice")
	}
	e.svc.ActivateAccount(ctx, res.UserID)
	if ws, _ := e.svc.Workspaces(ctx, Session(res.UserID)); len(ws) != 1 {
		t.Fatalf("workspaces after verification: %d", len(ws))
	}
	// Registering an existing address answers the same, but mails the owner.
	again, err := e.svc.Register(ctx, RegisterRequest{Email: "new@example.org", Name: "Other", Password: "another long password"})
	if err != nil || again.Activated || again.UserID != "" {
		t.Fatalf("existing address: %+v %v", again, err)
	}
	rec.last(t, "account_exists")
}

func TestRegistrationModes(t *testing.T) {
	for _, mode := range []string{"disabled", "invite"} {
		e, _ := withAccounts(t, mode, "none")
		if _, err := e.svc.Register(ctx, RegisterRequest{Email: "a@example.org", Name: "A", Password: "correct horse battery"}); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: open registration allowed: %v", mode, err)
		}
	}
}

// AC-19: invitations are single-use, expire, are bound to the address and
// respect the delegation rule.
// Without self-registration, team invitations need an existing account;
// instance admins still invite new people to the instance.
func TestInvitationsWithRegistrationDisabled(t *testing.T) {
	e, _ := withAccounts(t, "disabled", "none")
	admin, err := e.svc.BootstrapAdmin(ctx, NewAccount{Email: "admin@example.org", Name: "Admin", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	e.user("member@example.org")
	team, _ := e.svc.CreateTeamWorkspace(ctx, Session(admin.ID), "Team")
	if _, err := e.svc.InviteToWorkspace(ctx, Session(admin.ID), team.ID, "stranger@example.org", "member"); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "self-registration is disabled") {
		t.Fatalf("invitation of an unknown address: %v", err)
	}
	if _, err := e.svc.InviteToWorkspace(ctx, Session(admin.ID), team.ID, "member@example.org", "member"); err != nil {
		t.Fatalf("invitation of an existing account: %v", err)
	}
	if _, err := e.svc.Register(ctx, RegisterRequest{Email: "x@example.org", Name: "X", Password: "correct horse battery"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("self-registration: %v", err)
	}
	if _, err := e.svc.InviteToInstance(ctx, admin.ID, "new@example.org"); err != nil {
		t.Fatalf("instance invitation: %v", err)
	}
}

func TestInvitations(t *testing.T) {
	e, rec := withAccounts(t, "invite", "none")
	owner, _ := e.user("owner@example.org")
	team, _ := e.svc.CreateTeamWorkspace(ctx, Session(owner.ID), "Team")
	res, err := e.svc.InviteToWorkspace(ctx, Session(owner.ID), team.ID, "Guest@Example.org", "member")
	if err != nil || !res.Sent || res.Link != "" {
		t.Fatalf("invite: %+v %v", res, err)
	}
	tok := token(t, rec.last(t, "invite").Vars["link"])
	info, err := e.svc.Invitation(ctx, tok)
	if err != nil || info.Email != "guest@example.org" || info.WorkspaceName != "Team" || info.AccountExists {
		t.Fatalf("info: %+v %v", info, err)
	}
	reg, err := e.svc.Register(ctx, RegisterRequest{Email: "attacker@example.org", Name: "Guest", Password: "correct horse battery", InviteToken: tok})
	if err != nil || !reg.Activated {
		t.Fatalf("register with invitation: %+v %v", reg, err)
	}
	u, _ := e.svc.User(ctx, reg.UserID)
	if u.Email != "guest@example.org" {
		t.Fatalf("invitation not bound to its address: %s", u.Email)
	}
	if r, _ := e.svc.st.Role(ctx, e.db.R, team.ID, u.ID); r != "member" {
		t.Fatalf("role %q", r)
	}
	if _, err := e.svc.Register(ctx, RegisterRequest{Name: "Twice", Password: "correct horse battery", InviteToken: tok}); !errors.Is(err, ErrNotFound) {
		t.Fatal("invitation usable twice")
	}
	// Existing accounts accept only invitations to their own address.
	other, _ := e.user("other@example.org")
	e.svc.InviteToWorkspace(ctx, Session(owner.ID), team.ID, "someone@example.org", "viewer")
	tok2 := token(t, rec.last(t, "invite").Vars["link"])
	if _, err := e.svc.AcceptInvitation(ctx, other.ID, tok2); !errors.Is(err, ErrForbidden) {
		t.Fatal("invitation accepted by another account")
	}
	// Delegation: an admin cannot invite owners; demoted inviters' invitations die.
	admin, _ := e.user("admin@example.org")
	e.svc.AddMember(ctx, Session(owner.ID), team.ID, "admin@example.org", "admin")
	if _, err := e.svc.InviteToWorkspace(ctx, Session(admin.ID), team.ID, "x@example.org", "owner"); !errors.Is(err, ErrForbidden) {
		t.Fatal("admin invited an owner")
	}
	e.svc.InviteToWorkspace(ctx, Session(admin.ID), team.ID, "late@example.org", "member")
	tok3 := token(t, rec.last(t, "invite").Vars["link"])
	e.svc.SetRole(ctx, Session(owner.ID), team.ID, admin.ID, "viewer")
	if _, err := e.svc.Register(ctx, RegisterRequest{Name: "Late", Password: "correct horse battery", InviteToken: tok3}); !errors.Is(err, ErrNotFound) {
		t.Fatal("invitation of a demoted admin still valid")
	}
	// Expiry.
	e.svc.InviteToWorkspace(ctx, Session(owner.ID), team.ID, "slow@example.org", "member")
	tok4 := token(t, rec.last(t, "invite").Vars["link"])
	e.svc.now = func() time.Time { return time.Now().Add(InvitationTTL + time.Hour) }
	if _, err := e.svc.Invitation(ctx, tok4); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired invitation valid")
	}
}

// Without mail, a team invitation of a new person is refused: registering
// through a passed-on link would skip the email verification (docs/en/security.md).
// Existing accounts and instance invitations by admins still get a link.
func TestInvitationWithoutMail(t *testing.T) {
	e, rec := withAccounts(t, "invite", "none")
	rec.off = true
	admin, _ := e.svc.BootstrapAdmin(ctx, NewAccount{Email: "admin@example.org", Name: "Admin", Password: "correct horse battery"})
	owner, _ := e.user("owner@example.org")
	e.user("member@example.org")
	team, _ := e.svc.CreateTeamWorkspace(ctx, Session(owner.ID), "Team")
	if _, err := e.svc.InviteToWorkspace(ctx, Session(owner.ID), team.ID, "ceo@corp.example", "member"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unmailed invitation of a new address: %v", err)
	}
	if invs, _ := e.svc.Invitations(ctx, Session(owner.ID), team.ID); len(invs) != 0 {
		t.Fatalf("refused invitation stays open: %+v", invs)
	}
	res, err := e.svc.InviteToWorkspace(ctx, Session(owner.ID), team.ID, "member@example.org", "member")
	if err != nil || res.Sent || !strings.HasPrefix(res.Link, "https://ideas.example.org/invite/") {
		t.Fatalf("existing account: %+v %v", res, err)
	}
	res, err = e.svc.InviteToInstance(ctx, admin.ID, "new@example.org")
	if err != nil || !strings.HasPrefix(res.Link, "https://ideas.example.org/invite/") {
		t.Fatalf("instance invitation: %+v %v", res, err)
	}
}

func TestPasswordResetRevokesEverything(t *testing.T) {
	e, rec := withAccounts(t, "invite", "none")
	revoked := ""
	e.svc.opt.RevokeGrants = func(_ context.Context, id string) error { revoked = id; return nil }
	u, _ := e.user("alex@example.org")
	tokSess, _, err := e.svc.Login(ctx, "alex@example.org", "correct horse battery", "1.2.3.4", "test")
	if err != nil {
		t.Fatal(err)
	}
	e.svc.RequestPasswordReset(ctx, "ALEX@example.org")
	e.svc.RequestPasswordReset(ctx, "nobody@example.org") // no error, no mail
	tok := token(t, rec.last(t, "reset").Vars["link"])
	if err := e.svc.ResetPassword(ctx, tok, "short"); !errors.Is(err, ErrInvalid) {
		t.Fatal("weak password accepted")
	}
	if err := e.svc.ResetPassword(ctx, tok, "a brand new passphrase"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Session(ctx, tokSess); err == nil {
		t.Fatal("session survived the password reset")
	}
	if revoked != u.ID {
		t.Fatal("OAuth grants not revoked")
	}
	if err := e.svc.ResetPassword(ctx, tok, "yet another passphrase"); !errors.Is(err, ErrNotFound) {
		t.Fatal("reset link usable twice")
	}
	if _, err := e.svc.Authenticate(ctx, "alex@example.org", "a brand new passphrase"); err != nil {
		t.Fatal("new password does not work")
	}
	rec.last(t, "password_changed")
}

func TestMailThrottling(t *testing.T) {
	e, rec := withAccounts(t, "invite", "none")
	e.user("alex@example.org")
	for i := 0; i < 5; i++ {
		e.svc.RequestPasswordReset(ctx, "alex@example.org")
	}
	n := 0
	for _, m := range rec.sent {
		if m.Kind == "reset" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d reset mails within the cooldown", n)
	}
	// The link of the first mail stays valid: repeated requests during the
	// cooldown must not invalidate it silently.
	if !e.svc.CheckResetToken(ctx, token(t, rec.last(t, "reset").Vars["link"])) {
		t.Fatal("repeated requests invalidated the link already sent")
	}
}

func TestAppendCannotExceedFileLimit(t *testing.T) {
	e := newEnv(t)
	e.svc.opt.Limits = Limits{MaxFileBytes: 1000, MaxChangesetBytes: 5000, MaxChangesetFiles: 10}
	u, ws := e.user("alex@example.org")
	p := mcp(u.ID, ws)
	idea := e.create(p, ws, "Grow")
	first, err := e.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: idea.IdeaID, BaseCommit: idea.Commit, Message: "start",
		Changes: []FileChange{{Path: "log.md", Operation: "create", Content: "# Log"}}})
	if err != nil {
		t.Fatal(err)
	}
	head := first.Commit
	for i := 0; i < 5 && err == nil; i++ {
		var r *WriteResult
		r, err = e.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: idea.IdeaID, BaseCommit: head, Message: "grow",
			Changes: []FileChange{{Path: "log.md", Operation: "append", Content: strings.Repeat("x", 400)}}})
		if err == nil {
			head = r.Commit
		}
	}
	if !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("append grew the file beyond the limit: %v", err)
	}
}

// AC-31: MFA blocks login without a valid code, codes cannot be replayed,
// recovery codes work once, MFA_REQUIRED=admins forces the setup.
func TestMFA(t *testing.T) {
	e, _ := withAccounts(t, "invite", "admins")
	admin, err := e.svc.BootstrapAdmin(ctx, NewAccount{Email: "root@example.org", Name: "Root", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(1_900_000_000, 0)
	e.svc.now = func() time.Time { return clock }
	_, sess, err := e.svc.Login(ctx, "root@example.org", "correct horse battery", "ip", "ua")
	if err != nil || !sess.MFASetupRequired || sess.Full() {
		t.Fatalf("admin without MFA must set it up first: %+v %v", sess, err)
	}
	setup, err := e.svc.BeginMFASetup(ctx, admin.ID)
	if err != nil || !strings.HasPrefix(setup.URI, "otpauth://totp/GoPensieve:") {
		t.Fatalf("setup: %+v %v", setup, err)
	}
	secret, _ := b32decode(setup.Secret)
	if _, err := e.svc.ConfirmMFASetup(ctx, sess, "000000"); err == nil {
		t.Fatal("wrong confirmation code accepted")
	}
	codes, err := e.svc.ConfirmMFASetup(ctx, sess, auth.TOTPCode(secret, auth.TOTPStep(clock)))
	if err != nil || len(codes) != 10 {
		t.Fatalf("confirm: %v", err)
	}
	// New login: second factor pending.
	clock = clock.Add(time.Minute)
	tok, sess2, err := e.svc.Login(ctx, "root@example.org", "correct horse battery", "ip", "ua")
	if err != nil || !sess2.MFAPending || sess2.Full() {
		t.Fatalf("login with MFA: %+v %v", sess2, err)
	}
	if err := e.svc.VerifySecondFactor(ctx, sess2, "123456", "ip"); err == nil {
		t.Fatal("wrong TOTP accepted")
	}
	code := auth.TOTPCode(secret, auth.TOTPStep(clock))
	if err := e.svc.VerifySecondFactor(ctx, sess2, code, "ip"); err != nil {
		t.Fatal(err)
	}
	if s, err := e.svc.Session(ctx, tok); err != nil || !s.Full() {
		t.Fatalf("session after MFA: %+v %v", s, err)
	}
	// Replay of the same code in another login fails.
	_, sess3, _ := e.svc.Login(ctx, "root@example.org", "correct horse battery", "ip", "ua")
	if err := e.svc.VerifySecondFactor(ctx, sess3, code, "ip"); err == nil {
		t.Fatal("TOTP code replayed")
	}
	if err := e.svc.VerifySecondFactor(ctx, sess3, strings.ToUpper(codes[0]), "ip"); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	_, sess4, _ := e.svc.Login(ctx, "root@example.org", "correct horse battery", "ip", "ua")
	if err := e.svc.VerifySecondFactor(ctx, sess4, codes[0], "ip"); err == nil {
		t.Fatal("recovery code used twice")
	}
	if st, _ := e.svc.MFAStatus(ctx, admin.ID); !st.Enabled || st.RecoveryCodes != 9 {
		t.Fatalf("status: %+v", st)
	}
	if err := e.svc.DisableMFA(ctx, admin.ID, "correct horse battery"); !errors.Is(err, ErrForbidden) {
		t.Fatal("required MFA disabled")
	}
	// Admin reset by another admin.
	other, _ := e.svc.CreateAccount(ctx, NewAccount{Email: "ops@example.org", Name: "Ops", Password: "correct horse battery", Admin: true})
	if err := e.svc.AdminResetMFA(ctx, other.ID, admin.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.MFAStatus(ctx, admin.ID); st.Enabled {
		t.Fatal("MFA still enabled after reset")
	}
}

func b32decode(s string) ([]byte, error) { return b32.DecodeString(s) }
