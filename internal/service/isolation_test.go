package service

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"gopensieve/internal/domain"
)

// Tenant isolation and authorization on every access path (docs/en/security.md,
// 12; AC-08, AC-18, AC-19, AC-20, AC-26, AC-36). Web and MCP pass the
// authenticated principal to these services unchanged, so this matrix covers
// both adapters; the adapters are additionally tested end to end.

type world struct {
	e                      *env
	alice, bob, carol, vic string // users
	admin                  string // instance admin without memberships
	wsA, wsB, team         string
	a1, b1, t1, t2         *WriteResult // t2 is restricted
	secretA, secretT2      string       // unique words only in a1 / t2
}

func newWorld(t *testing.T) *world {
	e := newEnv(t)
	w := &world{e: e, secretA: "zebraquokka", secretT2: "narwhalsecret"}
	e.svc.opt.Export.MaxPerUser, e.svc.opt.Export.MaxTotal = 1000, 1000
	admin, err := e.svc.BootstrapAdmin(ctx, NewAccount{Email: "root@example.org", Name: "Root", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	w.admin = admin.ID
	var u = func(email string) (string, string) { x, ws := e.user(email); return x.ID, ws }
	w.alice, w.wsA = u("alice@example.org")
	w.bob, w.wsB = u("bob@example.org")
	w.carol, _ = u("carol@example.org")
	w.vic, _ = u("vic@example.org")
	team, err := e.svc.CreateTeamWorkspace(ctx, Session(w.alice), "Team")
	if err != nil {
		t.Fatal(err)
	}
	w.team = team.ID
	for _, m := range []struct{ email, role string }{{"carol@example.org", "member"}, {"vic@example.org", "viewer"}} {
		if err := e.svc.AddMember(ctx, Session(w.alice), w.team, m.email, m.role); err != nil {
			t.Fatal(err)
		}
	}
	pa := mcp(w.alice, w.wsA, w.team)
	w.a1 = e.create(pa, w.wsA, "Alice private")
	w.a1 = w.write(t, pa, w.wsA, w.a1, "notes.md", "# Notes\n\n"+w.secretA+"\n")
	w.b1 = e.create(mcp(w.bob, w.wsB), w.wsB, "Bob private")
	w.t1 = e.create(pa, w.team, "Team open")
	w.t2 = e.create(pa, w.team, "Team restricted")
	w.t2 = w.write(t, pa, w.team, w.t2, "secret.md", "# Secret\n\n"+w.secretT2+"\n")
	if err := e.svc.SetIdeaRestriction(ctx, Session(w.alice), w.team, w.t2.IdeaID, true, nil); err != nil {
		t.Fatal(err)
	}
	// t1 links to the restricted t2 (relations must not leak it).
	head, _ := e.repos.Head(w.team, w.t1.IdeaID)
	if _, err := e.svc.ApplyChangeset(ctx, pa, ChangesetRequest{WorkspaceID: w.team, IdeaID: w.t1.IdeaID, BaseCommit: head, Message: "Link",
		Meta: &MetaPatch{AddRelations: []domain.Relation{{Type: "related", Target: w.t2.IdeaID}}}}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) write(t *testing.T, p Principal, ws string, base *WriteResult, path, content string) *WriteResult {
	t.Helper()
	r, err := w.e.svc.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: base.IdeaID, BaseCommit: base.Commit,
		Message: "Write " + path, Changes: []FileChange{{Path: path, Operation: "create", Content: content}}})
	if err != nil {
		t.Fatal(err)
	}
	r.IdeaID = base.IdeaID
	return r
}

// readOps are all read paths for one idea; each returns the error and the
// serialized result (to look for leaked secrets).
func (w *world) readOps(p Principal, ws, idea, commit string) map[string]func() (any, error) {
	s := w.e.svc
	ops := map[string]func() (any, error){
		"idea_get":      func() (any, error) { return s.Idea(ctx, p, ws, idea) },
		"document_read": func() (any, error) { return s.Document(ctx, p, ws, idea, "README.md", "") },
		"document_at":   func() (any, error) { return s.Document(ctx, p, ws, idea, "README.md", commit) },
		"history_list":  func() (any, error) { return s.History(ctx, p, ws, idea, "", 0) },
		"changeset":     func() (any, error) { c, d, err := s.Changeset(ctx, p, ws, idea, commit); return []any{c, d}, err },
		"diff_get":      func() (any, error) { return s.DiffCommits(ctx, p, ws, idea, "", commit) },
		"entries":       func() (any, error) { return s.Entries(ctx, p, ws, idea, "decisions") },
		"context_get": func() (any, error) {
			return s.Context(ctx, p, ContextRequest{WorkspaceID: ws, IdeaID: idea, Depth: "full"})
		},
	}
	if p.Grant == nil {
		// Export is a web function: it runs with the browser session.
		ops["export_bundle"] = func() (any, error) { return s.RequestExport(ctx, p.UserID, "idea_bundle", ws, idea) }
		ops["export_zip"] = func() (any, error) { return s.RequestExport(ctx, p.UserID, "idea_zip", ws, idea) }
	}
	return ops
}

// writeOps are all write paths for one idea.
func (w *world) writeOps(p Principal, ws, idea, head string) map[string]func() (any, error) {
	s := w.e.svc
	return map[string]func() (any, error){
		"changeset_apply": func() (any, error) {
			return s.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: idea, BaseCommit: head, Message: "x",
				Changes: []FileChange{{Path: "x.md", Operation: "create", Content: "x"}}})
		},
		"idea_update": func() (any, error) {
			return s.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: ws, IdeaID: idea, BaseCommit: head, Message: "x",
				Meta: &MetaPatch{Title: ptr("Hijacked")}})
		},
		"entry_record": func() (any, error) {
			return s.RecordEntry(ctx, p, EntryRequest{WorkspaceID: ws, IdeaID: idea, BaseCommit: head, Type: "question", Title: "Q?", Body: "Why?"})
		},
		"revision_restore": func() (any, error) {
			return s.Restore(ctx, p, RestoreRequest{WorkspaceID: ws, IdeaID: idea, BaseCommit: head, Commit: head})
		},
	}
}

func leaks(v any, secrets ...string) string {
	b, _ := json.Marshal(v)
	for _, s := range secrets {
		if strings.Contains(string(b), s) {
			return s
		}
	}
	return ""
}

// expect runs ops and requires the given error for every one.
func expect(t *testing.T, who string, ops map[string]func() (any, error), want error, secrets ...string) {
	t.Helper()
	for name, op := range ops {
		v, err := op()
		switch {
		case want == nil && err != nil:
			t.Errorf("%s %s: unexpected error %v", who, name, err)
		case want != nil && !errors.Is(err, want):
			t.Errorf("%s %s: got %v, want %v", who, name, err, want)
		}
		if want != nil {
			if s := leaks(v, secrets...); s != "" {
				t.Errorf("%s %s: result leaks %q", who, name, s)
			}
		}
	}
}

func TestIsolationMatrix(t *testing.T) {
	w := newWorld(t)
	s := w.e.svc
	headA, _ := w.e.repos.Head(w.wsA, w.a1.IdeaID)
	headT1, _ := w.e.repos.Head(w.team, w.t1.IdeaID)
	headT2, _ := w.e.repos.Head(w.team, w.t2.IdeaID)
	all := []string{w.secretA, w.secretT2}

	// 1. Another tenant (browser session and MCP grant) sees nothing of A.
	for name, p := range map[string]Principal{"bob-web": Session(w.bob), "bob-mcp": mcp(w.bob, w.wsB, w.wsA)} {
		expect(t, name, w.readOps(p, w.wsA, w.a1.IdeaID, headA), ErrNotFound, all...)
	}
	expect(t, "bob-mcp", w.writeOps(mcp(w.bob, w.wsB, w.wsA), w.wsA, w.a1.IdeaID, headA), ErrNotFound, all...)
	// Browser sessions never write content (docs/en/architecture.md); the answer does not
	// depend on whether the idea exists.
	expect(t, "bob-web", w.writeOps(Session(w.bob), w.wsA, w.a1.IdeaID, headA), ErrForbidden, all...)
	expect(t, "alice-web", w.writeOps(Session(w.alice), w.wsA, w.a1.IdeaID, headA), ErrForbidden, all...)
	// Access management answers the same for missing and foreign ideas.
	for name, p := range map[string]Principal{"bob": Session(w.bob), "carol": Session(w.carol), "alice-mcp": mcp(w.alice, w.wsA, w.team)} {
		for _, idea := range []string{w.a1.IdeaID, w.t2.IdeaID, domain.NewID()} {
			for _, ws := range []string{w.wsA, w.team} {
				if v, err := s.IdeaAccessInfo(ctx, p, ws, idea); err == nil {
					t.Errorf("%s access info of %s: %+v", name, idea, v)
				}
			}
		}
	}
	// Even with a commit ID of A used against Bob's own idea.
	expect(t, "bob-own-idea-foreign-commit", map[string]func() (any, error){
		"document_at": func() (any, error) { return s.Document(ctx, Session(w.bob), w.wsB, w.b1.IdeaID, "notes.md", headA) },
		"changeset": func() (any, error) {
			c, d, err := s.Changeset(ctx, Session(w.bob), w.wsB, w.b1.IdeaID, headA)
			return []any{c, d}, err
		},
		"diff": func() (any, error) { return s.DiffCommits(ctx, Session(w.bob), w.wsB, w.b1.IdeaID, "", headA) },
	}, ErrNotFound, all...)

	// 2. The instance admin without membership gets no content (AC-26).
	expect(t, "admin", w.readOps(Session(w.admin), w.wsA, w.a1.IdeaID, headA), ErrNotFound, all...)
	expect(t, "admin", w.readOps(Session(w.admin), w.team, w.t1.IdeaID, headT1), ErrNotFound, all...)

	// 3. A grant for workspace A does not reach the team, although Alice
	// owns it (AC-20); new memberships do not extend old grants.
	pA := mcp(w.alice, w.wsA)
	expect(t, "alice-grant-A", w.readOps(pA, w.team, w.t1.IdeaID, headT1), ErrNotFound, all...)
	expect(t, "alice-grant-A", w.writeOps(pA, w.team, w.t1.IdeaID, headT1), ErrNotFound, all...)

	// 4. An idea ID is only valid in its own workspace.
	expect(t, "alice-wrong-ws", w.readOps(mcp(w.alice, w.wsA, w.team), w.wsA, w.t1.IdeaID, headT1), ErrNotFound, all...)

	// 5. Viewer: reads the open idea, every write is forbidden (AC-08, AC-19).
	pVic := mcp(w.vic, w.team)
	for name, op := range w.readOps(pVic, w.team, w.t1.IdeaID, headT1) {
		if name == "access_info" {
			continue // management view, owners and admins only
		}
		if _, err := op(); err != nil {
			t.Errorf("viewer %s on open idea: %v", name, err)
		}
	}
	expect(t, "viewer", w.writeOps(pVic, w.team, w.t1.IdeaID, headT1), ErrForbidden, all...)
	if _, err := s.CreateIdea(ctx, pVic, CreateIdeaRequest{WorkspaceID: w.team, Title: "x"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer create: %v", err)
	}
	// A writer ACL entry never lifts the viewer role (AC-19, AC-36).
	if err := s.SetIdeaRestriction(ctx, Session(w.alice), w.team, w.t2.IdeaID, true, map[string]string{w.vic: "writer"}); err != nil {
		t.Fatal(err)
	}
	expect(t, "viewer-with-writer-acl", w.writeOps(pVic, w.team, w.t2.IdeaID, headT2), ErrForbidden)
	if err := s.SetIdeaRestriction(ctx, Session(w.alice), w.team, w.t2.IdeaID, true, map[string]string{w.vic: ""}); err != nil {
		t.Fatal(err)
	}
	// The viewer cannot change permissions or members either.
	if err := s.SetIdeaRestriction(ctx, Session(w.vic), w.team, w.t2.IdeaID, false, nil); err == nil {
		t.Error("viewer lifted a restriction")
	}
	if err := s.SetRole(ctx, Session(w.vic), w.team, w.vic, "owner"); err == nil {
		t.Error("viewer promoted itself")
	}

	// 6. Restricted idea: members and viewers without ACL see nothing (AC-36).
	for name, p := range map[string]Principal{"carol": mcp(w.carol, w.team), "vic": pVic} {
		expect(t, name+"-restricted", w.readOps(p, w.team, w.t2.IdeaID, headT2), ErrNotFound, w.secretT2)
		expect(t, name+"-restricted", w.writeOps(p, w.team, w.t2.IdeaID, headT2), ErrNotFound, w.secretT2)
	}

	// 7. Lists, search, dashboard, relations and context hide what is not
	// readable: no IDs, titles, snippets or counts (AC-18).
	pCarol := mcp(w.carol, w.team)
	views := map[string]func() (any, error){
		"search-secret": func() (any, error) { return s.ListIdeas(ctx, pCarol, w.team, ListQuery{Text: w.secretT2}) },
		"list-all":      func() (any, error) { return s.ListIdeas(ctx, pCarol, w.team, ListQuery{IncludeInactive: true}) },
		"dashboard":     func() (any, error) { return s.Dashboard(ctx, pCarol, w.team) },
		// idea.yaml of t1 is a readable document and may name the UUID of
		// t2 (UUIDs are no security boundary); the relation list must not.
		"idea-t1": func() (any, error) { d, err := s.Idea(ctx, pCarol, w.team, w.t1.IdeaID); return d.Relations, err },
		"context-t1": func() (any, error) {
			return s.Context(ctx, pCarol, ContextRequest{WorkspaceID: w.team, IdeaID: w.t1.IdeaID, Depth: "full"})
		},
		"stats": func() (any, error) { return s.WorkspaceStats(ctx, pCarol, w.team) },
	}
	for name, op := range views {
		v, err := op()
		if err != nil {
			t.Errorf("carol %s: %v", name, err)
			continue
		}
		b, _ := json.Marshal(v)
		for _, leak := range []string{w.secretT2, w.t2.IdeaID, "Team restricted"} {
			if strings.Contains(string(b), leak) {
				t.Errorf("carol %s leaks %q", name, leak)
			}
		}
	}
	if l, _ := s.ListIdeas(ctx, pCarol, w.team, ListQuery{IncludeInactive: true}); l.Total != 1 {
		t.Errorf("carol sees %d ideas, want 1", l.Total)
	}
	// Search across tenants: Bob finds nothing of Alice in his workspace
	// and cannot search hers.
	if l, err := s.ListIdeas(ctx, Session(w.bob), w.wsB, ListQuery{Text: w.secretA}); err != nil || l.Total != 0 {
		t.Errorf("bob search: %+v %v", l, err)
	}
	if _, err := s.ListIdeas(ctx, Session(w.bob), w.wsA, ListQuery{Text: w.secretA}); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob search in A: %v", err)
	}
	// Relations to foreign or unreadable ideas cannot be created.
	headB, _ := w.e.repos.Head(w.wsB, w.b1.IdeaID)
	for name, target := range map[string]string{"foreign": w.a1.IdeaID} {
		if _, err := s.ApplyChangeset(ctx, mcp(w.bob, w.wsB), ChangesetRequest{WorkspaceID: w.wsB, IdeaID: w.b1.IdeaID, BaseCommit: headB,
			Message: "x", Meta: &MetaPatch{AddRelations: []domain.Relation{{Type: "related", Target: target}}}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("relation to %s idea: %v", name, err)
		}
	}
	if _, err := s.ApplyChangeset(ctx, pCarol, ChangesetRequest{WorkspaceID: w.team, IdeaID: w.t1.IdeaID, BaseCommit: headT1,
		Message: "x", Meta: &MetaPatch{AddRelations: []domain.Relation{{Type: "extends", Target: w.t2.IdeaID}}}}); err == nil {
		t.Error("member linked to an unreadable restricted idea")
	}

	// 8. Workspace management, export and import.
	if _, err := s.Members(ctx, Session(w.bob), w.team); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob members of team: %v", err)
	}
	if _, err := s.RequestExport(ctx, w.carol, "workspace", w.team, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("member workspace export: %v", err)
	}
	if _, err := s.RequestExport(ctx, w.bob, "workspace", w.wsA, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign workspace export: %v", err)
	}
	if _, err := w.e.importFile(w.bob, w.wsA, makeZip(t, map[string]string{"README.md": "# X\n"}, ""), false); !errors.Is(err, ErrNotFound) {
		t.Errorf("import into foreign workspace: %v", err)
	}
	if err := s.DeleteWorkspace(ctx, w.carol, w.team, "correct horse battery", "", ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("member deleted the workspace: %v", err)
	}
	if err := s.DeleteWorkspace(ctx, w.bob, w.team, "correct horse battery", "", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger deleted the workspace: %v", err)
	}
	// The account export of Carol contains only what she may read.
	path := w.e.export(w.carol, "account", "", "")
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.Contains(f.Name, w.t2.IdeaID) || strings.Contains(f.Name, w.a1.IdeaID) {
			t.Errorf("account export contains %s", f.Name)
		}
		rc, _ := f.Open()
		b := make([]byte, f.UncompressedSize64)
		n, _ := readFull(rc, b)
		rc.Close()
		for _, leak := range []string{w.secretT2, w.secretA, "bob@example.org", "alice@example.org", "gpa_", "gpr_"} {
			if strings.Contains(string(b[:n]), leak) {
				t.Errorf("account export %s contains %q", f.Name, leak)
			}
		}
	}
	// Download of another user's export.
	jobs, _ := s.UserExports(ctx, w.carol)
	if _, _, err := s.ExportFile(ctx, w.bob, jobs[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign export download: %v", err)
	}
	_ = os.Remove(path)
}

func readFull(r interface{ Read([]byte) (int, error) }, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := r.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// AC-21: removing a member or locking an account stops every further
// access with an existing grant at once.
func TestRevocationStopsAccess(t *testing.T) {
	w := newWorld(t)
	s := w.e.svc
	pCarol := mcp(w.carol, w.team)
	head, _ := w.e.repos.Head(w.team, w.t1.IdeaID)
	if err := s.RemoveMember(ctx, Session(w.alice), w.team, w.carol); err != nil {
		t.Fatal(err)
	}
	expect(t, "removed-member", w.readOps(pCarol, w.team, w.t1.IdeaID, head), ErrNotFound)
	expect(t, "removed-member", w.writeOps(pCarol, w.team, w.t1.IdeaID, head), ErrNotFound)
	// Locked accounts stop as well.
	if err := s.LockAccount(ctx, w.admin, w.vic); err != nil {
		t.Fatal(err)
	}
	expect(t, "locked", w.readOps(mcp(w.vic, w.team), w.team, w.t1.IdeaID, head), ErrNotFound)
}

// Removing a member also removes concept permissions and the workspace
// from the member's grants; re-adding never restores them. A ready export
// cannot be downloaded after the access was removed.
func TestRemovedMemberLosesStaleRights(t *testing.T) {
	w := newWorld(t)
	s := w.e.svc
	if err := s.SetIdeaRestriction(ctx, Session(w.alice), w.team, w.t2.IdeaID, true, map[string]string{w.carol: "writer"}); err != nil {
		t.Fatal(err)
	}
	path := w.e.export(w.carol, "idea_bundle", w.team, w.t2.IdeaID)
	_ = path
	jobs, _ := s.UserExports(ctx, w.carol)
	if err := s.RemoveMember(ctx, Session(w.alice), w.team, w.carol); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ExportFile(ctx, w.carol, jobs[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("download after removal: %v", err)
	}
	if err := s.AddMember(ctx, Session(w.alice), w.team, "carol@example.org", "member"); err != nil {
		t.Fatal(err)
	}
	if perm, _ := s.st.IdeaPermission(ctx, w.e.db.R, w.t2.IdeaID, w.carol); perm != "" {
		t.Fatalf("old concept permission came back: %q", perm)
	}
	if _, err := s.Idea(ctx, Session(w.carol), w.team, w.t2.IdeaID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restricted idea readable after re-adding: %v", err)
	}
}
