// Package service implements the use cases of GoPensieve: accounts,
// workspaces, ideas, the changeset engine, indexing and recovery. Web, MCP
// and CLI call these services; none of them talks to SQL or Git directly
// (docs/en/architecture.md). Every method enforces the policy itself.
package service

import (
	"context"
	"errors"
	"fmt"
	"gopensieve/internal/apperr"
	"log/slog"
	"sync"
	"time"

	"gopensieve/internal/auth"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/store"
)

// Errors returned by services. Adapters translate them into HTTP status codes
// or MCP error codes (docs/en/mcp.md).
var (
	// ErrNotFound is returned for missing objects and for objects the caller
	// may not see, so that existence is never revealed (docs/en/security.md).
	ErrNotFound            = errors.New("NOT_FOUND")
	ErrForbidden           = errors.New("FORBIDDEN")
	ErrInvalid             = apperr.ErrInvalid
	ErrLimitExceeded       = errors.New("LIMIT_EXCEEDED")
	ErrIdempotencyConflict = errors.New("IDEMPOTENCY_CONFLICT")
	ErrUnavailable         = errors.New("STORAGE_UNAVAILABLE")
	ErrConflict            = errors.New("CONFLICT")
)

// RevisionConflict reports a stale base_commit (REVISION_CONFLICT).
type RevisionConflict struct {
	Head string
}

func (e *RevisionConflict) Error() string {
	return "REVISION_CONFLICT: the idea changed since base_commit; read it again (head " + e.Head + ") and merge your changes"
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Limits of a single write (docs/en/operations.md).
type Limits struct {
	MaxFileBytes      int
	MaxChangesetBytes int
	MaxChangesetFiles int
}

// DefaultLimits are the proposed starting values of the concept.
var DefaultLimits = Limits{MaxFileBytes: 1 << 20, MaxChangesetBytes: 5 << 20, MaxChangesetFiles: 100}

// Options configure the services.
type Options struct {
	Limits                 Limits
	DefaultMaxIdeas        int
	DefaultMaxStorageBytes int64
	MaxTeamWorkspaces      int
	Quota                  QuotaOptions
	// DeletionGrace is the time between a deletion request and the physical
	// purge (docs/en/operations.md); 0 purges at the next run of the deletion job.
	DeletionGrace time.Duration
	// JournalPath is the append-only deletion journal outside the database.
	JournalPath string
	// TempDir holds staging data of imports and purges (same file system
	// as the repositories).
	TempDir string
	Export  ExportOptions
	// ImportMaxBytes limits an uploaded file and every bundle in an archive.
	ImportMaxBytes int64
	// ListGrants returns the MCP authorizations of a user for the account
	// export (the OAuth server lives outside the services).
	ListGrants               func(ctx context.Context, userID string) ([]ExportGrant, error)
	Version                  string
	WorkspaceCreationEnabled bool
	PasswordParams           auth.Params
	RegistrationMode         string // disabled | invite | public
	MFARequired              string // none | admins | all
	BaseURL                  string // for links in mails
	Notifier                 Notifier
	SecretBox                *auth.SecretBox
	// RevokeGrants ends all OAuth grants of a user (password reset, MFA reset).
	RevokeGrants func(ctx context.Context, userID string) error
	Logger       *slog.Logger
	Now          func() time.Time
}

// Service bundles all use cases.
type Service struct {
	st    *store.Store
	repos *gitrepo.Store
	opt   Options
	log   *slog.Logger
	now   func() time.Time

	// policyMu serializes permission changes with publishing commits: writers
	// hold the read lock from the final permission check until the ref
	// update; revocations take the write lock (docs/en/storage.md, AC-21).
	policyMu sync.RWMutex
	// wsMu serializes quota checks per workspace (single instance, 6.3).
	wsMu sync.Map
	// ips tracks failed sign-in attempts per IP address in memory.
	ips *ipTracker

	usage    *usage
	writes   *rateLimiter
	requests *rateLimiter
	writeSem chan struct{}
	// registrations limits self-registrations per address (public mode).
	registrations *rateLimiter
	journal       sync.Mutex // serializes appends to the deletion journal file

	exportSignal chan struct{}
	// maint serializes backups with purges, which move directories.
	maint sync.Mutex
}

// PauseWrites blocks every publishing write and every purge until the
// returned function is called. In-flight writes finish their ref update
// first. Used for a consistent backup snapshot (docs/en/operations.md).
func (s *Service) PauseWrites() func() {
	s.maint.Lock()
	s.policyMu.Lock()
	return func() {
		s.policyMu.Unlock()
		s.maint.Unlock()
	}
}

// New creates the services.
func New(st *store.Store, repos *gitrepo.Store, opt Options) *Service {
	if opt.Limits == (Limits{}) {
		opt.Limits = DefaultLimits
	}
	if opt.PasswordParams == (auth.Params{}) {
		opt.PasswordParams = auth.DefaultParams
	}
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.DefaultMaxIdeas == 0 {
		opt.DefaultMaxIdeas = 100
	}
	if opt.DefaultMaxStorageBytes == 0 {
		opt.DefaultMaxStorageBytes = 512 << 20
	}
	if opt.Quota.MaxParallelWrites <= 0 {
		opt.Quota.MaxParallelWrites = 8
	}
	if opt.Quota.IdeaMaxFiles <= 0 {
		opt.Quota.IdeaMaxFiles = 1000
	}
	if opt.ImportMaxBytes <= 0 {
		opt.ImportMaxBytes = 50 << 20
	}
	if opt.Export.MaxBytes <= 0 {
		opt.Export.MaxBytes = 1 << 30
	}
	if opt.Export.MaxPerUser <= 0 {
		opt.Export.MaxPerUser = 3
	}
	if opt.Export.MaxTotal <= 0 {
		opt.Export.MaxTotal = 100
	}
	if opt.Export.Retention <= 0 {
		opt.Export.Retention = 24 * time.Hour
	}
	st.Now = opt.Now
	return &Service{exportSignal: make(chan struct{}, 1), st: st, repos: repos, opt: opt, log: opt.Logger, now: opt.Now, ips: newIPTracker(),
		usage: newUsage(), writes: newRateLimiter(opt.Quota.WritesPerMinute), requests: newRateLimiter(opt.Quota.RequestsPerMinute),
		writeSem: make(chan struct{}, opt.Quota.MaxParallelWrites), registrations: newWindowLimiter(5, time.Hour)}
}

func (s *Service) workspaceLock(id string) func() {
	v, _ := s.wsMu.LoadOrStore(id, &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}
