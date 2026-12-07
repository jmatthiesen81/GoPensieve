package repopath

import (
	"path"
	"strings"
	"testing"
)

// FuzzClean checks the path rules of docs/en/storage.md for arbitrary input: an
// accepted path is relative, normalized, without .git or hidden segments,
// ends in .md or is idea.yaml, and cleaning is idempotent.
func FuzzClean(f *testing.F) {
	for _, s := range []string{"README.md", "notes/a.md", "../x.md", "/etc/passwd", ".git/config", "a/./b.md", "a//b.md",
		"idea.yaml", "x.MD", "ü/ß.md", "a\\b.md", "con:.md", strings.Repeat("a/", 40) + "x.md", "a\x00.md", ".hidden.md", "a /b.md"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) {
		c, err := Clean(p)
		if err != nil {
			return
		}
		if strings.HasPrefix(c, "/") || strings.Contains(c, "\\") || strings.ContainsRune(c, 0) {
			t.Fatalf("unsafe path accepted: %q → %q", p, c)
		}
		for _, seg := range strings.Split(c, "/") {
			if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
				t.Fatalf("bad segment in %q → %q", p, c)
			}
			if strings.EqualFold(seg, ".git") {
				t.Fatalf(".git accepted: %q", c)
			}
		}
		if path.Clean(c) != c {
			t.Fatalf("not normalized: %q", c)
		}
		if c != Metadata && path.Ext(c) != ".md" {
			t.Fatalf("extension: %q", c)
		}
		again, err := Clean(c)
		if err != nil || again != c {
			t.Fatalf("not idempotent: %q → %q → %q (%v)", p, c, again, err)
		}
	})
}
