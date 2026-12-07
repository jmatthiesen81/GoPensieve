package gitrepo

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const idea2 = "019a8b2c-0000-7000-8000-000000000002"

// A bundle written by GoPensieve is accepted by git and clones with history.
func TestBundleReadableByGit(t *testing.T) {
	s := newStore(t)
	base := create(t, s).Commit
	if _, err := s.Commit(ws, idea, CommitRequest{Base: base, Message: "Second", Author: author,
		Changes: []Change{{Path: "docs/a.md", Op: OpCreate, Content: []byte("# A\n")}}}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := s.WriteBundle(ws, idea, &buf); err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	bundle := filepath.Join(tmp, "idea.bundle")
	if err := os.WriteFile(bundle, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCLI(t, tmp, "clone", "-q", "-b", "main", bundle, "clone")
	gitCLI(t, filepath.Join(tmp, "clone"), "bundle", "verify", bundle)
	if n := strings.TrimSpace(gitCLI(t, filepath.Join(tmp, "clone"), "rev-list", "--count", "HEAD")); n != "2" {
		t.Fatalf("clone has %s commits", n)
	}
	b, err := os.ReadFile(filepath.Join(tmp, "clone", "docs", "a.md"))
	if err != nil || string(b) != "# A\n" {
		t.Fatalf("cloned file: %q %v", b, err)
	}
}

// Round trip: export from one idea and import as another, with follow-up commit.
func TestBundleRoundTripWithFollowUp(t *testing.T) {
	s := newStore(t)
	first := create(t, s)
	var buf bytes.Buffer
	if err := s.WriteBundle(ws, idea, &buf); err != nil {
		t.Fatal(err)
	}
	res, _, err := s.ImportBundle(ws, idea2, &buf, ImportOptions{MaxBytes: 10 << 20, Prepare: func(map[string][]byte) (*CommitRequest, error) {
		return &CommitRequest{
			Message: "Import", Author: author,
			Changes: []Change{{Path: "idea.yaml", Op: OpUpdate, Content: []byte("schema_version: 1\nimported_from: " + idea + "\n")}},
		}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Parent != first.Commit {
		t.Fatalf("follow-up parent %s, want %s", res.Parent, first.Commit)
	}
	log, _ := s.Log(ws, idea2, "", 0)
	if len(log) != 2 || log[1].Hash != first.Commit {
		t.Fatalf("imported history: %+v", log)
	}
}

// Bundles created by git itself import; unsafe histories are rejected
// without leaving a repository behind (AC-32).
func TestImportBundlesFromGit(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	run := func(args ...string) { gitCLI(t, src, args...) }
	if err := os.MkdirAll(src, 0o750); err != nil {
		t.Fatal(err)
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "a@b.c")
	run("config", "user.name", "Tester")
	write := func(p, c string) {
		full := filepath.Join(src, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o750)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Imported\n")
	run("add", ".")
	run("commit", "-q", "-m", "one")
	write("notes/b.md", "b\n")
	run("add", ".")
	run("commit", "-q", "-m", "two")
	good := filepath.Join(tmp, "good.bundle")
	run("bundle", "create", good, "main")

	s := newStore(t)
	f, _ := os.Open(good)
	defer f.Close()
	if _, _, err := s.ImportBundle(ws, idea, f, ImportOptions{MaxBytes: 10 << 20}); err != nil {
		t.Fatalf("import git bundle: %v", err)
	}
	if l, _ := s.Log(ws, idea, "", 0); len(l) != 2 {
		t.Fatalf("history: %+v", l)
	}

	// Symlink somewhere in the history.
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "evil.md")); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "symlink")
	run("rm", "-q", "evil.md")
	run("commit", "-q", "-m", "hide it again")
	bad := filepath.Join(tmp, "bad.bundle")
	run("bundle", "create", bad, "main")
	fb, _ := os.Open(bad)
	defer fb.Close()
	if _, _, err := s.ImportBundle(ws, idea2, fb, ImportOptions{MaxBytes: 10 << 20}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("symlink history accepted: %v", err)
	}
	if dir, _ := s.Path(ws, idea2); exists(dir) {
		t.Fatal("rejected import left a repository behind")
	}

	// On request, an invalid history is imported as one snapshot commit of
	// the newest (valid) revision.
	fs, _ := os.Open(bad)
	defer fs.Close()
	res, snap, err := s.ImportBundle(ws, idea2, fs, ImportOptions{MaxBytes: 10 << 20, Snapshot: true,
		SnapshotCommit: CommitRequest{Message: "Import snapshot", Author: author}})
	if err != nil || !snap || res.Parent != "" {
		t.Fatalf("snapshot import: %+v %v %v", res, snap, err)
	}
	if l, _ := s.Log(ws, idea2, "", 0); len(l) != 1 {
		t.Fatalf("snapshot history: %+v", l)
	}

	// A file above the limit in an old revision rejects the history.
	write("big.md", strings.Repeat("x", 4096)+"\n")
	run("add", ".")
	run("commit", "-q", "-m", "big")
	run("rm", "-q", "big.md")
	run("commit", "-q", "-m", "small again")
	big := filepath.Join(tmp, "big.bundle")
	run("bundle", "create", big, "main")
	fbig, _ := os.Open(big)
	defer fbig.Close()
	const idea3 = "019a8b2c-0000-7000-8000-0000000000f3"
	if _, _, err := s.ImportBundle(ws, idea3, fbig, ImportOptions{MaxBytes: 10 << 20, MaxFileBytes: 1024}); !errors.Is(err, ErrInvalidBundle) ||
		!strings.Contains(err.Error(), "big.md") {
		t.Fatalf("file limit in old revision ignored: %v", err)
	}
	if dir, _ := s.Path(ws, idea3); exists(dir) {
		t.Fatal("rejected import left a repository behind")
	}

	// Size limit.
	fg, _ := os.Open(good)
	defer fg.Close()
	if _, _, err := s.ImportBundle(ws, idea3, fg, ImportOptions{MaxBytes: 100}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("size limit ignored: %v", err)
	}
	// Not a bundle at all.
	if _, _, err := s.ImportBundle(ws, idea3, strings.NewReader("hello"), ImportOptions{MaxBytes: 1 << 20}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("garbage accepted: %v", err)
	}
}

// Objects in the pack that the imported history does not reach are
// dropped, so a crafted commit with an oversized blob is never readable.
func TestImportDropsUnreachableObjects(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	run := func(args ...string) string { return gitCLI(t, src, args...) }
	_ = os.MkdirAll(src, 0o750)
	run("init", "-q", "-b", "main")
	run("config", "user.email", "a@b.c")
	run("config", "user.name", "Tester")
	_ = os.WriteFile(filepath.Join(src, "README.md"), []byte("# ok\n"), 0o644)
	run("add", ".")
	run("commit", "-q", "-m", "ok")
	run("checkout", "-q", "-b", "evil")
	_ = os.WriteFile(filepath.Join(src, "README.md"), []byte(strings.Repeat("x", 64<<10)), 0o644)
	run("commit", "-q", "-am", "bomb")
	evil := strings.TrimSpace(run("rev-parse", "HEAD"))
	bundle := filepath.Join(tmp, "two.bundle")
	run("bundle", "create", bundle, "main", "evil")

	s := newStore(t)
	f, _ := os.Open(bundle)
	defer f.Close()
	if _, _, err := s.ImportBundle(ws, idea, f, ImportOptions{MaxBytes: 10 << 20, MaxFileBytes: 1024}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if _, _, err := s.ReadFile(ws, idea, evil, "README.md"); err == nil {
		t.Fatal("unreachable commit of the bundle is readable")
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }
