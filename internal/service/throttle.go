package service

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"time"

	"gopensieve/internal/store"
)

// Throttling of sign-in and second-factor attempts (docs/en/security.md).
//
//  1. Per IP address, in memory and bounded: stops floods before they reach
//     the database (SQLite has a single writer).
//  2. Per account and IP, in the database: a hard limit that only blocks
//     this combination, so an attacker cannot lock the real user out.
//  3. Per account from any address, in the database: growing waiting times
//     instead of a lock, an audit entry and a notice for administrators.
const (
	throttleWindow       = 15 * time.Minute
	ipMaxFailures        = 30
	pairMaxFailures      = 10
	accountSoftLimit     = 20
	accountMaxDelay      = time.Minute
	ipTrackerMaxEntries  = 50_000
	authFailureRetention = 24 * time.Hour
)

type ipTracker struct {
	mu      sync.Mutex
	entries map[string][]time.Time
}

func newIPTracker() *ipTracker { return &ipTracker{entries: map[string][]time.Time{}} }

func recent(ts []time.Time, now time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < throttleWindow {
			out = append(out, t)
		}
	}
	return out
}

func (t *ipTracker) blocked(ip string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := recent(t.entries[ip], now)
	if len(r) == 0 {
		delete(t.entries, ip)
		return false
	}
	t.entries[ip] = r
	return len(r) >= ipMaxFailures
}

func (t *ipTracker) fail(ip string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.entries[ip]; !ok && len(t.entries) >= ipTrackerMaxEntries {
		t.prune(now)
	}
	r := append(recent(t.entries[ip], now), now)
	if len(r) > ipMaxFailures {
		r = r[len(r)-ipMaxFailures:]
	}
	t.entries[ip] = r
}

// prune drops expired entries and, if still full, the stalest ones, so the
// tracker never grows beyond its bound (memory exhaustion by many IPs).
func (t *ipTracker) prune(now time.Time) {
	for ip, ts := range t.entries {
		if r := recent(ts, now); len(r) == 0 {
			delete(t.entries, ip)
		}
	}
	for len(t.entries) >= ipTrackerMaxEntries {
		oldestIP, oldest := "", now
		for ip, ts := range t.entries {
			if last := ts[len(ts)-1]; !last.After(oldest) {
				oldestIP, oldest = ip, last
			}
		}
		delete(t.entries, oldestIP)
	}
}

func (t *ipTracker) size() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.entries)
}

// accountKey normalizes the account identifier of a login attempt.
func accountKey(kind, account string) string {
	if kind == "login" {
		if e, err := NormalizeEmail(account); err == nil {
			return e
		}
		a := strings.ToLower(strings.TrimSpace(account))
		if len(a) > 254 {
			a = a[:254]
		}
		return a
	}
	return account
}

// ipKey groups IPv6 addresses by their /64 network, the smallest block a
// single customer usually gets; otherwise rotating addresses inside it
// would bypass the per-address limits.
func ipKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Is4() || a.Is4In6() {
		if err == nil {
			return a.Unmap().String()
		}
		return ip
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}

// checkThrottle returns ErrLimitExceeded if an attempt must not be made now.
func (s *Service) checkThrottle(ctx context.Context, kind, account, ip string) error {
	ip = ipKey(ip)
	now := s.now()
	if s.ips.blocked(ip, now) {
		return ErrLimitExceeded
	}
	pair, _, err := s.st.AuthFailures(ctx, kind, account, ip, now.Add(-throttleWindow))
	if err != nil {
		return err
	}
	if pair >= pairMaxFailures {
		return ErrLimitExceeded
	}
	total, last, err := s.st.AuthFailures(ctx, kind, account, "", now.Add(-throttleWindow))
	if err != nil {
		return err
	}
	if total >= accountSoftLimit && now.Sub(last) < accountDelay(total) {
		return ErrLimitExceeded
	}
	return nil
}

// accountDelay grows exponentially above the soft limit: 1 s, 2 s, 4 s …
// up to one minute between attempts on the same account.
func accountDelay(failures int) time.Duration {
	n := failures - accountSoftLimit
	if n < 0 {
		return 0
	}
	if n > 6 {
		return accountMaxDelay
	}
	return min(time.Duration(1<<n)*time.Second, accountMaxDelay)
}

func (s *Service) recordFailure(ctx context.Context, kind, account, ip string) {
	ip = ipKey(ip)
	now := s.now()
	s.ips.fail(ip, now)
	if err := s.st.RecordAuthFailure(ctx, kind, account, ip, now); err != nil {
		s.log.Error("record auth failure", "err", err)
		return
	}
	if total, _, err := s.st.AuthFailures(ctx, kind, account, "", now.Add(-throttleWindow)); err == nil && total == accountSoftLimit {
		s.log.Warn("many failed attempts on one account", "kind", kind)
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{Action: "auth.suspicious", Target: account, Result: kind, Detail: ip})
	}
}

func (s *Service) clearFailures(ctx context.Context, kind, account, ip string) {
	ip = ipKey(ip)
	_ = s.st.ClearAuthFailures(ctx, kind, account, ip)
}

// PruneAuthFailures removes old failed attempts (called periodically).
func (s *Service) PruneAuthFailures(ctx context.Context) error {
	return s.st.PruneAuthFailures(ctx, s.now().Add(-authFailureRetention))
}
