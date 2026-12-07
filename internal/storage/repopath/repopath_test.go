package repopath

import (
	"errors"
	"testing"
)

func TestCleanAccepts(t *testing.T) {
	for in, want := range map[string]string{
		"README.md":                 "README.md",
		"idea.yaml":                 "idea.yaml",
		"decisions/0001-storage.md": "decisions/0001-storage.md",
		"docs/Ü-Übersicht.md":       "docs/Ü-Übersicht.md",
		"docs/Übersicht.md":        "docs/Übersicht.md", // NFD → NFC
		"a b/with space.md":         "a b/with space.md",
	} {
		got, err := Clean(in)
		if err != nil || got != want {
			t.Errorf("Clean(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestCleanRejects(t *testing.T) {
	for _, in := range []string{
		"", "/etc/passwd.md", "../x.md", "a/../b.md", "./a.md", "a//b.md", "a/",
		".git/config", ".GIT/HEAD.md", "x/.Git/a.md", ".gitmodules", ".hidden.md",
		"a\\b.md", "a\x00b.md", "a\nb.md", "script.sh", "image.png", "README.MD",
		"idea.yml", "con:.md", " lead.md", "trail.md ", "dir./a.md",
		"a/b/c/d/e/f/g/h/i.md", string([]byte{0xff, 0xfe}) + ".md",
	} {
		if got, err := Clean(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("Clean(%q) = %q, %v; want ErrInvalid", in, got, err)
		}
	}
}
