package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// validRedirectURI checks a redirect URI at registration time (OAuth 2.1,
// RFC 8252): https, http only on loopback, or a private-use scheme for native
// apps. Fragments and dangerous schemes are rejected.
func validRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return fmt.Errorf("redirect_uri %q is not an absolute URI", raw)
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return fmt.Errorf("redirect_uri %q must not contain a fragment", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		if u.Host == "" {
			return fmt.Errorf("redirect_uri %q has no host", raw)
		}
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return fmt.Errorf("redirect_uri %q: http is only allowed for loopback addresses", raw)
		}
	case "javascript", "data", "file", "vbscript", "about", "blob", "ftp", "ws", "wss":
		return fmt.Errorf("redirect_uri %q uses a forbidden scheme", raw)
	default:
		// Private-use URI scheme of a native app (RFC 8252 7.1), e.g.
		// com.example.app:/callback. Require a dot to avoid generic schemes.
		if !strings.Contains(u.Scheme, ".") {
			return fmt.Errorf("redirect_uri %q: custom schemes must be reverse domain names", raw)
		}
	}
	return nil
}

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// matchRedirectURI compares a requested redirect URI with a registered one:
// exact match, except that the port of loopback URIs may vary (RFC 8252 7.3).
func matchRedirectURI(registered []string, requested string) bool {
	ru, err := url.Parse(requested)
	if err != nil {
		return false
	}
	for _, r := range registered {
		if r == requested {
			return true
		}
		u, err := url.Parse(r)
		if err != nil {
			continue
		}
		if u.Scheme == "http" && ru.Scheme == "http" && isLoopbackHost(u.Hostname()) &&
			u.Hostname() == ru.Hostname() && u.Path == ru.Path && u.RawQuery == ru.RawQuery {
			return true
		}
	}
	return false
}

// registrationRequest is the RFC 7591 client metadata we accept.
type registrationRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	ClientName              string   `json:"client_name"`
	ClientURI               string   `json:"client_uri"`
	Scope                   string   `json:"scope"`
	// Present in CIMD documents.
	ClientID string `json:"client_id"`
}

func (m *registrationRequest) normalize() error {
	if len(m.RedirectURIs) == 0 || len(m.RedirectURIs) > 10 {
		return errors.New("redirect_uris must contain 1 to 10 URIs")
	}
	for _, r := range m.RedirectURIs {
		if err := validRedirectURI(r); err != nil {
			return err
		}
	}
	if m.TokenEndpointAuthMethod == "" {
		m.TokenEndpointAuthMethod = "client_secret_basic" // RFC 7591 default
	}
	switch m.TokenEndpointAuthMethod {
	case "none", "client_secret_basic", "client_secret_post":
	default:
		return fmt.Errorf("token_endpoint_auth_method %q is not supported", m.TokenEndpointAuthMethod)
	}
	if len(m.GrantTypes) == 0 {
		m.GrantTypes = []string{"authorization_code"}
	}
	for _, g := range m.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			return fmt.Errorf("grant_type %q is not supported", g)
		}
	}
	for _, rt := range m.ResponseTypes {
		if rt != "code" {
			return fmt.Errorf("response_type %q is not supported", rt)
		}
	}
	m.ClientName = truncate(strings.TrimSpace(m.ClientName), 100)
	if m.ClientURI != "" {
		if u, err := url.Parse(m.ClientURI); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			m.ClientURI = ""
		}
	}
	return nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// isCIMDClientID reports whether a client_id is a Client ID Metadata
// Document URL: https with a path component.
func isCIMDClientID(id string) bool {
	u, err := url.Parse(id)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.Path != "" && u.Path != "/" && u.Fragment == "" && u.User == nil
}

// metadataFetcher retrieves CIMD documents with SSRF protection: https only,
// public IP addresses only, no redirects, small size and short timeout.
type metadataFetcher struct {
	client *http.Client
}

func newMetadataFetcher(allowPrivate bool) *metadataFetcher {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if !allowPrivate {
		dialer.Control = func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || !publicIP(ip) {
				return fmt.Errorf("refusing to connect to non-public address %s", host)
			}
			return nil
		}
	}
	tr := &http.Transport{
		DialContext:            dialer.DialContext,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
	}
	return &metadataFetcher{client: &http.Client{
		Transport:     tr,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// blockedNets are special-purpose ranges (IANA registries) that a CIMD
// fetch must never reach, in addition to the net.IP predicates below.
var blockedNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, c := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32",
		"64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "fc00::/7", "fec0::/10",
	} {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}()

// publicIP reports whether ip is a globally routable unicast address.
// Addresses that embed an IPv4 address (NAT64, 6to4, mapped) are checked
// with the embedded address as well.
func publicIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	for _, p := range blockedNets {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

func (f *metadataFetcher) fetch(ctx context.Context, clientID string) (*registrationRequest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch client metadata: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch client metadata: status %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<10+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 5<<10 {
		return nil, errors.New("client metadata document larger than 5 KiB")
	}
	var m registrationRequest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("client metadata document: %w", err)
	}
	if m.ClientID != clientID {
		return nil, errors.New("client metadata document: client_id does not match its URL")
	}
	if m.TokenEndpointAuthMethod == "" {
		m.TokenEndpointAuthMethod = "none"
	}
	if m.TokenEndpointAuthMethod != "none" {
		return nil, errors.New("client metadata document: only public clients (token_endpoint_auth_method none) are supported")
	}
	return &m, m.normalize()
}
