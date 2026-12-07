package gitrepo

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gopensieve/internal/storage/repopath"
)

const (
	ws   = "019a8b2c-0000-7000-8000-0000000000b2"
	idea = "019a8b2c-0000-7000-8000-000000000001"
)

var author = Signature{Name: "Alex Morgan", Email: "u2@users.gopensieve.invalid", When: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	s, err := New(filepath.Join(dir, "workspaces"), filepath.Join(dir, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func create(t *testing.T, s *Store) Result {
	t.Helper()
	res, err := s.Create(ws, idea, CommitRequest{
		Message: "Create idea", Author: author,
		Trailers: []Trailer{{"Operation-Id", "op-1"}, {"Client-Id", "claude-code"}},
		Changes: []Change{
			{Path: "idea.yaml", Op: OpCreate, Content: []byte("schema_version: 1\ntitle: SSH Access Gateway\n")},
			{Path: "README.md", Op: OpCreate, Content: []byte("# SSH Access Gateway\n\nFirst line.\n")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func gitCLI(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// AC-01, AC-15: a readable standalone Git repository with an initial commit.
func TestCreateProducesStandardRepository(t *testing.T) {
	s := newStore(t)
	res := create(t, s)
	if res.Parent != "" || len(res.Commit) != 40 || len(res.Files) != 2 {
		t.Fatalf("unexpected result %+v", res)
	}
	dir, _ := s.Path(ws, idea)
	gitCLI(t, dir, "fsck", "--strict")
	log := gitCLI(t, dir, "log", "--format=%an|%s|%(trailers:key=Operation-Id,valueonly)", "main")
	if !strings.Contains(log, "Alex Morgan|Create idea|op-1") {
		t.Fatalf("unexpected git log: %q", log)
	}
	if head := strings.TrimSpace(gitCLI(t, dir, "symbolic-ref", "HEAD")); head != "refs/heads/main" {
		t.Fatalf("HEAD is %s", head)
	}
	if _, err := s.Create(ws, idea, CommitRequest{Message: "x", Changes: []Change{{Path: "a.md", Op: OpCreate}}}); !errors.Is(err, ErrExists) {
		t.Fatalf("second create: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(dir))), "tmp"))
	if len(entries) != 0 {
		t.Fatalf("temporary directory not cleaned up: %v", entries)
	}
}

// AC-03: two files change in exactly one commit; history and diff show both.
func TestMultiFileCommitHistoryAndDiff(t *testing.T) {
	s := newStore(t)
	first := create(t, s)
	res, err := s.Commit(ws, idea, CommitRequest{
		Base: first.Commit, Message: "Add architecture", Author: author,
		Changes: []Change{
			{Path: "README.md", Op: OpAppend, Content: []byte("Second line.\n")},
			{Path: "docs/architecture.md", Op: OpCreate, Content: []byte("# Architecture\n")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Parent != first.Commit || len(res.Files) != 2 || res.Insertions != 2 || res.Deletions != 0 {
		t.Fatalf("unexpected result %+v", res)
	}
	readme, at, err := s.ReadFile(ws, idea, "", "README.md")
	if err != nil || at != res.Commit || string(readme) != "# SSH Access Gateway\n\nFirst line.\nSecond line.\n" {
		t.Fatalf("ReadFile: %q %s %v", readme, at, err)
	}
	old, _, err := s.ReadFile(ws, idea, first.Commit, "README.md")
	if err != nil || bytes.Contains(old, []byte("Second")) {
		t.Fatalf("historical read: %q %v", old, err)
	}
	log, err := s.Log(ws, idea, "", 0)
	if err != nil || len(log) != 2 || log[0].Hash != res.Commit || log[1].Trailers["Operation-Id"] != "op-1" || log[1].Message != "Create idea" {
		t.Fatalf("Log: %+v %v", log, err)
	}
	if l, _ := s.Log(ws, idea, "docs/architecture.md", 0); len(l) != 1 {
		t.Fatalf("path log: %+v", l)
	}
	diff, err := s.Diff(ws, idea, "", res.Commit)
	if err != nil || len(diff) != 2 || diff[0].Path != "README.md" || diff[1].Change != "added" {
		t.Fatalf("Diff: %+v %v", diff, err)
	}
	tree, _, _ := s.Tree(ws, idea, "")
	if len(tree) != 3 {
		t.Fatalf("Tree: %+v", tree)
	}
}

// AC-04: concurrent writes with the same base produce at most one new head.
func TestConcurrentWritersSameBase(t *testing.T) {
	s := newStore(t)
	base := create(t, s).Commit
	const n = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, conflicts := 0, 0
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.Commit(ws, idea, CommitRequest{
				Base: base, Message: "parallel", Author: author,
				Changes: []Change{{Path: "README.md", Op: OpUpdate, Content: []byte(strings.Repeat("x", i+1) + "\n")}},
			})
			mu.Lock()
			defer mu.Unlock()
			var ce *ConflictError
			switch {
			case err == nil:
				ok++
			case errors.As(err, &ce):
				conflicts++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok != 1 || conflicts != n-1 {
		t.Fatalf("ok=%d conflicts=%d", ok, conflicts)
	}
	log, _ := s.Log(ws, idea, "", 0)
	if len(log) != 2 {
		t.Fatalf("history has %d commits, want 2", len(log))
	}
}

func TestConflictAndRejectedChangesLeaveHeadUntouched(t *testing.T) {
	s := newStore(t)
	base := create(t, s).Commit
	cases := map[string]CommitRequest{
		"stale base":     {Base: strings.Repeat("0", 40), Changes: []Change{{Path: "a.md", Op: OpCreate}}},
		"create exists":  {Base: base, Changes: []Change{{Path: "README.md", Op: OpCreate}}},
		"update missing": {Base: base, Changes: []Change{{Path: "nope.md", Op: OpUpdate}}},
		"delete missing": {Base: base, Changes: []Change{{Path: "nope.md", Op: OpDelete}}},
		"duplicate":      {Base: base, Changes: []Change{{Path: "a.md", Op: OpCreate}, {Path: "a.md", Op: OpCreate}}},
		"case collision": {Base: base, Changes: []Change{{Path: "readme.md", Op: OpCreate}}},
		"file vs dir":    {Base: base, Changes: []Change{{Path: "README.md/x.md", Op: OpCreate}}},
		"traversal":      {Base: base, Changes: []Change{{Path: "../x.md", Op: OpCreate}}},
		"dot git":        {Base: base, Changes: []Change{{Path: ".git/hooks/pre-commit", Op: OpCreate}}},
		"empty":          {Base: base},
		"bad op":         {Base: base, Changes: []Change{{Path: "a.md", Op: "chmod"}}},
		"validate": {Base: base, Changes: []Change{{Path: "a.md", Op: OpCreate}},
			Validate: func(map[string][]byte) error { return errors.New("schema") }},
		"before publish": {Base: base, Changes: []Change{{Path: "a.md", Op: OpCreate}},
			BeforePublish: func() error { return errors.New("permission revoked") }},
	}
	for name, req := range cases {
		req.Message, req.Author = "test", author
		if _, err := s.Commit(ws, idea, req); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if head, _ := s.Head(ws, idea); head != base {
			t.Fatalf("%s: head moved to %s", name, head)
		}
	}
	var ce *ConflictError
	_, err := s.Commit(ws, idea, CommitRequest{Base: strings.Repeat("0", 40), Message: "x", Author: author, Changes: []Change{{Path: "a.md", Op: OpCreate}}})
	if !errors.As(err, &ce) || ce.Head != base {
		t.Fatalf("conflict must report current head: %v", err)
	}
	_, err = s.Commit(ws, idea, CommitRequest{Base: base, Message: "x", Author: author, Changes: []Change{{Path: "../x.md", Op: OpCreate}}})
	if !errors.Is(err, repopath.ErrInvalid) {
		t.Fatalf("invalid path error not typed: %v", err)
	}
}

func TestUnchangedTreeCreatesNoCommit(t *testing.T) {
	s := newStore(t)
	base := create(t, s).Commit
	res, err := s.Commit(ws, idea, CommitRequest{Base: base, Message: "noop", Author: author,
		Changes: []Change{{Path: "README.md", Op: OpUpdate, Content: []byte("# SSH Access Gateway\n\nFirst line.\n")}}})
	if err != nil || !res.Unchanged || res.Commit != base {
		t.Fatalf("got %+v %v", res, err)
	}
	if log, _ := s.Log(ws, idea, "", 0); len(log) != 1 {
		t.Fatal("empty commit created")
	}
}

func TestStaleLockFileIsRecovered(t *testing.T) {
	s := newStore(t)
	base := create(t, s).Commit
	dir, _ := s.Path(ws, idea)
	if err := os.WriteFile(filepath.Join(dir, "refs", "heads", "main.lock"), []byte("garbage"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit(ws, idea, CommitRequest{Base: base, Message: "after crash", Author: author,
		Changes: []Change{{Path: "a.md", Op: OpCreate, Content: []byte("a\n")}}}); err != nil {
		t.Fatalf("commit after stale lock: %v", err)
	}
}

func TestUnknownIDsAndCommits(t *testing.T) {
	s := newStore(t)
	create(t, s)
	if _, _, err := s.ReadFile(ws, "019a8b2c-0000-7000-8000-00000000ffff", "", "README.md"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown idea: %v", err)
	}
	if _, _, err := s.ReadFile(ws, idea, strings.Repeat("a", 40), "README.md"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown commit: %v", err)
	}
	if _, _, err := s.ReadFile(ws, idea, "", "../../etc/passwd"); !errors.Is(err, ErrNotFound) {
		t.Errorf("traversal: %v", err)
	}
	if _, err := s.Path("../x", idea); err == nil {
		t.Error("path with traversal in workspace id accepted")
	}
}
