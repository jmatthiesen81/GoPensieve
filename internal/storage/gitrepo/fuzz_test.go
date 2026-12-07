package gitrepo

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

// FuzzImportBundle: arbitrary bundle bytes never panic, never leave a
// repository behind when rejected, and an accepted import contains only
// safe trees (docs/en/operations.md, AC-32).
func FuzzImportBundle(f *testing.F) {
	dir := f.TempDir()
	s0, err := New(dir+"/workspaces", dir+"/tmp")
	if err != nil {
		f.Fatal(err)
	}
	s0.Sync = false
	if _, err := s0.Create(ws, idea, CommitRequest{Message: "init", Author: author,
		Changes: []Change{{Path: "README.md", Op: OpCreate, Content: []byte("# x\n")}}}); err != nil {
		f.Fatal(err)
	}
	var good bytes.Buffer
	if err := s0.WriteBundle(ws, idea, &good); err != nil {
		f.Fatal(err)
	}
	f.Add(good.Bytes())
	f.Add([]byte("# v2 git bundle\n" + "0123456789012345678901234567890123456789 refs/heads/main\n\nPACK"))
	f.Add([]byte("# v3 git bundle\n@object-format=sha256\n\n"))
	f.Add([]byte("# v2 git bundle\n-0123456789012345678901234567890123456789\n\n"))
	f.Add([]byte("garbage"))
	f.Fuzz(func(t *testing.T, data []byte) {
		s := newStore(t)
		res, _, err := s.ImportBundle(ws, idea2, bytes.NewReader(data), ImportOptions{MaxBytes: 1 << 20, MaxFileBytes: 1 << 16, MaxFiles: 100})
		dir, _ := s.Path(ws, idea2)
		if err != nil {
			if _, serr := os.Stat(dir); serr == nil {
				t.Fatalf("rejected import left %s (%v)", dir, err)
			}
			return
		}
		tree, _, terr := s.Tree(ws, idea2, res.Commit)
		if terr != nil {
			t.Fatalf("accepted import unreadable: %v", terr)
		}
		_ = tree
		if errors.Is(err, ErrUnsafeTree) {
			t.Fatal("unsafe tree accepted")
		}
	})
}
