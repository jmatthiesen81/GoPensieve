package service

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gopensieve/internal/domain"
	"gopensieve/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (e *env) useClock() *clock {
	c := &clock{t: time.Now()}
	e.svc.now, e.svc.st.Now = c.now, c.now
	return c
}

func randomText(n int) string {
	b := make([]byte, n/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// AC-22: parallel changesets respect the storage quota of the workspace;
// a refused write publishes nothing; deleting stays possible over quota.
func TestStorageQuotaUnderParallelLoad(t *testing.T) {
	e := newEnv(t)
	u, ws := e.user("alex@example.org")
	p := mcp(u.ID, ws)
	idea := e.create(p, ws, "Big")
	e.svc.opt.DefaultMaxStorageBytes = e.svc.storageUsed(ctx, ws) + 300<<10
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, limited := 0, 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := e.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: idea.IdeaID, BaseCommit: idea.Commit,
				Message: "Add part", Changes: []FileChange{{Path: "part-" + string(rune('a'+i)) + ".md", Operation: "create", Content: randomText(100 << 10)}}})
			mu.Lock()
			defer mu.Unlock()
			var rc *RevisionConflict
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrLimitExceeded):
				limited++
			case errors.As(err, &rc):
				// lost the race for the base commit; not a quota decision
			default:
				t.Errorf("unexpected: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if limited == 0 {
		t.Fatalf("no write was refused (ok=%d)", ok)
	}
	// Sequential writes until the quota is reached.
	head, _ := e.repos.Head(ws, idea.IdeaID)
	for i := 0; i < 10; i++ {
		r, err := e.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: idea.IdeaID, BaseCommit: head,
			Message: "More", Changes: []FileChange{{Path: "more-" + string(rune('a'+i)) + ".md", Operation: "create", Content: randomText(100 << 10)}}})
		if errors.Is(err, ErrLimitExceeded) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		head = r.Commit
	}
	used := dirSize(filepath.Join(e.repos.Root(), ws))
	if used > e.svc.opt.DefaultMaxStorageBytes {
		t.Fatalf("storage %d exceeds the quota %d", used, e.svc.opt.DefaultMaxStorageBytes)
	}
	if got, _ := e.repos.Head(ws, idea.IdeaID); got != head {
		t.Fatal("a refused write moved the head")
	}
	// Over quota: reading works, deleting is allowed, adding is not.
	tree, _, _ := e.repos.Tree(ws, idea.IdeaID, "")
	var victim string
	for _, f := range tree {
		if strings.HasPrefix(f.Path, "part-") || strings.HasPrefix(f.Path, "more-") {
			victim = f.Path
		}
	}
	e.svc.opt.DefaultMaxStorageBytes = 1
	if _, err := e.svc.Idea(ctx, p, ws, idea.IdeaID); err != nil {
		t.Fatalf("read over quota: %v", err)
	}
	if _, err := e.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: idea.IdeaID, BaseCommit: head,
		Message: "Clean up", Changes: []FileChange{{Path: victim, Operation: "delete"}}}); err != nil {
		t.Fatalf("delete over quota: %v", err)
	}
	if _, err := e.svc.CreateIdea(ctx, p, CreateIdeaRequest{WorkspaceID: ws, Title: "More"}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("create over quota: %v", err)
	}
}

func TestWriteRateLimit(t *testing.T) {
	e := newEnv(t)
	e.svc.writes = newRateLimiter(2)
	u, ws := e.user("alex@example.org")
	e.create(mcp(u.ID, ws), ws, "One")
	e.create(mcp(u.ID, ws), ws, "Two")
	if _, err := e.svc.CreateIdea(ctx, mcp(u.ID, ws), CreateIdeaRequest{WorkspaceID: ws, Title: "Three"}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("third write within a minute: %v", err)
	}
	lim := newRateLimiter(60)
	now := time.Now()
	for i := 0; i < 60; i++ {
		if ok, _ := lim.allow("k", now); !ok {
			t.Fatalf("burst refused at %d", i)
		}
	}
	if ok, wait := lim.allow("k", now); ok || wait <= 0 {
		t.Fatal("limit not applied")
	}
	if ok, _ := lim.allow("k", now.Add(time.Second)); !ok {
		t.Fatal("token not refilled after one second")
	}
}

func TestInstanceUserLimit(t *testing.T) {
	e := newEnv(t)
	e.svc.opt.Quota.InstanceMaxUsers = 2
	e.user("a@example.org")
	e.user("b@example.org")
	if _, err := e.svc.CreateAccount(ctx, NewAccount{Email: "c@example.org", Name: "C", Password: "correct horse battery"}); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "maximum number of accounts") {
		t.Fatalf("third account: %v", err)
	}
}

// AC-23, AC-24: deleting an account transfers or deletes sole-owned teams,
// locks everything at once, purges after the grace period, keeps team
// content, and a restore of an older backup does not bring it back.
func TestAccountDeletionAndRestore(t *testing.T) {
	e := newEnv(t)
	c := e.useClock()
	e.svc.opt.DeletionGrace = time.Hour
	a, aws := e.user("alex@example.org")
	b, bws := e.user("bo@example.org")
	team, err := e.svc.CreateTeamWorkspace(ctx, Session(a.ID), "Team")
	if err != nil {
		t.Fatal(err)
	}
	solo, _ := e.svc.CreateTeamWorkspace(ctx, Session(a.ID), "Solo")
	if err := e.svc.AddMember(ctx, Session(a.ID), team.ID, "bo@example.org", "member"); err != nil {
		t.Fatal(err)
	}
	personal := e.create(mcp(a.ID, aws, team.ID), aws, "Private plan")
	shared := e.create(mcp(a.ID, aws, team.ID), team.ID, "Team plan")
	_ = bws

	// Backup before the deletion (database and repositories).
	backup := filepath.Join(t.TempDir(), "backup")
	if err := e.db.Backup(ctx, filepath.Join(t.TempDir(), "x.sqlite")); err != nil {
		t.Fatal(err)
	}
	copyDir(t, e.dir, backup, "deletion-journal.jsonl")

	plan, err := e.svc.AccountDeletionPlan(ctx, a.ID)
	if err != nil || len(plan.SoleTeams) != 2 || plan.PersonalIdeas != 1 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	if err := e.svc.DeleteAccount(ctx, a.ID, DeleteAccountRequest{Password: "wrong password!"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wrong password: %v", err)
	}
	if err := e.svc.DeleteAccount(ctx, a.ID, DeleteAccountRequest{Password: "correct horse battery"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing team decision: %v", err)
	}
	if err := e.svc.DeleteAccount(ctx, a.ID, DeleteAccountRequest{Password: "correct horse battery",
		Teams: map[string]string{team.ID: b.ID, solo.ID: "delete"}}); err != nil {
		t.Fatal(err)
	}
	// Locked at once: no access, no sign-in; the team has a new owner.
	if _, err := e.svc.Idea(ctx, Session(a.ID), aws, personal.IdeaID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("access after deletion request: %v", err)
	}
	if _, err := e.svc.Authenticate(ctx, "alex@example.org", "correct horse battery"); err == nil {
		t.Fatal("sign-in after deletion request")
	}
	if role, _ := e.svc.st.Role(ctx, e.db.R, team.ID, b.ID); role != "owner" {
		t.Fatalf("new owner role %q", role)
	}
	if n, _ := e.svc.RunDeletions(ctx); n != 0 {
		t.Fatal("purged before the grace period")
	}
	c.add(2 * time.Hour)
	if n, err := e.svc.RunDeletions(ctx); err != nil || n != 3 {
		t.Fatalf("purge: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(e.repos.Root(), aws)); !os.IsNotExist(err) {
		t.Fatal("personal repositories still exist")
	}
	if _, err := e.svc.st.WorkspaceByID(ctx, e.db.R, solo.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("deleted team workspace still exists")
	}
	gone, _ := e.svc.st.UserByID(ctx, e.db.R, a.ID)
	if gone.Email == "alex@example.org" || gone.Name != "" || gone.PasswordHash != "" || !e.svc.AuthorDeleted(ctx, a.ID) {
		t.Fatalf("not anonymized: %+v", gone)
	}
	if _, err := e.svc.Idea(ctx, Session(b.ID), team.ID, shared.IdeaID); err != nil {
		t.Fatalf("team content after deletion: %v", err)
	}
	// The address is free again.
	if _, err := e.svc.CreateAccount(ctx, NewAccount{Email: "alex@example.org", Name: "New Alex", Password: "correct horse battery"}); err != nil {
		t.Fatalf("re-register: %v", err)
	}

	// Restore the old backup (database and repositories), keep the journal.
	e.db.Close()
	e.db = nil
	for _, n := range []string{"database.sqlite", "database.sqlite-wal", "database.sqlite-shm", "workspaces"} {
		_ = os.RemoveAll(filepath.Join(e.dir, n))
	}
	copyDir(t, backup, e.dir, "deletion-journal.jsonl")
	e.open()
	e.useClock().t = c.now()
	if _, err := e.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Authenticate(ctx, "alex@example.org", "correct horse battery"); err == nil {
		t.Fatal("restored account can sign in")
	}
	if _, err := e.svc.Idea(ctx, Session(a.ID), aws, personal.IdeaID); !errors.Is(err, ErrNotFound) {
		t.Fatal("restored personal idea is readable")
	}
	if n, err := e.svc.RunDeletions(ctx); err != nil || n != 3 {
		t.Fatalf("purge after restore: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(e.repos.Root(), aws)); !os.IsNotExist(err) {
		t.Fatal("restored personal repositories not purged again")
	}
}

func copyDir(t *testing.T, src, dst string, skip ...string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		for _, s := range skip {
			if rel == s {
				return nil
			}
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceDeletion(t *testing.T) {
	e := newEnv(t)
	a, aws := e.user("alex@example.org")
	b, _ := e.user("bo@example.org")
	team, _ := e.svc.CreateTeamWorkspace(ctx, Session(a.ID), "Team")
	_ = e.svc.AddMember(ctx, Session(a.ID), team.ID, "bo@example.org", "admin")
	if err := e.svc.DeleteWorkspace(ctx, b.ID, team.ID, "correct horse battery", "", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin deleted the workspace: %v", err)
	}
	if err := e.svc.DeleteWorkspace(ctx, a.ID, aws, "correct horse battery", "", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("personal workspace deleted: %v", err)
	}
	if err := e.svc.DeleteWorkspace(ctx, a.ID, team.ID, "correct horse battery", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Workspace(ctx, Session(b.ID), team.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("member still sees the deleted workspace: %v", err)
	}
	recs, _ := ReadJournalFile(e.svc.opt.JournalPath)
	if len(recs) != 1 || recs[0].Entry.TargetID != team.ID {
		t.Fatalf("journal file: %+v", recs)
	}
}

// runExports processes the export queue synchronously.
func (e *env) runExports() {
	for {
		j, err := e.svc.st.ClaimExportJob(ctx)
		if err != nil {
			return
		}
		e.svc.runExport(ctx, j)
	}
}

func (e *env) export(userID, kind, ws, idea string) string {
	e.t.Helper()
	j, err := e.svc.RequestExport(ctx, userID, kind, ws, idea)
	if err != nil {
		e.t.Fatal(err)
	}
	e.runExports()
	path, name, err := e.svc.ExportFile(ctx, userID, j.ID)
	if err != nil {
		got, _ := e.svc.st.ExportJobByID(ctx, j.ID)
		e.t.Fatalf("export %s: %v (%+v)", kind, err, got)
	}
	if name == "" {
		e.t.Fatal("no download name")
	}
	return path
}

func (e *env) importFile(userID, ws, path string, snapshot bool) (*ImportResult, error) {
	f, err := os.Open(path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	return e.svc.Import(ctx, userID, ImportRequest{WorkspaceID: ws, FileName: filepath.Base(path), File: f, Size: st.Size(), Snapshot: snapshot})
}

// AC-15, AC-32: an exported idea imports into another instance with its
// complete history and a new UUID; a workspace archive keeps relations.
func TestExportImportRoundTrip(t *testing.T) {
	src := newEnv(t)
	u, ws := src.user("alex@example.org")
	p := mcp(u.ID, ws)
	first := src.create(p, ws, "Pensieve")
	if _, err := src.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: first.IdeaID, BaseCommit: first.Commit,
		Message: "Add notes", Changes: []FileChange{{Path: "notes.md", Operation: "create", Content: "# Notes\n"}}}); err != nil {
		t.Fatal(err)
	}
	other := src.create(p, ws, "Related")
	head, _ := src.repos.Head(ws, other.IdeaID)
	rel := domain.Relation{Type: "related", Target: first.IdeaID}
	if _, err := src.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: other.IdeaID, BaseCommit: head,
		Message: "Link", Meta: &MetaPatch{AddRelations: []domain.Relation{rel}}}); err != nil {
		t.Fatal(err)
	}

	bundle := src.export(u.ID, "idea_bundle", ws, first.IdeaID)
	if out, err := exec.Command("git", "bundle", "list-heads", bundle).CombinedOutput(); err != nil {
		t.Fatalf("git cannot read the export: %v %s", err, out)
	}
	zipPath := src.export(u.ID, "idea_zip", ws, first.IdeaID)
	archive := src.export(u.ID, "workspace", ws, "")
	account := src.export(u.ID, "account", "", "")
	if zr, err := zip.OpenReader(account); err != nil || zipEntry(&zr.Reader, "account.json") == nil {
		t.Fatalf("account export: %v", err)
	}

	dst := newEnv(t)
	v, vws := dst.user("vera@example.org")
	res, err := dst.importFile(v.ID, vws, bundle, false)
	if err != nil {
		t.Fatal(err)
	}
	imp := res.Ideas[0]
	if imp.IdeaID == first.IdeaID || imp.Title != "Pensieve" {
		t.Fatalf("imported: %+v", imp)
	}
	log, _ := dst.repos.Log(vws, imp.IdeaID, "", 0)
	if len(log) != 3 || !strings.HasPrefix(log[0].Message, "Import from") {
		t.Fatalf("imported history: %+v", log)
	}
	d, err := dst.svc.Idea(ctx, Session(v.ID), vws, imp.IdeaID)
	if err != nil || d.Summary.Title != "Pensieve" {
		t.Fatalf("read imported: %+v %v", d, err)
	}
	raw, _, _ := dst.repos.ReadFile(vws, imp.IdeaID, "", "idea.yaml")
	meta, _ := domain.ParseIdea(raw)
	if meta.ID != imp.IdeaID || meta.ImportedFrom != first.IdeaID {
		t.Fatalf("idea.yaml after import: %+v", meta)
	}
	// Search finds the imported idea.
	if l, err := dst.svc.ListIdeas(ctx, Session(v.ID), vws, ListQuery{Text: "notes"}); err != nil || len(l.Items) != 1 {
		t.Fatalf("search imported: %+v %v", l, err)
	}

	// ZIP of the current state: one commit.
	res, err = dst.importFile(v.ID, vws, zipPath, false)
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := dst.repos.Log(vws, res.Ideas[0].IdeaID, "", 0); len(l) != 1 {
		t.Fatalf("zip import history: %d commits", len(l))
	}

	// Workspace archive: both ideas, relation restored with the new IDs.
	team, _ := dst.svc.CreateTeamWorkspace(ctx, Session(v.ID), "Imported")
	res, err = dst.importFile(v.ID, team.ID, archive, false)
	if err != nil || len(res.Ideas) != 2 {
		t.Fatalf("archive import: %+v %v", res, err)
	}
	ids := map[string]string{}
	for _, x := range res.Ideas {
		ids[x.Title] = x.IdeaID
	}
	rd, err := dst.svc.Idea(ctx, Session(v.ID), team.ID, ids["Related"])
	if err != nil || len(rd.Relations) != 1 || rd.Relations[0].Target.IdeaID != ids["Pensieve"] {
		t.Fatalf("relations after archive import: %+v %v", rd, err)
	}
}

func makeZip(t *testing.T, files map[string]string, symlink string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(content))
	}
	if symlink != "" {
		h := &zip.FileHeader{Name: symlink}
		h.SetMode(os.ModeSymlink | 0o777)
		w, _ := zw.CreateHeader(h)
		_, _ = w.Write([]byte("/etc/passwd"))
	}
	_ = zw.Close()
	p := filepath.Join(t.TempDir(), "upload.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// AC-32: unsafe or oversized imports are rejected without leaving data.
func TestImportRejectsAndReports(t *testing.T) {
	e := newEnv(t)
	u, ws := e.user("alex@example.org")
	viewer, _ := e.user("viewer@example.org")
	team, _ := e.svc.CreateTeamWorkspace(ctx, Session(u.ID), "Team")
	_ = e.svc.AddMember(ctx, Session(u.ID), team.ID, "viewer@example.org", "viewer")

	good := makeZip(t, map[string]string{
		"plan/README.md":                     "# Garden plan\n\nVegetables.\n",
		"plan/notes/soil.md":                 "# Soil\n",
		"plan/photo.png":                     "PNG",
		"plan/decisions/0001-raised-beds.md": "# no frontmatter\n",
	}, "")
	if _, err := e.importFile(viewer.ID, team.ID, good, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer imported: %v", err)
	}
	res, err := e.importFile(u.ID, ws, good, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ideas[0].Title != "Garden plan" {
		t.Fatalf("title from README: %+v", res.Ideas[0])
	}
	joined := strings.Join(res.Warnings, "\n")
	if !strings.Contains(joined, "photo.png") || !strings.Contains(joined, "decisions/0001-raised-beds.md") {
		t.Fatalf("warnings: %v", res.Warnings)
	}
	tree, _, _ := e.repos.Tree(ws, res.Ideas[0].IdeaID, "")
	if len(tree) != 4 { // idea.yaml, README.md, notes/soil.md, the decision (unchanged)
		t.Fatalf("imported tree: %+v", tree)
	}

	countIdeas := func() int { n, _ := e.svc.st.CountIdeas(ctx, e.db.R, ws); return n }
	before := countIdeas()
	if _, err := e.importFile(u.ID, ws, makeZip(t, map[string]string{"README.md": "# X\n"}, "evil.md"), false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("symlink accepted: %v", err)
	}
	if _, err := e.importFile(u.ID, ws, makeZip(t, map[string]string{"README.md": strings.Repeat("x", 2<<20)}, ""), false); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("oversized file accepted: %v", err)
	}
	garbage := filepath.Join(t.TempDir(), "x.txt")
	_ = os.WriteFile(garbage, []byte("hello world"), 0o600)
	if _, err := e.importFile(u.ID, ws, garbage, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("garbage accepted: %v", err)
	}
	// Quota: the storage of the workspace is exhausted.
	e.svc.opt.DefaultMaxStorageBytes = 1
	if _, err := e.importFile(u.ID, ws, good, false); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("import over quota: %v", err)
	}
	if countIdeas() != before {
		t.Fatal("rejected imports left ideas behind")
	}
	entries, _ := os.ReadDir(filepath.Join(e.repos.Root(), ws, "repositories"))
	if len(entries) != before {
		t.Fatalf("rejected imports left %d repositories (want %d)", len(entries), before)
	}
}

func TestExportPermissionsAndLimits(t *testing.T) {
	e := newEnv(t)
	a, aws := e.user("alex@example.org")
	b, _ := e.user("bo@example.org")
	idea := e.create(mcp(a.ID, aws), aws, "Mine")
	if _, err := e.svc.RequestExport(ctx, b.ID, "idea_bundle", aws, idea.IdeaID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign idea export: %v", err)
	}
	team, _ := e.svc.CreateTeamWorkspace(ctx, Session(a.ID), "Team")
	_ = e.svc.AddMember(ctx, Session(a.ID), team.ID, "bo@example.org", "admin")
	if _, err := e.svc.RequestExport(ctx, b.ID, "workspace", team.ID, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("workspace export by an admin: %v", err)
	}
	path := e.export(a.ID, "idea_bundle", aws, idea.IdeaID)
	jobs, _ := e.svc.UserExports(ctx, a.ID)
	if _, _, err := e.svc.ExportFile(ctx, b.ID, jobs[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("another user can download the export")
	}
	e.svc.opt.Export.MaxPerUser = 1
	if _, err := e.svc.RequestExport(ctx, a.ID, "account", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RequestExport(ctx, a.ID, "account", "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second open export: %v", err)
	}
	e.runExports()
	// Expiry removes job and file.
	c := e.useClock()
	c.add(25 * time.Hour)
	if err := e.svc.CleanupExports(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("expired export file still exists")
	}
	if jobs, _ := e.svc.UserExports(ctx, a.ID); len(jobs) != 0 {
		t.Fatalf("expired jobs listed: %+v", jobs)
	}
}
