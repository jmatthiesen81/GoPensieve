package service

import (
	"context"

	"gopensieve/internal/domain"
	"gopensieve/internal/store"

	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Quotas (docs/en/operations.md): storage per workspace and instance, measured from
// the real repository sizes including history. A write reserves a
// conservative budget before it starts; parallel writes see each other's
// reservations, so they cannot exceed a limit together (AC-22). After the
// commit the repository is measured again and the reservation is released.

// QuotaOptions configure instance-wide limits.
type QuotaOptions struct {
	IdeaMaxFiles            int   // files per idea tree
	InstanceMaxStorageBytes int64 // 0 = no instance limit
	InstanceMaxUsers        int   // 0 = unlimited
	MinFreeDiskBytes        int64 // writes stop below this free space
	RequestsPerMinute       int   // MCP requests per user, 0 = unlimited
	WritesPerMinute         int   // writes per user, 0 = unlimited
	MaxParallelWrites       int
}

// usage tracks measured repository sizes and open reservations.
type usage struct {
	mu       sync.Mutex
	loaded   bool
	idea     map[string]int64 // idea → bytes on disk
	ideaWS   map[string]string
	ws       map[string]int64 // workspace → sum of its ideas
	total    int64
	reserved map[string]int64 // workspace → open reservations
	resTotal int64
}

func newUsage() *usage {
	return &usage{idea: map[string]int64{}, ideaWS: map[string]string{}, ws: map[string]int64{}, reserved: map[string]int64{}}
}

// load measures all registered repositories once (lazy, first write).
func (s *Service) loadUsage(ctx context.Context) error {
	u := s.usage
	if u.loaded {
		return nil
	}
	for _, status := range []string{"active", "creating"} {
		recs, err := s.st.IdeasByStatus(ctx, status)
		if err != nil {
			return err
		}
		for _, r := range recs {
			u.setIdea(r.WorkspaceID, r.ID, s.repoSize(r.WorkspaceID, r.ID))
		}
	}
	u.loaded = true
	return nil
}

func (u *usage) setIdea(ws, idea string, n int64) {
	old := u.idea[idea]
	u.idea[idea], u.ideaWS[idea] = n, ws
	u.ws[ws] += n - old
	u.total += n - old
}

func (u *usage) dropIdea(idea string) {
	if ws, ok := u.ideaWS[idea]; ok {
		u.ws[ws] -= u.idea[idea]
		u.total -= u.idea[idea]
		delete(u.idea, idea)
		delete(u.ideaWS, idea)
	}
}

func (s *Service) repoSize(ws, idea string) int64 {
	dir, err := s.repos.Path(ws, idea)
	if err != nil {
		return 0
	}
	return dirSize(dir)
}

// storageUsed returns the measured storage of a workspace.
func (s *Service) storageUsed(ctx context.Context, workspaceID string) int64 {
	s.usage.mu.Lock()
	defer s.usage.mu.Unlock()
	if err := s.loadUsage(ctx); err != nil {
		return dirSize(filepath.Join(s.repos.Root(), workspaceID))
	}
	return s.usage.ws[workspaceID]
}

func (s *Service) maxStorage(ctx context.Context, workspaceID string) (int64, error) {
	w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return 0, ErrNotFound
	}
	if w.MaxStorageBytes.Valid {
		return w.MaxStorageBytes.Int64, nil
	}
	return s.opt.DefaultMaxStorageBytes, nil
}

func (s *Service) diskFree() int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(s.repos.Root(), &st); err != nil {
		return math.MaxInt64
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// writeEstimate is the conservative storage budget of a write: content plus
// tree and commit objects. Git compresses, so the real growth is smaller.
func writeEstimate(contentBytes, files int) int64 {
	return int64(contentBytes) + int64(files)*1024 + 16<<10
}

// writeSlot is an admitted write. done must be called exactly once.
type writeSlot struct {
	s       *Service
	ws      string
	bytes   int64
	release func()
}

// done re-measures the written repository and frees the reservation.
func (w *writeSlot) done(ideaID string) {
	u := w.s.usage
	size := int64(-1)
	if ideaID != "" {
		size = w.s.repoSize(w.ws, ideaID)
	}
	u.mu.Lock()
	u.reserved[w.ws] -= w.bytes
	u.resTotal -= w.bytes
	if size >= 0 {
		if size == 0 {
			u.dropIdea(ideaID)
		} else {
			u.setIdea(w.ws, ideaID, size)
		}
	}
	u.mu.Unlock()
	w.release()
}

// admitWrite applies the write rate limit, the limit of parallel Git
// operations and the storage quotas. reduceOnly writes (deletions) are
// allowed over quota so that users can clean up; reading always stays
// possible (docs/en/operations.md).
func (s *Service) admitWrite(ctx context.Context, p Principal, workspaceID string, estimate int64, reduceOnly bool) (*writeSlot, error) {
	if ok, wait := s.writes.allow(p.UserID, s.now()); !ok {
		return nil, fmt.Errorf("%w: too many writes; retry in %d seconds", ErrLimitExceeded, int(math.Ceil(wait.Seconds())))
	}
	select {
	case s.writeSem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := func() { <-s.writeSem }
	max, err := s.maxStorage(ctx, workspaceID)
	if err != nil {
		release()
		return nil, err
	}
	u := s.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := s.loadUsage(ctx); err != nil {
		release()
		return nil, err
	}
	if !reduceOnly {
		if used := u.ws[workspaceID] + u.reserved[workspaceID]; used+estimate > max {
			release()
			return nil, fmt.Errorf("%w: the workspace uses %s of %s storage; archive or export ideas, or ask an administrator for more space",
				ErrLimitExceeded, formatBytes(used), formatBytes(max))
		}
		if lim := s.opt.Quota.InstanceMaxStorageBytes; lim > 0 && u.total+u.resTotal+estimate > lim {
			release()
			return nil, fmt.Errorf("%w: the storage of this instance is exhausted; contact the administrator", ErrLimitExceeded)
		}
	}
	if free := s.diskFree(); free-u.resTotal-estimate < s.opt.Quota.MinFreeDiskBytes {
		release()
		s.log.Error("write refused: disk almost full", "free", free, "min_free", s.opt.Quota.MinFreeDiskBytes)
		return nil, fmt.Errorf("%w: the server is out of disk space; contact the administrator", ErrUnavailable)
	}
	u.reserved[workspaceID] += estimate
	u.resTotal += estimate
	return &writeSlot{s: s, ws: workspaceID, bytes: estimate, release: release}, nil
}

// forgetWorkspace drops all measurements of a purged workspace.
func (s *Service) forgetWorkspace(workspaceID string) {
	u := s.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	for idea, ws := range u.ideaWS {
		if ws == workspaceID {
			u.dropIdea(idea)
		}
	}
	delete(u.ws, workspaceID)
}

// AllowRequest applies the per-user MCP request rate limit. It returns the
// time to wait if the request must be refused.
func (s *Service) AllowRequest(userID string) (bool, time.Duration) {
	return s.requests.allow(userID, s.now())
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// rateLimiter is a token bucket per key: perMin tokens per minute with a
// burst of perMin. perMin 0 disables it.
type rateLimiter struct {
	mu      sync.Mutex
	perMin  int     // 0 disables the limiter
	burst   float64 // bucket size
	rate    float64 // tokens per second
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(perMin int) *rateLimiter {
	return &rateLimiter{perMin: perMin, burst: float64(perMin), rate: float64(perMin) / 60, buckets: map[string]*bucket{}}
}

// newWindowLimiter allows n events per window with a burst of n.
func newWindowLimiter(n int, window time.Duration) *rateLimiter {
	return &rateLimiter{perMin: n, burst: float64(n), rate: float64(n) / window.Seconds(), buckets: map[string]*bucket{}}
}

func (l *rateLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	if l.perMin <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	rate := l.rate
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) > 10000 {
			l.prune(now)
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) / rate * float64(time.Second))
	}
	b.tokens--
	return true, 0
}

// prune drops buckets that are full again (idle keys).
func (l *rateLimiter) prune(now time.Time) {
	full := time.Duration(l.burst / l.rate * float64(time.Second)) // time to refill completely
	for k, b := range l.buckets {
		if now.Sub(b.last) > full {
			delete(l.buckets, k)
		}
	}
}

// cleanTemp removes leftovers of interrupted imports, exports and purges.
func cleanTemp(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
}

// TotalStorage returns the measured storage of all repositories.
func (s *Service) TotalStorage(ctx context.Context) int64 {
	s.usage.mu.Lock()
	defer s.usage.mu.Unlock()
	if err := s.loadUsage(ctx); err != nil {
		return 0
	}
	return s.usage.total
}

// DiskFree returns the free space of the repository file system.
func (s *Service) DiskFree() int64 { return s.diskFree() }

// QuotaInfo is the quota state of a workspace (administration CLI).
type QuotaInfo struct {
	ID, Name                       string
	Ideas, MaxIdeas                int
	StorageBytes, MaxStorageBytes  int64
	IdeasOverride, StorageOverride bool
}

// WorkspaceQuota shows and optionally changes the quota overrides of a
// workspace. A value of -1 resets an override to the instance default.
// Only the administration CLI calls it (operator access to the server).
func (s *Service) WorkspaceQuota(ctx context.Context, workspaceID string, maxIdeas, maxStorage *int64) (*QuotaInfo, error) {
	if !domain.ValidID(workspaceID) {
		return nil, ErrNotFound
	}
	if maxIdeas != nil || maxStorage != nil {
		if err := s.st.SetWorkspaceQuota(ctx, workspaceID, maxIdeas, maxStorage); err != nil {
			return nil, err
		}
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{Action: "workspace.quota", WorkspaceID: workspaceID, Result: "ok"})
	}
	w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return nil, ErrNotFound
	}
	q := &QuotaInfo{ID: w.ID, Name: w.Name, MaxIdeas: s.opt.DefaultMaxIdeas, MaxStorageBytes: s.opt.DefaultMaxStorageBytes}
	if w.Type == "personal" {
		q.Name = "personal workspace"
	}
	if w.MaxIdeas.Valid {
		q.MaxIdeas, q.IdeasOverride = int(w.MaxIdeas.Int64), true
	}
	if w.MaxStorageBytes.Valid {
		q.MaxStorageBytes, q.StorageOverride = w.MaxStorageBytes.Int64, true
	}
	q.Ideas, _ = s.st.CountIdeas(ctx, s.st.DB.R, workspaceID)
	q.StorageBytes = s.storageUsed(ctx, workspaceID)
	return q, nil
}
