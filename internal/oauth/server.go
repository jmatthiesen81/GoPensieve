// Package oauth implements the integrated OAuth 2.1 authorization server
// for MCP clients (docs/en/security.md). It supports the authorization code
// flow with PKCE (S256) only, Dynamic Client Registration (RFC 7591), Client
// ID Metadata Documents, resource indicators (RFC 8707), refresh token
// rotation with reuse detection, revocation (RFC 7009) and the iss response
// parameter (RFC 9207). Tokens are opaque random strings stored as hashes.
//
// Login, consent rendering and the list of grantable workspaces are provided
// by the application through the Authenticator, ConsentUI and Directory
// interfaces, so that the protocol code does not know about sessions or
// templates.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"gopensieve/internal/storage/sqlitedb"
)

// Scopes supported by GoPensieve (docs/en/mcp.md).
var Scopes = []string{
	"workspaces:read", "ideas:read", "ideas:write", "documents:read",
	"documents:write", "history:read", "progress:write",
}

// Paths of the endpoints, relative to the issuer.
const (
	PathMetadata  = "/.well-known/oauth-authorization-server"
	PathAuthorize = "/oauth/authorize"
	PathToken     = "/oauth/token"
	PathRegister  = "/oauth/register"
	PathRevoke    = "/oauth/revoke"
)

// WorkspaceOption is a workspace the user can grant to a client.
type WorkspaceOption struct {
	ID, Name, Role string
}

// Directory answers identity questions for the authorization server.
type Directory interface {
	// Workspaces lists the workspaces the user may grant, in display order.
	Workspaces(ctx context.Context, userID string) ([]WorkspaceOption, error)
	// UserActive reports whether the account may still use MCP access.
	UserActive(ctx context.Context, userID string) bool
}

// Authenticator identifies the signed-in browser user.
type Authenticator interface {
	// User returns the signed-in user, if any (including completed MFA).
	User(r *http.Request) (userID string, ok bool)
	// RequireLogin sends the browser to the login page and back to r.URL.
	RequireLogin(w http.ResponseWriter, r *http.Request)
}

// ConsentView is the data for the consent page.
type ConsentView struct {
	Action      string // form action
	Token       string // single-use consent token, also the CSRF token
	Client      *Client
	RedirectURI string
	Scopes      []string
	Workspaces  []WorkspaceOption
}

// ConsentUI renders the consent and error pages.
type ConsentUI interface {
	RenderConsent(w http.ResponseWriter, r *http.Request, v ConsentView)
	RenderError(w http.ResponseWriter, r *http.Request, status int, message string)
}

// Config configures the server.
type Config struct {
	Issuer     string // base URL, e.g. https://ideas.example.org
	Resource   string // MCP endpoint URL, e.g. https://ideas.example.org/mcp
	AccessTTL  time.Duration
	RefreshTTL time.Duration
	CodeTTL    time.Duration
	// AllowPrivateMetadataHosts permits CIMD documents on private addresses
	// (tests and closed networks only).
	AllowPrivateMetadataHosts bool
	// MetadataClient replaces the SSRF-protected HTTP client used to fetch
	// CIMD documents (tests only).
	MetadataClient *http.Client
	// ClientIP returns the client address of a request (trusted proxies);
	// default: the connection address.
	ClientIP func(*http.Request) string
	Logger   *slog.Logger
	Now      func() time.Time
}

// Server is the authorization server.
type Server struct {
	cfg     Config
	st      *store
	dir     Directory
	authn   Authenticator
	ui      ConsentUI
	fetcher *metadataFetcher

	touchMu sync.Mutex
	touched map[string]time.Time
}

// New creates the server.
func New(cfg Config, db *sqlitedb.DB, dir Directory, authn Authenticator, ui ConsentUI) (*Server, error) {
	if cfg.Issuer == "" || cfg.Resource == "" {
		return nil, errors.New("oauth: issuer and resource are required")
	}
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	if cfg.AccessTTL == 0 {
		cfg.AccessTTL = time.Hour
	}
	if cfg.RefreshTTL == 0 {
		cfg.RefreshTTL = 30 * 24 * time.Hour
	}
	if cfg.CodeTTL == 0 {
		cfg.CodeTTL = time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	fetcher := newMetadataFetcher(cfg.AllowPrivateMetadataHosts)
	if cfg.MetadataClient != nil {
		fetcher.client = cfg.MetadataClient
	}
	return &Server{
		cfg: cfg, st: &store{db: db, now: cfg.Now}, dir: dir, authn: authn, ui: ui,
		fetcher: fetcher, touched: map[string]time.Time{},
	}, nil
}

// Register adds the endpoints to mux.
func (s *Server) Register(mux *http.ServeMux) {
	registrations := newLimiter(20, time.Hour) // client registrations per address
	requests := newLimiter(120, time.Minute)   // authorization (CIMD fetch) and token requests
	mux.HandleFunc("GET "+PathMetadata, s.metadata)
	mux.HandleFunc("POST "+PathRegister, s.limited(registrations, s.register))
	mux.HandleFunc("GET "+PathAuthorize, s.limited(requests, s.authorize))
	mux.HandleFunc("POST "+PathAuthorize, s.decide)
	mux.HandleFunc("POST "+PathToken, s.limited(requests, s.token))
	mux.HandleFunc("POST "+PathRevoke, s.limited(requests, s.revoke))
}

// Metadata returns the RFC 8414 authorization server metadata.
func (s *Server) Metadata() *oauthex.AuthServerMeta {
	return &oauthex.AuthServerMeta{
		Issuer:                                     s.cfg.Issuer,
		AuthorizationEndpoint:                      s.cfg.Issuer + PathAuthorize,
		TokenEndpoint:                              s.cfg.Issuer + PathToken,
		RegistrationEndpoint:                       s.cfg.Issuer + PathRegister,
		RevocationEndpoint:                         s.cfg.Issuer + PathRevoke,
		ScopesSupported:                            append(slices.Clone(Scopes), "offline_access"),
		ResponseTypesSupported:                     []string{"code"},
		ResponseModesSupported:                     []string{"query"},
		GrantTypesSupported:                        []string{"authorization_code", "refresh_token"},
		TokenEndpointAuthMethodsSupported:          []string{"none", "client_secret_basic", "client_secret_post"},
		RevocationEndpointAuthMethodsSupported:     []string{"none", "client_secret_basic", "client_secret_post"},
		CodeChallengeMethodsSupported:              []string{"S256"},
		ClientIDMetadataDocumentSupported:          true,
		AuthorizationResponseIssParameterSupported: true,
	}
}

func (s *Server) metadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusOK, s.Metadata())
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="gopensieve"`)
	}
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func randomToken(prefix string) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func hashSecret(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func validScopes(requested []string) ([]string, error) {
	var out []string
	for _, sc := range requested {
		if sc == "offline_access" {
			continue // refresh tokens follow the client's grant types
		}
		if !slices.Contains(Scopes, sc) {
			return nil, fmt.Errorf("unknown scope %q", sc)
		}
		if !slices.Contains(out, sc) {
			out = append(out, sc)
		}
	}
	return out, nil
}

// lookupClient loads a registered client or resolves a CIMD client_id.
func (s *Server) lookupClient(ctx context.Context, clientID string) (*Client, error) {
	c, err := s.st.client(ctx, clientID)
	if err == nil && (c.Kind != "cimd" || s.cfg.Now().Sub(c.FetchedAt) < time.Hour) {
		return c, nil
	}
	if err != nil && !errors.Is(err, errNotFound) {
		return nil, err
	}
	if !isCIMDClientID(clientID) {
		return nil, errNotFound
	}
	m, ferr := s.fetcher.fetch(ctx, clientID)
	if ferr != nil {
		if c != nil {
			return c, nil // keep using the cached document if the refresh fails
		}
		return nil, ferr
	}
	now := s.cfg.Now()
	nc := &Client{
		ID: clientID, Kind: "cimd", Name: m.ClientName, URI: m.ClientURI, RedirectURIs: m.RedirectURIs,
		GrantTypes: m.GrantTypes, TokenAuthMethod: "none", CreatedAt: now, FetchedAt: now,
	}
	if nc.Name == "" {
		nc.Name = clientID
	}
	if err := s.st.saveClient(ctx, nc); err != nil {
		return nil, err
	}
	return nc, nil
}

// ---------- registration (RFC 7591) ----------

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var m registrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&m); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "malformed JSON")
		return
	}
	if err := m.normalize(); err != nil {
		code := "invalid_client_metadata"
		if strings.Contains(err.Error(), "redirect_uri") {
			code = "invalid_redirect_uri"
		}
		oauthError(w, http.StatusBadRequest, code, err.Error())
		return
	}
	c := &Client{
		ID: randomToken("gpc_")[:26], Kind: "dcr", Name: m.ClientName, URI: m.ClientURI,
		RedirectURIs: m.RedirectURIs, GrantTypes: m.GrantTypes, TokenAuthMethod: m.TokenEndpointAuthMethod,
		CreatedAt: s.cfg.Now(),
	}
	if c.Name == "" {
		c.Name = "Unnamed MCP client"
	}
	var secret string
	if !c.Public() {
		secret = randomToken("gps_")
		c.SecretHash = hashSecret(secret)
	}
	if err := s.st.saveClient(r.Context(), c); err != nil {
		s.cfg.Logger.Error("save client", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	resp := map[string]any{
		"client_id":                  c.ID,
		"client_id_issued_at":        c.CreatedAt.Unix(),
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"grant_types":                c.GrantTypes,
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": c.TokenAuthMethod,
	}
	if secret != "" {
		resp["client_secret"] = secret
		resp["client_secret_expires_at"] = 0
	}
	s.cfg.Logger.Info("oauth client registered", "client_id", c.ID, "name", c.Name, "auth", c.TokenAuthMethod)
	writeJSON(w, http.StatusCreated, resp)
}

// ---------- authorization endpoint ----------

// authRequest is a validated authorization request, kept server-side while
// the user decides.
type authRequest struct {
	ClientID    string   `json:"client_id"`
	RedirectURI string   `json:"redirect_uri"`
	State       string   `json:"state"`
	Scopes      []string `json:"scopes"`
	Challenge   string   `json:"code_challenge"`
	Resource    string   `json:"resource"`
}

func (s *Server) redirectError(w http.ResponseWriter, r *http.Request, ar *authRequest, code, desc string) {
	u, _ := url.Parse(ar.RedirectURI)
	q := u.Query()
	q.Set("error", code)
	if desc != "" {
		q.Set("error_description", desc)
	}
	if ar.State != "" {
		q.Set("state", ar.State)
	}
	q.Set("iss", s.cfg.Issuer)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ctx := r.Context()
	clientID := q.Get("client_id")
	c, err := s.lookupClient(ctx, clientID)
	if err != nil {
		s.ui.RenderError(w, r, http.StatusBadRequest, "Unknown or invalid client.")
		return
	}
	redirectURI := q.Get("redirect_uri")
	if redirectURI == "" && len(c.RedirectURIs) == 1 {
		redirectURI = c.RedirectURIs[0]
	}
	if !matchRedirectURI(c.RedirectURIs, redirectURI) {
		// Never redirect to an unregistered URI (open redirect).
		s.ui.RenderError(w, r, http.StatusBadRequest, "The redirect URI is not registered for this client.")
		return
	}
	ar := &authRequest{ClientID: c.ID, RedirectURI: redirectURI, State: q.Get("state"),
		Challenge: q.Get("code_challenge"), Resource: q.Get("resource")}
	switch {
	case q.Get("response_type") != "code":
		s.redirectError(w, r, ar, "unsupported_response_type", "only response_type=code is supported")
		return
	case ar.Challenge == "" || q.Get("code_challenge_method") != "S256":
		s.redirectError(w, r, ar, "invalid_request", "PKCE with code_challenge_method=S256 is required")
		return
	case len(ar.Challenge) != 43:
		s.redirectError(w, r, ar, "invalid_request", "malformed code_challenge")
		return
	case ar.Resource != "" && ar.Resource != s.cfg.Resource:
		s.redirectError(w, r, ar, "invalid_target", "unknown resource")
		return
	}
	ar.Resource = s.cfg.Resource
	scopes := strings.Fields(q.Get("scope"))
	if len(scopes) == 0 {
		scopes = Scopes
	}
	if ar.Scopes, err = validScopes(scopes); err != nil {
		s.redirectError(w, r, ar, "invalid_scope", err.Error())
		return
	}
	if len(ar.Scopes) == 0 {
		s.redirectError(w, r, ar, "invalid_scope", "no supported scope requested")
		return
	}
	userID, ok := s.authn.User(r)
	if !ok {
		s.authn.RequireLogin(w, r)
		return
	}
	if !s.dir.UserActive(ctx, userID) {
		s.redirectError(w, r, ar, "access_denied", "")
		return
	}
	wss, err := s.dir.Workspaces(ctx, userID)
	if err != nil {
		s.ui.RenderError(w, r, http.StatusInternalServerError, "Workspaces could not be loaded.")
		return
	}
	params, _ := json.Marshal(ar)
	token := randomToken("gpx_")
	if err := s.st.saveConsent(ctx, hashSecret(token), userID, c.ID, params, s.cfg.Now().Add(10*time.Minute)); err != nil {
		s.ui.RenderError(w, r, http.StatusInternalServerError, "The request could not be stored.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	s.ui.RenderConsent(w, r, ConsentView{
		Action: PathAuthorize, Token: token, Client: c, RedirectURI: redirectURI, Scopes: ar.Scopes, Workspaces: wss,
	})
}

// decide handles the consent form.
func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		s.ui.RenderError(w, r, http.StatusForbidden, "Cross-site request rejected.")
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != s.cfg.Issuer {
		s.ui.RenderError(w, r, http.StatusForbidden, "Cross-site request rejected.")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.ui.RenderError(w, r, http.StatusBadRequest, "Malformed request.")
		return
	}
	userID, ok := s.authn.User(r)
	if !ok {
		s.ui.RenderError(w, r, http.StatusUnauthorized, "Your session has expired. Please start again from your MCP client.")
		return
	}
	raw, err := s.st.takeConsent(ctx, hashSecret(r.PostForm.Get("consent_token")), userID)
	if err != nil {
		s.ui.RenderError(w, r, http.StatusBadRequest, "This authorization request has expired or was already used. Please start again from your MCP client.")
		return
	}
	var ar authRequest
	if err := json.Unmarshal(raw, &ar); err != nil {
		s.ui.RenderError(w, r, http.StatusInternalServerError, "Invalid stored request.")
		return
	}
	if r.PostForm.Get("decision") != "allow" {
		s.redirectError(w, r, &ar, "access_denied", "the user denied the request")
		return
	}
	// Selected scopes may only narrow the request.
	var scopes []string
	for _, sc := range r.PostForm["scope"] {
		if slices.Contains(ar.Scopes, sc) && !slices.Contains(scopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	allowed, err := s.dir.Workspaces(ctx, userID)
	if err != nil {
		s.ui.RenderError(w, r, http.StatusInternalServerError, "Workspaces could not be loaded.")
		return
	}
	var targets []string
	for _, id := range r.PostForm["workspace"] {
		if slices.ContainsFunc(allowed, func(o WorkspaceOption) bool { return o.ID == id }) && !slices.Contains(targets, id) {
			targets = append(targets, id)
		}
	}
	if len(scopes) == 0 || len(targets) == 0 {
		s.redirectError(w, r, &ar, "access_denied", "no workspace or permission was granted")
		return
	}
	g := &Grant{ID: randomToken("")[:32], UserID: userID, ClientID: ar.ClientID, Scopes: scopes,
		Resource: ar.Resource, Workspaces: targets, CreatedAt: s.cfg.Now()}
	code := randomToken("gpo_")
	if err := s.st.createGrantWithCode(ctx, g, hashSecret(code), ar.RedirectURI, ar.Challenge, s.cfg.Now().Add(s.cfg.CodeTTL)); err != nil {
		s.cfg.Logger.Error("create grant", "err", err)
		s.redirectError(w, r, &ar, "server_error", "")
		return
	}
	s.cfg.Logger.Info("oauth grant created", "grant", g.ID, "client_id", g.ClientID, "user", userID, "workspaces", len(targets))
	u, _ := url.Parse(ar.RedirectURI)
	q := u.Query()
	q.Set("code", code)
	if ar.State != "" {
		q.Set("state", ar.State)
	}
	q.Set("iss", s.cfg.Issuer)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// ---------- token endpoint ----------

// authenticateClient verifies client credentials (or identifies a public
// client) for the token and revocation endpoints.
func (s *Server) authenticateClient(r *http.Request) (*Client, error) {
	id, secret, basic := r.BasicAuth()
	if basic {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id == "" {
		return nil, errors.New("client authentication required")
	}
	c, err := s.lookupClient(r.Context(), id)
	if err != nil {
		return nil, errors.New("unknown client")
	}
	switch c.TokenAuthMethod {
	case "none":
		if secret != "" {
			return nil, errors.New("public client must not send a secret")
		}
	case "client_secret_basic", "client_secret_post":
		if secret == "" || subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(c.SecretHash)) != 1 {
			return nil, errors.New("invalid client credentials")
		}
	}
	return c, nil
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "malformed form")
		return
	}
	c, err := s.authenticateClient(r)
	if err != nil {
		oauthError(w, http.StatusUnauthorized, "invalid_client", err.Error())
		return
	}
	if res := r.PostForm.Get("resource"); res != "" && res != s.cfg.Resource {
		oauthError(w, http.StatusBadRequest, "invalid_target", "unknown resource")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		s.exchangeCode(w, r, c)
	case "refresh_token":
		s.refresh(w, r, c)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "")
	}
}

func pkceMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, ch := range verifier {
		if !(ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || strings.ContainsRune("-._~", ch)) {
			return false
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

func (s *Server) exchangeCode(w http.ResponseWriter, r *http.Request, c *Client) {
	ctx := r.Context()
	rec, err := s.st.useCode(ctx, hashSecret(r.PostForm.Get("code")))
	if err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "invalid authorization code")
		return
	}
	if rec.alreadyUsed {
		// A code used twice may have been stolen: end the whole grant.
		_ = s.st.revokeGrant(ctx, rec.grant.ID)
		s.cfg.Logger.Warn("authorization code reused, grant revoked", "grant", rec.grant.ID)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "authorization code already used")
		return
	}
	switch {
	case rec.grant.ClientID != c.ID:
		oauthError(w, http.StatusBadRequest, "invalid_grant", "code was issued to another client")
	case s.cfg.Now().After(rec.expires):
		oauthError(w, http.StatusBadRequest, "invalid_grant", "authorization code expired")
	case r.PostForm.Get("redirect_uri") != rec.redirectURI:
		oauthError(w, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match")
	case !pkceMatches(r.PostForm.Get("code_verifier"), rec.challenge):
		oauthError(w, http.StatusBadRequest, "invalid_grant", "PKCE verification failed")
	case !rec.grant.RevokedAt.IsZero():
		oauthError(w, http.StatusBadRequest, "invalid_grant", "grant revoked")
	default:
		s.issueTokens(w, r, c, rec.grant)
	}
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request, c *Client) {
	ctx := r.Context()
	hash := hashSecret(r.PostForm.Get("refresh_token"))
	rec, err := s.st.token(ctx, hash)
	if err != nil || rec.kind != "refresh" || rec.grant.ClientID != c.ID {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "invalid refresh token")
		return
	}
	if rec.revoked || !rec.grant.RevokedAt.IsZero() || s.cfg.Now().After(rec.expires) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "refresh token expired or revoked")
		return
	}
	if !s.dir.UserActive(ctx, rec.grant.UserID) {
		_ = s.st.revokeGrant(ctx, rec.grant.ID)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "account is not active")
		return
	}
	if sc := strings.Fields(r.PostForm.Get("scope")); len(sc) > 0 {
		for _, x := range sc {
			if x != "offline_access" && !slices.Contains(rec.grant.Scopes, x) {
				oauthError(w, http.StatusBadRequest, "invalid_scope", "scope exceeds the original grant")
				return
			}
		}
	}
	ok, err := s.st.rotateRefresh(ctx, hash)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	if !ok {
		// Rotated tokens must never be used again; reuse means theft.
		_ = s.st.revokeGrant(ctx, rec.grant.ID)
		s.cfg.Logger.Warn("refresh token reused, grant revoked", "grant", rec.grant.ID)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "refresh token already used")
		return
	}
	s.issueTokens(w, r, c, rec.grant)
}

func (s *Server) issueTokens(w http.ResponseWriter, r *http.Request, c *Client, g *Grant) {
	ctx := r.Context()
	now := s.cfg.Now()
	access := randomToken("gpa_")
	if err := s.st.saveToken(ctx, hashSecret(access), g.ID, "access", now.Add(s.cfg.AccessTTL)); err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	resp := map[string]any{
		"access_token": access,
		"token_type":   "Bearer",
		"expires_in":   int(s.cfg.AccessTTL / time.Second),
		"scope":        strings.Join(g.Scopes, " "),
	}
	if c.AllowsRefresh() {
		refresh := randomToken("gpr_")
		if err := s.st.saveToken(ctx, hashSecret(refresh), g.ID, "refresh", now.Add(s.cfg.RefreshTTL)); err != nil {
			oauthError(w, http.StatusInternalServerError, "server_error", "")
			return
		}
		resp["refresh_token"] = refresh
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------- revocation (RFC 7009) ----------

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "")
		return
	}
	c, err := s.authenticateClient(r)
	if err != nil {
		oauthError(w, http.StatusUnauthorized, "invalid_client", err.Error())
		return
	}
	hash := hashSecret(r.PostForm.Get("token"))
	if rec, err := s.st.token(r.Context(), hash); err == nil && rec.grant.ClientID == c.ID {
		if rec.kind == "refresh" {
			_ = s.st.revokeGrant(r.Context(), rec.grant.ID)
		} else {
			_ = s.st.revokeToken(r.Context(), hash)
		}
	}
	w.WriteHeader(http.StatusOK) // also for unknown tokens (RFC 7009 2.2)
}

// RevokeGrant ends a grant, e.g. from the account page or on password reset.
func (s *Server) RevokeGrant(ctx context.Context, grantID string) error {
	return s.st.revokeGrant(ctx, grantID)
}

// ---------- resource server side ----------

// Verifier checks MCP access tokens for auth.RequireBearerToken.
func (s *Server) Verifier(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	if !strings.HasPrefix(token, "gpa_") {
		return nil, auth.ErrInvalidToken
	}
	rec, err := s.st.token(ctx, hashSecret(token))
	if err != nil {
		return nil, auth.ErrInvalidToken
	}
	g := rec.grant
	if rec.kind != "access" || rec.revoked || !g.RevokedAt.IsZero() || s.cfg.Now().After(rec.expires) ||
		g.Resource != s.cfg.Resource || !s.dir.UserActive(ctx, g.UserID) {
		return nil, auth.ErrInvalidToken
	}
	s.touch(ctx, g.ID)
	return &auth.TokenInfo{
		Scopes: g.Scopes, Expiration: rec.expires, UserID: g.UserID,
		Extra: map[string]any{"grant_id": g.ID, "client_id": g.ClientID, "workspaces": g.Workspaces},
	}, nil
}

// touch records grant usage at most once per minute.
func (s *Server) touch(ctx context.Context, grantID string) {
	now := s.cfg.Now()
	s.touchMu.Lock()
	last := s.touched[grantID]
	if now.Sub(last) < time.Minute {
		s.touchMu.Unlock()
		return
	}
	s.touched[grantID] = now
	s.touchMu.Unlock()
	s.st.touchGrant(ctx, grantID)
}

// UserGrants lists the active MCP client authorizations of a user.
func (s *Server) UserGrants(ctx context.Context, userID string) ([]GrantSummary, error) {
	return s.st.userGrants(ctx, userID)
}

// RevokeUserGrant revokes a grant if it belongs to the user.
func (s *Server) RevokeUserGrant(ctx context.Context, userID, grantID string) error {
	owner, err := s.st.grantOwner(ctx, grantID)
	if err != nil || owner != userID {
		return errNotFound
	}
	return s.st.revokeGrant(ctx, grantID)
}

// ClientName returns the display name of a client, or the client id.
func (s *Server) ClientName(ctx context.Context, clientID string) string {
	if c, err := s.st.client(ctx, clientID); err == nil && c.Name != "" {
		return c.Name
	}
	return clientID
}

// RevokeAllUserGrants ends every grant of a user (password or MFA reset).
func (s *Server) RevokeAllUserGrants(ctx context.Context, userID string) error {
	return s.st.revokeUserGrants(ctx, userID)
}
