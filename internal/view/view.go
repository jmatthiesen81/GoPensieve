// Package view defines the read models rendered by the web interface and the
// Source interface that provides them. The web layer only depends on this
// package; the application services implement Source for production and the
// demo package implements it with sample data.
package view

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned for unknown or unauthorized objects alike, so the
// web layer never reveals whether a foreign object exists (docs/en/security.md).
var ErrNotFound = errors.New("not found")

// ErrForbidden reports an action the user may not perform on a visible object.
var ErrForbidden = errors.New("forbidden")

// ErrInvalid reports invalid input; the message explains it (English).
var ErrInvalid = errors.New("invalid input")

// Status of an idea (docs/en/domain.md).
type Status string

const (
	StatusIdea          Status = "idea"
	StatusConcept       Status = "concept"
	StatusReady         Status = "ready"
	StatusInDevelopment Status = "in_development"
	StatusImplemented   Status = "implemented"
	StatusOnHold        Status = "on_hold"
	StatusArchived      Status = "archived"
	StatusDiscarded     Status = "discarded"
)

// AllStatuses in display order.
var AllStatuses = []Status{
	StatusIdea, StatusConcept, StatusReady, StatusInDevelopment,
	StatusImplemented, StatusOnHold, StatusArchived, StatusDiscarded,
}

// Active reports whether ideas with this status appear in active overviews.
func (s Status) Active() bool { return s != StatusArchived && s != StatusDiscarded }

// User is the signed-in account.
type User struct {
	ID          string
	Name        string
	Email       string
	InstanceAdm bool
	Locale      string
	MFAEnabled  bool
}

// Workspace as seen by the current user.
type Workspace struct {
	ID          string
	Name        string
	Type        string // personal | team
	Role        string // owner | admin | member | viewer
	IdeaCount   int
	MemberCount int
	Quota       Quota
}

// Quota usage of a workspace.
type Quota struct {
	Ideas, MaxIdeas          int
	StorageBytes, MaxStorage int64
}

// IdeasPercent is the idea quota usage in percent.
func (q Quota) IdeasPercent() int { return percent(int64(q.Ideas), int64(q.MaxIdeas)) }

// StoragePercent is the storage quota usage in percent.
func (q Quota) StoragePercent() int { return percent(q.StorageBytes, q.MaxStorage) }

func percent(v, max int64) int {
	if max <= 0 {
		return 0
	}
	p := int(v * 100 / max)
	if p > 100 {
		return 100
	}
	return p
}

// IdeaSummary is one row of the idea list.
type IdeaSummary struct {
	ID            string
	Title         string
	Slug          string
	Summary       string
	Status        Status
	Tags          []string
	UpdatedAt     time.Time
	OpenQuestions int
	Documents     int
	Restricted    bool // concept ACL limits access within the workspace
}

// Relation between two ideas (docs/en/domain.md).
type Relation struct {
	Type     string
	Target   IdeaSummary
	Incoming bool
}

// TreeEntry is a file of an idea repository.
type TreeEntry struct {
	Path  string
	Title string
	Size  int64
	Kind  string // document | decision | question | progress | metadata
}

// IdeaDetail is the concept overview page.
type IdeaDetail struct {
	IdeaSummary
	CreatedAt    time.Time
	Head         string
	Relations    []Relation
	Tree         []TreeEntry
	LastCommit   Commit
	Decisions    []Entry
	Questions    []Entry
	LastProgress *Entry
	CommitCount  int
}

// Document is a rendered Markdown file at a commit.
type Document struct {
	Idea       IdeaSummary
	Path       string
	Title      string
	Commit     string
	Historical bool // not the current HEAD
	HTML       string
	TOC        []Heading
	Raw        string
	Size       int64
	Tree       []TreeEntry
}

// Heading is an entry of a document's table of contents.
type Heading struct {
	Level int
	Text  string
	ID    string
}

// Commit is one entry of the history.
type Commit struct {
	ID      string
	Parent  string
	Message string
	Author  string
	// AuthorDeleted hides the name of an author who deleted the account
	// (docs/en/operations.md); the Git history keeps it.
	AuthorDeleted bool
	// Imported marks commits that came in with an import: author and
	// trailers were not recorded by this instance and are not verified.
	Imported   bool
	Client     string // OAuth client that wrote the change
	Model      string // optional, unverified model name
	Time       time.Time
	Files      int
	Insertions int
	Deletions  int
}

// Short returns the abbreviated commit ID.
func (c Commit) Short() string {
	if len(c.ID) > 8 {
		return c.ID[:8]
	}
	return c.ID
}

// HistoryQuery selects a page of the history (docs/en/operations.md: never the
// complete history at once).
type HistoryQuery struct {
	Path     string
	Page     int
	PageSize int
}

// HistoryPage is one page of commits, newest first.
type HistoryPage struct {
	Commits []Commit
	Page    int
	HasMore bool
}

// Changeset is a commit with its per-file diff.
type Changeset struct {
	Idea   IdeaSummary
	Commit Commit
	Files  []FileDiff
}

// FileDiff is the diff of one file.
type FileDiff struct {
	Path       string
	Change     string // added | modified | deleted
	Insertions int
	Deletions  int
	Hunks      []Hunk
	Truncated  bool
}

// Hunk is a block of changed lines with context.
type Hunk struct {
	Header string
	Lines  []DiffLine
}

// DiffLine is one line of a unified diff.
type DiffLine struct {
	Kind  string // context | add | del
	OldNo int
	NewNo int
	Text  string
}

// Entry is a structured document: decision, question or progress report
// (docs/en/domain.md).
type Entry struct {
	ID        string
	Type      string // decision | question | progress
	Title     string
	Status    string
	Date      time.Time
	Path      string
	DecidedBy string
	Summary   string
	Evidence  []Evidence
}

// Evidence of a progress report: claimed by an agent or verified.
type Evidence struct {
	Type string // claimed | verified
	Ref  string
	Note string
}

// Dashboard is the workspace start page.
type Dashboard struct {
	StatusCounts  map[Status]int
	Recent        []IdeaSummary
	OpenQuestions []QuestionRef
	Activity      []Activity
}

// QuestionRef is an open question with its idea.
type QuestionRef struct {
	Idea  IdeaSummary
	Entry Entry
}

// Activity is a recent change in the workspace.
type Activity struct {
	Idea   IdeaSummary
	Commit Commit
}

// IdeaQuery filters the idea list.
type IdeaQuery struct {
	Text            string
	Status          Status
	Tag             string
	Sort            string // updated | title | status
	IncludeInactive bool
	Page            int
	PageSize        int
}

// SearchHit is an idea with a matching snippet.
type SearchHit struct {
	IdeaSummary
	Snippet string // already escaped HTML with <mark> highlights
	Path    string
}

// IdeaPage is a page of the idea list.
type IdeaPage struct {
	Items      []SearchHit
	Total      int
	Page       int
	Pages      int
	Tags       []string
	IndexStale bool
}

// Member of a team workspace.
type Member struct {
	UserID   string
	Name     string
	Email    string
	Role     string
	JoinedAt time.Time
	MFA      bool
}

// Invitation to a team workspace or the instance.
type Invitation struct {
	ID        string
	Email     string
	Role      string
	InvitedBy string
	ExpiresAt time.Time
}

// WorkspaceSettings is the team management page.
type WorkspaceSettings struct {
	Workspace   Workspace
	Members     []Member
	Invitations []Invitation
	Restricted  []IdeaSummary
}

// Session is a browser session of the current user.
type Session struct {
	ID        string
	Device    string
	IP        string
	CreatedAt time.Time
	LastSeen  time.Time
	Current   bool
}

// Grant is a MCP client authorization.
type Grant struct {
	ID         string
	Client     string
	ClientURI  string
	Scopes     []string
	Workspaces []string
	CreatedAt  time.Time
	LastUsed   time.Time
}

// Account is the account settings page.
type Account struct {
	User          User
	Sessions      []Session
	Grants        []Grant
	RecoveryCodes int
	MFARequired   bool
}

// AdminUser is a row of the user administration.
type AdminUser struct {
	User
	Status     string // active | pending | locked
	Workspaces int
	CreatedAt  time.Time
	LastLogin  time.Time
}

// Admin is the instance administration page.
type Admin struct {
	Users            []AdminUser
	Version          string
	RegistrationMode string
	MFARequired      string
	Uptime           time.Duration
	Repositories     int
	StaleIndexes     int
	Quarantined      int
	DiskUsed         int64
	DiskFree         int64
	LastBackup       time.Time
	PendingDeletions int
	Deletions        []PendingDeletion
	Invitations      []Invitation
	Self             string // user id of the viewing admin
	Suspicious       []Suspicious
}

// Suspicious is an account with many failed sign-in or MFA attempts.
type Suspicious struct {
	Account  string
	Kind     string // login | mfa
	Failures int
	IPs      int
	Last     time.Time
}

// Source provides the read models for one signed-in user. Every method must
// enforce workspace membership and concept permissions and return
// ErrNotFound for anything the user may not read.
type Source interface {
	CurrentUser(ctx context.Context) (User, error)
	Workspaces(ctx context.Context) ([]Workspace, error)
	Workspace(ctx context.Context, wsID string) (Workspace, error)
	Dashboard(ctx context.Context, wsID string) (Dashboard, error)
	Ideas(ctx context.Context, wsID string, q IdeaQuery) (IdeaPage, error)
	Idea(ctx context.Context, wsID, ideaID string) (IdeaDetail, error)
	Document(ctx context.Context, wsID, ideaID, path, commit string) (Document, error)
	History(ctx context.Context, wsID, ideaID string, q HistoryQuery) (HistoryPage, error)
	Changeset(ctx context.Context, wsID, ideaID, commit string) (Changeset, error)
	Entries(ctx context.Context, wsID, ideaID, kind string) ([]Entry, error)
	WorkspaceSettings(ctx context.Context, wsID string) (WorkspaceSettings, error)
	Account(ctx context.Context) (Account, error)
	Admin(ctx context.Context) (Admin, error)
	Exports(ctx context.Context) ([]Export, error)
	DeletionPlan(ctx context.Context) (DeletionPlan, error)
}

// Export is an export job of the current user (docs/en/operations.md).
type Export struct {
	ID        string
	Kind      string // idea_bundle | idea_zip | workspace | account
	Label     string
	Status    string // queued | running | ready | failed
	Size      int64
	Error     string // too_large | no_access | disk_full | export failed
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Pending reports whether the job has not finished yet.
func (e Export) Pending() bool { return e.Status == "queued" || e.Status == "running" }

// DeletionPlan shows what deleting the own account does.
type DeletionPlan struct {
	PersonalIdeas int
	SoleTeams     []SoleTeam
	OtherTeams    []string
	PurgeAfter    time.Time
	NeedsCode     bool
}

// SoleTeam is a team workspace the user owns alone.
type SoleTeam struct {
	ID      string
	Name    string
	Ideas   int
	Members []Member // candidates for the ownership
}

// PendingDeletion is an account or workspace waiting for its purge.
type PendingDeletion struct {
	ID          string
	Kind        string // user | workspace
	Label       string
	RequestedAt time.Time
	PurgeAfter  time.Time
}

// ImportResult is shown after an import.
type ImportResult struct {
	Ideas    []ImportedIdea
	Warnings []string
}

// ImportedIdea is an idea created by an import.
type ImportedIdea struct {
	ID       string
	Title    string
	Snapshot bool
}
