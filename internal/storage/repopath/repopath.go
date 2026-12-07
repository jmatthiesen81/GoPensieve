// Package repopath validates and normalizes file paths inside an idea
// repository (docs/en/storage.md). Every path that reaches Git, from MCP,
// import or the web, must pass Clean first.
package repopath

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Metadata is the only non-Markdown file allowed in a repository.
const Metadata = "idea.yaml"

const (
	maxPathBytes    = 255
	maxSegmentBytes = 100
	maxDepth        = 8
)

// ErrInvalid is wrapped by all validation errors.
var ErrInvalid = errors.New("invalid path")

func invalid(p, reason string) error {
	return fmt.Errorf("%w %q: %s", ErrInvalid, p, reason)
}

// Clean validates p and returns its canonical form (Unicode NFC, no leading
// or duplicate slashes). It rejects absolute paths, "..", ".git" segments in
// any case, NUL and control characters, backslashes, hidden files and every
// file type except Markdown and the metadata file.
func Clean(p string) (string, error) {
	if !utf8.ValidString(p) {
		return "", invalid(p, "not valid UTF-8")
	}
	if p == "" {
		return "", invalid(p, "empty")
	}
	if strings.HasPrefix(p, "/") {
		return "", invalid(p, "absolute path")
	}
	if strings.ContainsRune(p, '\\') {
		return "", invalid(p, "backslash")
	}
	for _, r := range p {
		if r == 0 || unicode.IsControl(r) || r == unicode.ReplacementChar {
			return "", invalid(p, "control character")
		}
	}
	p = norm.NFC.String(p)
	segs := strings.Split(p, "/")
	if len(segs) > maxDepth {
		return "", invalid(p, "too deeply nested")
	}
	for _, s := range segs {
		switch {
		case s == "":
			return "", invalid(p, "empty segment")
		case s == "." || s == "..":
			return "", invalid(p, "relative segment")
		case strings.EqualFold(s, ".git") || strings.HasPrefix(strings.ToLower(s), ".git"):
			return "", invalid(p, ".git is reserved")
		case strings.HasPrefix(s, "."):
			return "", invalid(p, "hidden files are not allowed")
		case strings.TrimSpace(s) != s || strings.HasSuffix(s, "."):
			return "", invalid(p, "leading/trailing spaces or dots")
		case len(s) > maxSegmentBytes:
			return "", invalid(p, "segment too long")
		case strings.ContainsAny(s, `:*?"<>|`):
			return "", invalid(p, "character not portable to all file systems")
		}
	}
	if len(p) > maxPathBytes {
		return "", invalid(p, "path too long")
	}
	if p != Metadata && strings.ToLower(path.Ext(p)) != ".md" {
		return "", invalid(p, "only Markdown files (.md) and idea.yaml are allowed")
	}
	if path.Ext(p) != ".md" && p != Metadata {
		return "", invalid(p, "use the lower-case extension .md")
	}
	return p, nil
}

// FoldKey returns the key used to detect paths that differ only in case or
// Unicode form, which would collide on case-insensitive file systems.
func FoldKey(p string) string {
	return strings.ToLower(norm.NFC.String(p))
}
