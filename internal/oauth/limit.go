package oauth

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Per-address limits for the unauthenticated endpoints (docs/en/operations.md):
// client registration and CIMD fetches write to the database or cause
// outbound requests, so they must not be callable without bounds.

type limiter struct {
	mu      sync.Mutex
	burst   float64
	rate    float64 // tokens per second
	buckets map[string]*tokenBucket
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(n int, window time.Duration) *limiter {
	return &limiter{burst: float64(n), rate: float64(n) / window.Seconds(), buckets: map[string]*tokenBucket{}}
}

func (l *limiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) > 10000 {
			full := time.Duration(l.burst / l.rate * float64(time.Second))
			for k, x := range l.buckets {
				if now.Sub(x.last) > full {
					delete(l.buckets, k)
				}
			}
		}
		b = &tokenBucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	}
	b.tokens--
	return true, 0
}

// limited wraps h with a per-address limit; the address comes from
// Config.ClientIP (trusted proxies) or the connection.
func (s *Server) limited(l *limiter, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := r.RemoteAddr
		if s.cfg.ClientIP != nil {
			ip = s.cfg.ClientIP(r)
		}
		if ok, wait := l.allow(ip, s.cfg.Now()); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			oauthError(w, http.StatusTooManyRequests, "slow_down", "too many requests; retry later")
			return
		}
		h(w, r)
	}
}

// PruneClients removes registered clients that never received a grant and
// are older than maxAge (abandoned or abusive registrations).
func (s *Server) PruneClients(ctx context.Context, maxAge time.Duration) (int64, error) {
	res, err := s.st.db.W.ExecContext(ctx, `DELETE FROM oauth_clients WHERE created_at < ?
		AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = oauth_clients.client_id)`, ts(s.cfg.Now().Add(-maxAge)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
