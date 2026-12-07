package web

import (
	"net"
	"net/http/httptest"
	"testing"
)

func TestClientIPTrustsOnlyConfiguredProxies(t *testing.T) {
	_, docker, _ := net.ParseCIDR("172.16.0.0/12")
	s := &Server{opt: Options{TrustedProxies: []*net.IPNet{docker}}}
	cases := []struct {
		remote, xff, want string
	}{
		{"203.0.113.5:4000", "1.2.3.4", "203.0.113.5"},                  // untrusted peer: header ignored
		{"172.18.0.2:4000", "198.51.100.9", "198.51.100.9"},             // via proxy
		{"172.18.0.2:4000", "6.6.6.6, 198.51.100.9", "198.51.100.9"},    // spoofed left entry ignored
		{"172.18.0.2:4000", "198.51.100.9, 172.18.0.3", "198.51.100.9"}, // chain of trusted proxies
		{"172.18.0.2:4000", "", "172.18.0.2"},
		{"172.18.0.2:4000", "garbage", "172.18.0.2"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := s.clientIP(r); got != c.want {
			t.Errorf("remote %s xff %q: got %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}
