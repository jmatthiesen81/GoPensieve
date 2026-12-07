package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	authpkg "gopensieve/internal/auth"
	"gopensieve/internal/mcpserver"
	"gopensieve/internal/oauth"
	"gopensieve/internal/service"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/storage/sqlitedb"
	"gopensieve/internal/store"
)

// ---- identity: real accounts and workspaces; only the browser session
// (cookie) and the consent page are test doubles until phase 2. ----

type cookieAuth struct{}

var sessionUser string // set by newEnv

func (cookieAuth) User(r *http.Request) (string, bool) {
	c, err := r.Cookie("session")
	return sessionUser, err == nil && c.Value == "u1"
}
func (cookieAuth) RequireLogin(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
}

type ui struct{}

func (ui) RenderConsent(w http.ResponseWriter, r *http.Request, v oauth.ConsentView) {
	fmt.Fprintf(w, `<form method="post" action="%s"><input name="consent_token" value="%s"><p>%s</p>`,
		v.Action, html.EscapeString(v.Token), html.EscapeString(v.Client.Name))
	for _, s := range v.Scopes {
		fmt.Fprintf(w, `<input name="scope" value="%s">`, s)
	}
	fmt.Fprint(w, `</form>`)
}
func (ui) RenderError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	w.WriteHeader(status)
	fmt.Fprint(w, "ERROR: "+msg)
}

type env struct {
	srv   *httptest.Server
	base  string
	as    *oauth.Server
	svc   *service.Service
	user  string
	wsA   string // personal workspace
	wsB   string // team workspace (viewer)
	admin string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlitedb.Open(context.Background(), filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	repos, err := gitrepo.New(filepath.Join(dir, "workspaces"), filepath.Join(dir, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	repos.Sync = false
	svc := service.New(store.New(db), repos, service.Options{WorkspaceCreationEnabled: true,
		PasswordParams: authpkg.Params{Memory: 1024, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}})
	ctx := context.Background()
	admin, err := svc.BootstrapAdmin(ctx, service.NewAccount{Email: "admin@example.org", Name: "Admin", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := svc.CreateAccount(ctx, service.NewAccount{Email: "alex@example.org", Name: "Alex", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := svc.CreateAccount(ctx, service.NewAccount{Email: "sam@example.org", Name: "Sam", Password: "correct horse battery"})
	team, err := svc.CreateTeamWorkspace(ctx, service.Session(owner.ID), "Team")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, service.Session(owner.ID), team.ID, "alex@example.org", "viewer"); err != nil {
		t.Fatal(err)
	}
	ws, _ := svc.Workspaces(ctx, service.Session(u.ID))
	sessionUser = u.ID

	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	e := &env{srv: srv, base: srv.URL, svc: svc, user: u.ID, wsA: ws[0].ID, wsB: team.ID, admin: admin.ID}
	e.as, err = oauth.New(oauth.Config{
		Issuer: e.base, Resource: e.base + mcpserver.Path, MetadataClient: srv.Client(),
	}, db, service.OAuthDirectory{S: svc}, cookieAuth{}, ui{})
	if err != nil {
		t.Fatal(err)
	}
	e.as.Register(mux)
	mcpserver.Register(mux, mcpserver.Options{
		BaseURL: e.base, Version: "test", Verifier: e.as.Verifier, Scopes: oauth.Scopes, Service: svc,
	})
	// A Client ID Metadata Document, as a client would host it.
	mux.HandleFunc("GET /clients/cli.json", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"client_id": e.base + "/clients/cli.json", "client_name": "Metadata CLI",
			"redirect_uris": []string{"http://127.0.0.1:33418/callback"}, "grant_types": []string{"authorization_code", "refresh_token"},
			"token_endpoint_auth_method": "none",
		})
	})
	return e
}

func noRedirect(c *http.Client) *http.Client {
	cc := *c
	cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cc
}

var tokenRe = regexp.MustCompile(`name="consent_token" value="([^"]+)"`)

// browser plays the signed-in user: it opens the authorization URL, approves
// the given workspaces and returns the redirect parameters.
func (e *env) browser(t *testing.T, workspaces ...string) auth.AuthorizationCodeFetcher {
	return func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
		q, err := e.approve(args.URL, workspaces...)
		if err != nil {
			return nil, err
		}
		if q.Get("error") != "" {
			return nil, fmt.Errorf("authorization failed: %s", q.Get("error"))
		}
		return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
	}
}

func (e *env) approve(authURL string, workspaces ...string) (url.Values, error) {
	c := noRedirect(e.srv.Client())
	req, _ := http.NewRequest(http.MethodGet, authURL, nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: "u1"})
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusFound {
		loc, err := url.Parse(resp.Header.Get("Location"))
		if err != nil {
			return nil, err
		}
		return loc.Query(), nil
	}
	m := tokenRe.FindSubmatch(body)
	if m == nil {
		return nil, fmt.Errorf("no consent form (%d): %s", resp.StatusCode, body)
	}
	form := url.Values{"consent_token": {html.UnescapeString(string(m[1]))}, "decision": {"allow"}, "workspace": workspaces}
	for _, s := range regexp.MustCompile(`name="scope" value="([^"]+)"`).FindAllSubmatch(body, -1) {
		form.Add("scope", string(s[1]))
	}
	post, _ := http.NewRequest(http.MethodPost, e.base+oauth.PathAuthorize, strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Origin", e.base)
	post.AddCookie(&http.Cookie{Name: "session", Value: "u1"})
	resp, err = c.Do(post)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		return nil, fmt.Errorf("consent POST returned %d", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		return nil, err
	}
	return loc.Query(), nil
}

func (e *env) connect(t *testing.T, h *auth.AuthorizationCodeHandler) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: e.base + mcpserver.Path, HTTPClient: e.srv.Client(), OAuthHandler: h, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func listWorkspaces(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "workspace_list"})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if res.IsError {
		t.Fatalf("tool error: %+v", res.Content)
	}
	b, _ := json.Marshal(res.StructuredContent)
	var out struct {
		Workspaces []struct{ ID string } `json:"workspaces"`
	}
	json.Unmarshal(b, &out)
	var ids []string
	for _, w := range out.Workspaces {
		ids = append(ids, w.ID)
	}
	return ids
}

// The official SDK client discovers everything, registers dynamically,
// authorizes with PKCE and only sees the granted workspace (AC-20).
func TestSDKClientWithDynamicRegistration(t *testing.T) {
	e := newEnv(t)
	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "E2E DCR", RedirectURIs: []string{"http://127.0.0.1:33418/callback"},
			GrantTypes: []string{"authorization_code", "refresh_token"}, TokenEndpointAuthMethod: "none",
		}},
		AuthorizationCodeFetcher: e.browser(t, e.wsA),
		Client:                   e.srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	cs := e.connect(t, h)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) == 0 {
		t.Fatalf("tools: %v %v", tools, err)
	}
	if got := listWorkspaces(t, cs); len(got) != 1 || got[0] != e.wsA {
		t.Fatalf("workspaces visible: %v, want only the personal workspace", got)
	}
}

func TestSDKClientWithClientIDMetadataDocument(t *testing.T) {
	e := newEnv(t)
	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		ClientIDMetadataDocumentConfig: &auth.ClientIDMetadataDocumentConfig{URL: e.base + "/clients/cli.json"},
		RedirectURL:                    "http://127.0.0.1:33418/callback",
		AuthorizationCodeFetcher:       e.browser(t, e.wsA, e.wsB),
		Client:                         e.srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	cs := e.connect(t, h)
	if got := listWorkspaces(t, cs); len(got) != 2 {
		t.Fatalf("workspaces: %v", got)
	}
}

func TestUnauthenticatedRequestGetsChallenge(t *testing.T) {
	e := newEnv(t)
	resp, err := e.srv.Client().Post(e.base+mcpserver.Path, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("status %d, WWW-Authenticate %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	var prm oauthex.ProtectedResourceMetadata
	r2, _ := e.srv.Client().Get(e.base + "/.well-known/oauth-protected-resource/mcp")
	json.NewDecoder(r2.Body).Decode(&prm)
	r2.Body.Close()
	if prm.Resource != e.base+"/mcp" || len(prm.AuthorizationServers) != 1 {
		t.Fatalf("PRM: %+v", prm)
	}
}

// ---- protocol-level tests without the SDK client ----

type flow struct {
	e         *env
	clientID  string
	redirect  string
	verifier  string
	challenge string
}

func (e *env) register(t *testing.T) *flow {
	t.Helper()
	body := `{"client_name":"raw","redirect_uris":["http://127.0.0.1:9999/cb"],"grant_types":["authorization_code","refresh_token"],"token_endpoint_auth_method":"none"}`
	resp, err := e.srv.Client().Post(e.base+oauth.PathRegister, "application/json", strings.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: %v %v", resp.StatusCode, err)
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	verifier := strings.Repeat("v", 50)
	return &flow{e: e, clientID: out.ClientID, redirect: "http://127.0.0.1:9999/cb", verifier: verifier, challenge: oauth2Challenge(verifier)}
}

func oauth2Challenge(v string) string {
	return mustChallenge(v)
}

func (f *flow) authURL(extra url.Values) string {
	q := url.Values{"response_type": {"code"}, "client_id": {f.clientID}, "redirect_uri": {f.redirect},
		"code_challenge": {f.challenge}, "code_challenge_method": {"S256"}, "state": {"xyz"},
		"scope": {"workspaces:read ideas:read"}, "resource": {f.e.base + "/mcp"}}
	for k, v := range extra {
		q[k] = v
	}
	return f.e.base + oauth.PathAuthorize + "?" + q.Encode()
}

func (f *flow) tokenRequest(t *testing.T, form url.Values) (int, map[string]any) {
	t.Helper()
	form.Set("client_id", f.clientID)
	resp, err := f.e.srv.Client().PostForm(f.e.base+oauth.PathToken, form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (f *flow) code(t *testing.T) string {
	t.Helper()
	q, err := f.e.approve(f.authURL(nil), f.e.wsA)
	if err != nil || q.Get("code") == "" || q.Get("state") != "xyz" || q.Get("iss") != f.e.base {
		t.Fatalf("authorize: %v %v", q, err)
	}
	return q.Get("code")
}

func (f *flow) exchange(t *testing.T, code string) (int, map[string]any) {
	return f.tokenRequest(t, url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {f.redirect}, "code_verifier": {f.verifier}})
}

func callWithToken(e *env, token string) int {
	req, _ := http.NewRequest(http.MethodPost, e.base+mcpserver.Path,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := e.srv.Client().Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestRefreshRotationAndReuseDetection(t *testing.T) {
	e := newEnv(t)
	f := e.register(t)
	status, tok := f.exchange(t, f.code(t))
	if status != 200 || tok["refresh_token"] == nil {
		t.Fatalf("exchange: %d %v", status, tok)
	}
	access1, refresh1 := tok["access_token"].(string), tok["refresh_token"].(string)
	if callWithToken(e, access1) != 200 {
		t.Fatal("fresh access token rejected")
	}
	status, tok2 := f.tokenRequest(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh1}})
	if status != 200 || tok2["refresh_token"] == refresh1 {
		t.Fatalf("refresh: %d %v", status, tok2)
	}
	// Replaying the rotated refresh token revokes the grant entirely.
	if status, _ := f.tokenRequest(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh1}}); status != 400 {
		t.Fatalf("reused refresh token accepted: %d", status)
	}
	if callWithToken(e, tok2["access_token"].(string)) != 401 {
		t.Fatal("access token still valid after refresh token reuse")
	}
}

func TestCodeAndPKCEAttacks(t *testing.T) {
	e := newEnv(t)
	f := e.register(t)
	code := f.code(t)
	bad := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {f.redirect},
		"code_verifier": {strings.Repeat("w", 50)}}
	if status, _ := f.tokenRequest(t, bad); status != 400 {
		t.Fatalf("wrong PKCE verifier accepted: %d", status)
	}
	// The code was consumed by the failed attempt; a second use revokes.
	if status, _ := f.exchange(t, code); status != 400 {
		t.Fatalf("code reuse accepted: %d", status)
	}
	// Fresh code, but redirect_uri changed.
	code2 := f.code(t)
	if status, _ := f.tokenRequest(t, url.Values{"grant_type": {"authorization_code"}, "code": {code2},
		"redirect_uri": {"http://127.0.0.1:9999/other"}, "code_verifier": {f.verifier}}); status != 400 {
		t.Fatalf("mismatched redirect_uri accepted: %d", status)
	}
}

func TestAuthorizeRejectsBadRequests(t *testing.T) {
	e := newEnv(t)
	f := e.register(t)
	c := noRedirect(e.srv.Client())
	get := func(u string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		req.AddCookie(&http.Cookie{Name: "session", Value: "u1"})
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	// Unregistered redirect URI: error page, never a redirect (open redirect).
	if resp := get(f.authURL(url.Values{"redirect_uri": {"https://evil.example/cb"}})); resp.StatusCode != 400 {
		t.Fatalf("unregistered redirect: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	for name, extra := range map[string]url.Values{
		"no pkce":        {"code_challenge": {""}},
		"plain pkce":     {"code_challenge_method": {"plain"}},
		"token response": {"response_type": {"token"}},
		"wrong resource": {"resource": {"https://other.example/mcp"}},
		"unknown scope":  {"scope": {"admin:all"}},
	} {
		resp := get(f.authURL(extra))
		loc, _ := url.Parse(resp.Header.Get("Location"))
		if resp.StatusCode != 302 || loc.Query().Get("error") == "" || !strings.HasPrefix(loc.String(), f.redirect) {
			t.Errorf("%s: status %d location %q", name, resp.StatusCode, loc)
		}
	}
	// Not signed in: sent to the login page.
	resp, _ := c.Get(f.authURL(nil))
	if resp.StatusCode != 302 || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Fatalf("anonymous authorize: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Cross-site consent POST is rejected.
	post, _ := http.NewRequest(http.MethodPost, e.base+oauth.PathAuthorize, strings.NewReader("decision=allow"))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Origin", "https://evil.example")
	post.AddCookie(&http.Cookie{Name: "session", Value: "u1"})
	if resp, _ := c.Do(post); resp.StatusCode != 403 {
		t.Fatalf("cross-site consent: %d", resp.StatusCode)
	}
}

// AC-09, AC-21: revoking the grant or locking the account stops the token.
func TestRevocationAndLockedAccount(t *testing.T) {
	e := newEnv(t)
	f := e.register(t)
	_, tok := f.exchange(t, f.code(t))
	access := tok["access_token"].(string)
	resp, _ := e.srv.Client().PostForm(e.base+oauth.PathRevoke, url.Values{"token": {tok["refresh_token"].(string)}, "client_id": {f.clientID}})
	resp.Body.Close()
	if callWithToken(e, access) != 401 {
		t.Fatal("access token valid after the grant was revoked")
	}
	_, tok2 := f.exchange(t, f.code(t))
	if callWithToken(e, tok2["access_token"].(string)) != 200 {
		t.Fatal("new grant rejected")
	}
	if err := e.svc.LockAccount(context.Background(), e.admin, e.user); err != nil {
		t.Fatal(err)
	}
	if callWithToken(e, tok2["access_token"].(string)) != 401 {
		t.Fatal("locked account can still use its token")
	}
}

func TestDynamicRegistrationValidation(t *testing.T) {
	e := newEnv(t)
	for _, body := range []string{
		`{"redirect_uris":["http://evil.example/cb"]}`,
		`{"redirect_uris":["javascript:alert(1)"]}`,
		`{"redirect_uris":["https://x.example/cb#frag"]}`,
		`{"redirect_uris":[]}`,
		`{"redirect_uris":["https://x.example/cb"],"grant_types":["client_credentials"]}`,
		`not json`,
	} {
		resp, _ := e.srv.Client().Post(e.base+oauth.PathRegister, "application/json", strings.NewReader(body))
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("%s: status %d", body, resp.StatusCode)
		}
	}
	_ = time.Second
}
