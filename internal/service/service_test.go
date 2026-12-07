package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gopensieve/internal/auth"
	"gopensieve/internal/domain"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/storage/sqlitedb"
	"gopensieve/internal/store"
)

type env struct {
	t     *testing.T
	dir   string
	db    *sqlitedb.DB
	repos *gitrepo.Store
	svc   *Service
}

var fastHash = auth.Params{Memory: 1024, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	e := &env{t: t, dir: dir}
	e.open()
	t.Cleanup(func() { e.db.Close() })
	return e
}

// open (re)creates the services on the same data directory, like a restart.
func (e *env) open() {
	e.t.Helper()
	if e.db != nil {
		e.db.Close()
	}
	var err error
	if e.db, err = sqlitedb.Open(context.Background(), filepath.Join(e.dir, "database.sqlite")); err != nil {
		e.t.Fatal(err)
	}
	if e.repos, err = gitrepo.New(filepath.Join(e.dir, "workspaces"), filepath.Join(e.dir, "tmp")); err != nil {
		e.t.Fatal(err)
	}
	e.repos.Sync = false
	e.svc = New(store.New(e.db), e.repos, Options{PasswordParams: fastHash, WorkspaceCreationEnabled: true, MaxTeamWorkspaces: 5,
		JournalPath: filepath.Join(e.dir, "deletion-journal.jsonl"), TempDir: filepath.Join(e.dir, "tmp"),
		Export: ExportOptions{Dir: filepath.Join(e.dir, "exports")}})
}

var ctx = context.Background()

func (e *env) user(email string) (*store.User, string) {
	e.t.Helper()
	u, err := e.svc.CreateAccount(ctx, NewAccount{Email: email, Name: strings.Split(email, "@")[0], Password: "correct horse battery"})
	if err != nil {
		e.t.Fatal(err)
	}
	ws, err := e.svc.st.PersonalWorkspace(ctx, e.db.R, u.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return u, ws.ID
}

func mcp(userID string, workspaces ...string) Principal {
	return Principal{UserID: userID, ClientID: "test-client", Grant: &Grant{Workspaces: workspaces, Scopes: []string{
		ScopeWorkspacesRead, ScopeIdeasRead, ScopeIdeasWrite, ScopeDocumentsRead, ScopeDocumentsWrite, ScopeHistoryRead, ScopeProgressWrite}}}
}

func (e *env) create(p Principal, ws, title string) *WriteResult {
	e.t.Helper()
	res, err := e.svc.CreateIdea(ctx, p, CreateIdeaRequest{WorkspaceID: ws, Title: title, Summary: "Summary of " + title, Tags: []string{"Test Tag"}})
	if err != nil {
		e.t.Fatalf("create %s: %v", title, err)
	}
	return res
}

// ---- accounts and workspaces ----

func TestBootstrapAndActivation(t *testing.T) {
	e := newEnv(t)
	admin, err := e.svc.BootstrapAdmin(ctx, NewAccount{Email: " Admin@Example.org ", Name: "Admin", Password: "correct horse battery"})
	if err != nil || admin.Email != "admin@example.org" || admin.InstanceRole != "admin" {
		t.Fatalf("bootstrap: %+v %v", admin, err)
	}
	if _, err := e.svc.BootstrapAdmin(ctx, NewAccount{Email: "b@example.org", Name: "B", Password: "correct horse battery"}); !errors.Is(err, ErrAdminExists) {
		t.Fatalf("second bootstrap: %v", err)
	}
	if _, err := e.svc.CreateAccount(ctx, NewAccount{Email: "ADMIN@example.org", Name: "Dup", Password: "correct horse battery"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate email (case-insensitive) accepted: %v", err)
	}
	if _, err := e.svc.CreateAccount(ctx, NewAccount{Email: "c@example.org", Name: "C", Password: "short"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("weak password accepted")
	}
	// AC-17: activating again never creates a second personal workspace.
	for i := 0; i < 3; i++ {
		if err := e.svc.ActivateAccount(ctx, admin.ID); err != nil {
			t.Fatal(err)
		}
	}
	ws, _ := e.svc.Workspaces(ctx, Session(admin.ID))
	if len(ws) != 1 || ws[0].Type != "personal" || ws[0].Role != "owner" {
		t.Fatalf("workspaces after repeated activation: %+v", ws)
	}
	if _, err := e.svc.Authenticate(ctx, "admin@EXAMPLE.org", "correct horse battery"); err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, err := e.svc.Authenticate(ctx, "admin@example.org", "wrong password!!"); !errors.Is(err, ErrBadCredentials) {
		t.Fatal("wrong password accepted")
	}
	if _, err := e.svc.Authenticate(ctx, "nobody@example.org", "whatever password"); !errors.Is(err, ErrBadCredentials) {
		t.Fatal("unknown account must give the same error")
	}
}

// AC-23: the last owner cannot be removed; ownership can be transferred.
func TestTeamRolesAndLastOwner(t *testing.T) {
	e := newEnv(t)
	owner, _ := e.user("owner@example.org")
	admin, _ := e.user("admin@example.org")
	member, _ := e.user("member@example.org")
	team, err := e.svc.CreateTeamWorkspace(ctx, Session(owner.ID), "Platform Team")
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.svc.AddMember(ctx, Session(owner.ID), team.ID, "admin@example.org", "admin"))
	must(e.svc.AddMember(ctx, Session(admin.ID), team.ID, "member@example.org", "member"))
	if err := e.svc.AddMember(ctx, Session(admin.ID), team.ID, "owner@example.org", "owner"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin assigned owner role: %v", err)
	}
	if err := e.svc.SetRole(ctx, Session(member.ID), team.ID, admin.ID, "viewer"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member changed roles: %v", err)
	}
	if err := e.svc.RemoveMember(ctx, Session(owner.ID), team.ID, owner.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("last owner removed: %v", err)
	}
	if err := e.svc.SetRole(ctx, Session(owner.ID), team.ID, owner.ID, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("last owner demoted: %v", err)
	}
	must(e.svc.TransferOwnership(ctx, Session(owner.ID), team.ID, admin.ID))
	if r, _ := e.svc.st.Role(ctx, e.db.R, team.ID, owner.ID); r != "admin" {
		t.Fatalf("previous owner role %s", r)
	}
	must(e.svc.RemoveMember(ctx, Session(member.ID), team.ID, member.ID)) // leaving is always allowed
	_, personal := e.user("x@example.org")
	if err := e.svc.AddMember(ctx, Session(owner.ID), personal, "member@example.org", "member"); err == nil {
		t.Fatal("member added to a foreign personal workspace")
	}
	if _, err := e.svc.CreateTeamWorkspace(ctx, mcp(owner.ID, team.ID), "via MCP"); !errors.Is(err, ErrForbidden) {
		t.Fatal("MCP clients must not manage workspaces")
	}
}

// ---- ideas, changesets, history ----

// AC-01, AC-02, AC-03, AC-07 (read side), AC-30.
func TestCreateChangeReadSearch(t *testing.T) {
	e := newEnv(t)
	u, ws := e.user("alex@example.org")
	p := mcp(u.ID, ws)
	created := e.create(p, ws, "SSH Access Gateway")
	if !created.Committed || created.ParentCommit != "" || created.IndexPending {
		t.Fatalf("create: %+v", created)
	}
	res, err := e.svc.ApplyChangeset(ctx, p, ChangesetRequest{
		WorkspaceID: ws, IdeaID: created.IdeaID, BaseCommit: created.Commit, Message: "Add security and access concept",
		Changes: []FileChange{
			{Path: "security.md", Operation: "create", Content: "# Security\n\nZugriffsverwaltung über die Hauptstraße.\n"},
			{Path: "README.md", Operation: "append", Content: "\nSee security.md.\n"},
		},
		Meta: &MetaPatch{Status: ptr(domain.StatusConcept), Tags: &[]string{"SSH", "security"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ChangedFiles != 3 || res.ParentCommit != created.Commit {
		t.Fatalf("changeset: %+v", res)
	}
	detail, err := e.svc.Idea(ctx, p, ws, created.IdeaID)
	if err != nil || detail.Meta.Status != domain.StatusConcept || detail.CommitCount != 2 || !detail.CanWrite {
		t.Fatalf("detail: %+v %v", detail, err)
	}
	for _, q := range []string{"zugriff", "Strasse", "hauptstr", "ssh gateway", "certificate -nothing"} {
		list, err := e.svc.ListIdeas(ctx, p, ws, ListQuery{Text: q})
		if err != nil {
			t.Fatal(err)
		}
		if q == "certificate -nothing" {
			if list.Total != 0 {
				t.Errorf("%q: unexpected hit", q)
			}
			continue
		}
		if list.Total != 1 {
			t.Errorf("search %q: %d results", q, list.Total)
		}
	}
	list, _ := e.svc.ListIdeas(ctx, p, ws, ListQuery{Text: "strasse"})
	if len(list.Items) == 1 && !strings.Contains(list.Items[0].Snippet, "<mark>straße</mark>") {
		t.Errorf("snippet does not highlight the original spelling: %q", list.Items[0].Snippet)
	}
	old, err := e.svc.Document(ctx, p, ws, created.IdeaID, "README.md", created.Commit)
	if err != nil || !old.Historical || strings.Contains(old.Content, "security.md") {
		t.Fatalf("historical read: %+v %v", old, err)
	}
	ci, diff, err := e.svc.Changeset(ctx, p, ws, created.IdeaID, res.Commit)
	if err != nil || len(diff) != 3 || ci.Trailers["Client-Id"] != "test-client" || ci.Trailers["User-Id"] != u.ID {
		t.Fatalf("changeset view: %+v %v %v", ci, len(diff), err)
	}
	// Revision conflict with the old base.
	_, err = e.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: created.IdeaID, BaseCommit: created.Commit,
		Message: "stale", Changes: []FileChange{{Path: "x.md", Operation: "create", Content: "x"}}})
	var rc *RevisionConflict
	if !errors.As(err, &rc) || rc.Head != res.Commit {
		t.Fatalf("stale base: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestWriteValidation(t *testing.T) {
	e := newEnv(t)
	u, ws := e.user("alex@example.org")
	p := mcp(u.ID, ws)
	c := e.create(p, ws, "Idea")
	base := c.Commit
	cases := map[string]ChangesetRequest{
		"idea.yaml direct": {Changes: []FileChange{{Path: "idea.yaml", Operation: "update", Content: "x"}}},
		"bad status":       {Meta: &MetaPatch{Status: ptr(domain.Status("done"))}},
		"empty title":      {Meta: &MetaPatch{Title: ptr("  ")}},
		"self relation":    {Meta: &MetaPatch{AddRelations: []domain.Relation{{Type: "related", Target: c.IdeaID}}}},
		"unknown target":   {Meta: &MetaPatch{AddRelations: []domain.Relation{{Type: "related", Target: domain.NewID()}}}},
		"delete readme":    {Changes: []FileChange{{Path: "README.md", Operation: "delete"}}},
		"traversal":        {Changes: []FileChange{{Path: "../x.md", Operation: "create", Content: "x"}}},
		"binary":           {Changes: []FileChange{{Path: "image.png", Operation: "create", Content: "x"}}},
		"too large":        {Changes: []FileChange{{Path: "big.md", Operation: "create", Content: strings.Repeat("x", 2<<20)}}},
		"no message":       {Message: " ", Changes: []FileChange{{Path: "a.md", Operation: "create", Content: "x"}}},
		"short base":       {BaseCommit: "abc", Changes: []FileChange{{Path: "a.md", Operation: "create", Content: "x"}}},
	}
	for name, req := range cases {
		req.WorkspaceID, req.IdeaID = ws, c.IdeaID
		if req.BaseCommit == "" {
			req.BaseCommit = base
		}
		if req.Message == "" {
			req.Message = "test"
		}
		_, err := e.svc.ApplyChangeset(ctx, p, req)
		if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrLimitExceeded) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	// Browser sessions never write content (docs/en/architecture.md, AC-10).
	if _, err := e.svc.ApplyChangeset(ctx, Session(u.ID), ChangesetRequest{WorkspaceID: ws, IdeaID: c.IdeaID, BaseCommit: base,
		Message: "web", Changes: []FileChange{{Path: "a.md", Operation: "create", Content: "x"}}}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("session write: %v", err)
	}
	// Read-only grant (AC-08).
	ro := mcp(u.ID, ws)
	ro.Grant.Scopes = []string{ScopeIdeasRead, ScopeDocumentsRead}
	if _, err := e.svc.ApplyChangeset(ctx, ro, ChangesetRequest{WorkspaceID: ws, IdeaID: c.IdeaID, BaseCommit: base,
		Message: "ro", Changes: []FileChange{{Path: "a.md", Operation: "create", Content: "x"}}}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only grant wrote: %v", err)
	}
	if _, err := e.svc.History(ctx, ro, ws, c.IdeaID, "", 0); !errors.Is(err, ErrForbidden) {
		t.Fatal("history without history:read")
	}
	if head, _ := e.repos.Head(ws, c.IdeaID); head != base {
		t.Fatal("a rejected write moved the head")
	}
}

// AC-05: same idempotency key → no second commit, also after a restart;
// same key with a different payload is rejected.
func TestIdempotency(t *testing.T) {
	e := newEnv(t)
	u, ws := e.user("alex@example.org")
	p := mcp(u.ID, ws)
	c := e.create(p, ws, "Idea")
	req := ChangesetRequest{WorkspaceID: ws, IdeaID: c.IdeaID, BaseCommit: c.Commit, IdempotencyKey: "key-1", Message: "add",
		Changes: []FileChange{{Path: "a.md", Operation: "create", Content: "# A\n"}}}
	first, err := e.svc.ApplyChangeset(ctx, p, req)
	if err != nil {
		t.Fatal(err)
	}
	e.open() // restart
	again, err := e.svc.ApplyChangeset(ctx, p, req)
	if err != nil || !again.Replayed || again.Commit != first.Commit {
		t.Fatalf("replay: %+v %v", again, err)
	}
	if log, _ := e.repos.Log(ws, c.IdeaID, "", 0); len(log) != 2 {
		t.Fatalf("replay created a commit: %d commits", len(log))
	}
	req.Message = "different"
	if _, err := e.svc.ApplyChangeset(ctx, p, req); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("different payload: %v", err)
	}
	// Idempotent creation.
	cr := CreateIdeaRequest{WorkspaceID: ws, Title: "Once", IdempotencyKey: "create-1"}
	a, err := e.svc.CreateIdea(ctx, p, cr)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.svc.CreateIdea(ctx, p, cr)
	if err != nil || b.IdeaID != a.IdeaID || !b.Replayed {
		t.Fatalf("create replay: %+v %v", b, err)
	}
	// A failed attempt (conflict) does not block the key.
	stale := ChangesetRequest{WorkspaceID: ws, IdeaID: c.IdeaID, BaseCommit: c.Commit, IdempotencyKey: "key-2", Message: "x",
		Changes: []FileChange{{Path: "b.md", Operation: "create", Content: "b"}}}
	if _, err := e.svc.ApplyChangeset(ctx, p, stale); err == nil {
		t.Fatal("stale base accepted")
	}
	stale.BaseCommit = first.Commit
	if _, err := e.svc.ApplyChangeset(ctx, p, stale); err != nil {
		t.Fatalf("retry after conflict: %v", err)
	}
}

// AC-06: crash after the Git commit but before SQL: nothing is lost, the
// operation is recognized by its trailer and the index is rebuilt.
func TestCrashRecovery(t *testing.T) {
	e := newEnv(t)
	u, ws := e.user("alex@example.org")
	p := mcp(u.ID, ws)
	c := e.create(p, ws, "Idea")
	opID := domain.NewID()
	if _, err := e.svc.st.BeginOperation(ctx, &store.Operation{ID: opID, WorkspaceID: ws, IdeaID: c.IdeaID, ActorUserID: u.ID,
		ClientID: "test-client", Kind: "changeset_apply", IdempotencyKey: "k", PayloadHash: "h", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r, err := e.repos.Commit(ws, c.IdeaID, gitrepo.CommitRequest{Base: c.Commit, Message: "interrupted", Author: gitrepo.Signature{Name: "x", Email: "x@y.z", When: time.Now()},
		Trailers: []gitrepo.Trailer{{Key: "Operation-Id", Value: opID}},
		Changes:  []gitrepo.Change{{Path: "zugriff.md", Op: gitrepo.OpCreate, Content: []byte("# Zugriffsverwaltung\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	// A second operation that never reached Git, and an idea whose creation
	// was interrupted before the repository existed.
	lost := domain.NewID()
	e.svc.st.BeginOperation(ctx, &store.Operation{ID: lost, WorkspaceID: ws, IdeaID: c.IdeaID, ActorUserID: u.ID, Kind: "changeset_apply", PayloadHash: "h2", CreatedAt: time.Now()})
	ghost := domain.NewID()
	e.svc.st.ReserveIdea(ctx, e.db.W, &store.IdeaRecord{ID: ghost, WorkspaceID: ws, CreatedBy: u.ID, CreatedAt: time.Now()})

	e.open() // crash and restart
	rep, err := e.svc.Recover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.OperationsCommitted != 1 || rep.OperationsFailed != 1 || rep.IdeasRemoved != 1 || rep.Reindexed != 1 {
		t.Fatalf("recovery report: %+v", rep)
	}
	if list, _ := e.svc.ListIdeas(ctx, p, ws, ListQuery{Text: "zugriff"}); list.Total != 1 {
		t.Fatal("index not rebuilt after crash")
	}
	if idx, _ := e.svc.st.IndexedCommit(ctx, c.IdeaID); idx != r.Commit {
		t.Fatalf("indexed %s, head %s", idx, r.Commit)
	}
}

// AC-18, AC-20, AC-26: tenants are invisible to each other.
func TestTenantIsolation(t *testing.T) {
	e := newEnv(t)
	a, wsA := e.user("a@example.org")
	b, wsB := e.user("b@example.org")
	ideaA := e.create(mcp(a.ID, wsA), wsA, "Same Title")
	e.create(mcp(b.ID, wsB), wsB, "Same Title")

	if l, _ := e.svc.ListIdeas(ctx, mcp(b.ID, wsB), wsB, ListQuery{Text: "same"}); l.Total != 1 {
		t.Fatalf("B sees %d ideas", l.Total)
	}
	for name, err := range map[string]error{
		"list":     second(e.svc.ListIdeas(ctx, mcp(b.ID, wsB), wsA, ListQuery{})),
		"get":      second(e.svc.Idea(ctx, mcp(b.ID, wsB), wsA, ideaA.IdeaID)),
		"get-own":  second(e.svc.Idea(ctx, mcp(b.ID, wsB), wsB, ideaA.IdeaID)),
		"document": second(e.svc.Document(ctx, mcp(b.ID, wsB), wsA, ideaA.IdeaID, "README.md", "")),
		"history":  second(e.svc.History(ctx, mcp(b.ID, wsA), wsA, ideaA.IdeaID, "", 0)),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want NOT_FOUND", name, err)
		}
	}
	// A grant for workspace A does not reach B, even with membership (AC-20).
	team, _ := e.svc.CreateTeamWorkspace(ctx, Session(a.ID), "Team")
	if _, err := e.svc.ListIdeas(ctx, mcp(a.ID, wsA), team.ID, ListQuery{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("grant extended to a new workspace: %v", err)
	}
	if ws, _ := e.svc.Workspaces(ctx, mcp(a.ID, wsA)); len(ws) != 1 {
		t.Fatalf("workspace_list shows %d workspaces", len(ws))
	}
	// Instance admins have no content access without membership (AC-26).
	admin, _ := e.svc.CreateAccount(ctx, NewAccount{Email: "root@example.org", Name: "Root", Password: "correct horse battery", Admin: true})
	if _, err := e.svc.Idea(ctx, Session(admin.ID), wsA, ideaA.IdeaID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("instance admin read foreign content: %v", err)
	}
}

func second[T any](_ T, err error) error { return err }

// AC-19, AC-36: viewers stay read-only, restricted ideas need a permission
// that never extends the role.
func TestRolesAndRestrictedIdeas(t *testing.T) {
	e := newEnv(t)
	owner, _ := e.user("owner@example.org")
	member, _ := e.user("member@example.org")
	viewer, _ := e.user("viewer@example.org")
	team, _ := e.svc.CreateTeamWorkspace(ctx, Session(owner.ID), "Team")
	e.svc.AddMember(ctx, Session(owner.ID), team.ID, "member@example.org", "member")
	e.svc.AddMember(ctx, Session(owner.ID), team.ID, "viewer@example.org", "viewer")
	open := e.create(mcp(owner.ID, team.ID), team.ID, "Open idea")
	secret := e.create(mcp(owner.ID, team.ID), team.ID, "Secret idea")
	if err := e.svc.SetIdeaRestriction(ctx, Session(owner.ID), team.ID, secret.IdeaID, true,
		map[string]string{viewer.ID: "writer"}); err != nil {
		t.Fatal(err)
	}
	write := func(p Principal, id, base string) error {
		_, err := e.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: team.ID, IdeaID: id, BaseCommit: base, Message: "w",
			Changes: []FileChange{{Path: domain.NewID()[:8] + ".md", Operation: "create", Content: "x"}}})
		return err
	}
	if err := write(mcp(member.ID, team.ID), open.IdeaID, open.Commit); err != nil {
		t.Fatalf("member write: %v", err)
	}
	if err := write(mcp(viewer.ID, team.ID), secret.IdeaID, secret.Commit); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer with writer permission wrote: %v", err)
	}
	if _, err := e.svc.Idea(ctx, mcp(member.ID, team.ID), team.ID, secret.IdeaID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("member saw restricted idea: %v", err)
	}
	if l, _ := e.svc.ListIdeas(ctx, mcp(member.ID, team.ID), team.ID, ListQuery{Text: "secret"}); l.Total != 0 {
		t.Fatal("restricted idea found by search")
	}
	if _, err := e.svc.Idea(ctx, mcp(viewer.ID, team.ID), team.ID, secret.IdeaID); err != nil {
		t.Fatalf("viewer with permission cannot read: %v", err)
	}
	if _, err := e.svc.CreateIdea(ctx, mcp(viewer.ID, team.ID), CreateIdeaRequest{WorkspaceID: team.ID, Title: "x"}); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer created an idea")
	}
	// Removing the member ends access immediately (AC-21).
	if err := e.svc.RemoveMember(ctx, Session(owner.ID), team.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Idea(ctx, mcp(member.ID, team.ID), team.ID, open.IdeaID); !errors.Is(err, ErrNotFound) {
		t.Fatal("removed member still reads")
	}
	admin, _ := e.svc.CreateAccount(ctx, NewAccount{Email: "root@example.org", Name: "Root", Password: "correct horse battery", Admin: true})
	if err := e.svc.LockAccount(ctx, admin.ID, viewer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Idea(ctx, mcp(viewer.ID, team.ID), team.ID, secret.IdeaID); !errors.Is(err, ErrNotFound) {
		t.Fatal("locked account still reads")
	}
}

// AC-22: parallel creations respect the idea quota.
func TestIdeaQuotaUnderParallelLoad(t *testing.T) {
	e := newEnv(t)
	e.svc.opt.DefaultMaxIdeas = 3
	u, ws := e.user("alex@example.org")
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, limited := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := e.svc.CreateIdea(ctx, mcp(u.ID, ws), CreateIdeaRequest{WorkspaceID: ws, Title: "Idea"})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrLimitExceeded):
				limited++
			default:
				t.Errorf("unexpected: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok != 3 || limited != 7 {
		t.Fatalf("ok=%d limited=%d", ok, limited)
	}
}

// AC-13, AC-25: reindexing keeps authorization; unknown repositories are
// quarantined and never imported.
func TestReindexAndQuarantine(t *testing.T) {
	e := newEnv(t)
	u, ws := e.user("alex@example.org")
	c := e.create(mcp(u.ID, ws), ws, "Idea")
	unknown := filepath.Join(e.dir, "workspaces", ws, "repositories", domain.NewID()+".git")
	if err := os.MkdirAll(unknown, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`DELETE FROM ideas_index`); err != nil {
		t.Fatal(err)
	}
	rep, err := e.svc.Recover(ctx)
	if err != nil || rep.Quarantined != 1 || rep.Reindexed != 1 {
		t.Fatalf("recover: %+v %v", rep, err)
	}
	if n, errs := e.svc.ReindexAll(ctx); n != 1 || errs != 0 {
		t.Fatalf("reindex: %d %d", n, errs)
	}
	rec, err := e.svc.st.Idea(ctx, e.db.R, ws, c.IdeaID)
	if err != nil || rec.WorkspaceID != ws {
		t.Fatal("registry changed by reindex")
	}
	if l, _ := e.svc.ListIdeas(ctx, mcp(u.ID, ws), ws, ListQuery{}); l.Total != 1 {
		t.Fatalf("quarantined repository became visible: %d ideas", l.Total)
	}
}
