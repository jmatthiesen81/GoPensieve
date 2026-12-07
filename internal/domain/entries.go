package domain

import (
	"fmt"
	"path"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Kinds of repository files.
const (
	KindMetadata = "metadata"
	KindDocument = "document"
	KindDecision = "decision"
	KindQuestion = "question"
	KindProgress = "progress"
)

// KindOf classifies a repository path (docs/en/domain.md).
func KindOf(p string) string {
	switch {
	case p == MetadataFile:
		return KindMetadata
	case strings.HasPrefix(p, "decisions/"):
		return KindDecision
	case strings.HasPrefix(p, "questions/"):
		return KindQuestion
	case strings.HasPrefix(p, "progress/"):
		return KindProgress
	}
	return KindDocument
}

// Evidence of a progress report.
type Evidence struct {
	Type string `yaml:"type"` // claimed | verified
	Ref  string `yaml:"ref"`
	Note string `yaml:"note"`
}

// Entry is a structured document: decision, question or progress report.
type Entry struct {
	ID        string
	Kind      string
	Path      string
	Title     string
	Status    string
	Date      time.Time
	DecidedBy string
	Summary   string
	Evidence  []Evidence
}

type entryFront struct {
	ID         string     `yaml:"id"`
	Title      string     `yaml:"title"`
	Status     string     `yaml:"status"`
	Date       string     `yaml:"date"`
	RaisedAt   string     `yaml:"raised_at"`
	DecidedBy  any        `yaml:"decided_by"`
	Summary    string     `yaml:"summary"`
	Resolution string     `yaml:"resolution"`
	Evidence   []Evidence `yaml:"evidence"`
}

// SplitFrontmatter separates a leading YAML block from the Markdown body.
func SplitFrontmatter(src string) (front, body string) {
	src = strings.TrimPrefix(src, "\uFEFF")
	if !strings.HasPrefix(src, "---\n") {
		return "", src
	}
	rest := src[4:]
	if end := strings.Index(rest, "\n---\n"); end >= 0 {
		return rest[:end], rest[end+5:]
	}
	if strings.HasSuffix(rest, "\n---") {
		return rest[:len(rest)-4], ""
	}
	return "", src
}

// DocumentTitle returns the frontmatter title, the first level-1 heading or
// the file name.
func DocumentTitle(p, content string) string {
	front, body := SplitFrontmatter(content)
	if front != "" {
		var f entryFront
		if yaml.Unmarshal([]byte(front), &f) == nil && strings.TrimSpace(f.Title) != "" {
			return strings.TrimSpace(f.Title)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(line[2:])
		}
	}
	return path.Base(p)
}

// ParseEntry reads the frontmatter of a structured document. Documents with
// malformed frontmatter are returned with what could be read; strict schema
// validation happens when writing (phase 3).
func ParseEntry(p, content string) Entry {
	e := Entry{Kind: KindOf(p), Path: p}
	front, body := SplitFrontmatter(content)
	var f entryFront
	if front != "" {
		_ = yaml.Unmarshal([]byte(front), &f)
	}
	e.ID, e.Status, e.Summary, e.Evidence = f.ID, f.Status, f.Summary, f.Evidence
	e.Title = strings.TrimSpace(f.Title)
	if e.Title == "" {
		e.Title = DocumentTitle(p, content)
	}
	date := f.Date
	if date == "" {
		date = f.RaisedAt
	}
	if t, err := time.Parse("2006-01-02", date); err == nil {
		e.Date = t
	}
	switch v := f.DecidedBy.(type) {
	case string:
		e.DecidedBy = v
	case map[string]any:
		e.DecidedBy = fmt.Sprint(v["who"])
	}
	if e.Kind == KindQuestion && f.Resolution != "" {
		e.Summary = f.Resolution
	}
	if e.Summary == "" {
		e.Summary = FirstParagraph(body)
	}
	return e
}

// FirstParagraph returns the first non-heading paragraph as one line.
func FirstParagraph(body string) string {
	for _, block := range strings.Split(body, "\n\n") {
		block = strings.TrimSpace(block)
		if block != "" && !strings.HasPrefix(block, "#") && !strings.HasPrefix(block, "```") {
			s := strings.Join(strings.Fields(block), " ")
			if r := []rune(s); len(r) > 300 {
				s = string(r[:300]) + "…"
			}
			return s
		}
	}
	return ""
}

// Section returns the part of a Markdown document under the heading whose
// text matches name (case-insensitive), up to the next heading of the same
// or a higher level. It returns "" if no heading matches.
func Section(content, name string) string {
	want := strings.ToLower(strings.TrimSpace(strings.TrimLeft(name, "# ")))
	lines := strings.Split(content, "\n")
	start, level := -1, 0
	inCode := false
	for i, line := range lines {
		if strings.HasPrefix(line, "```") {
			inCode = !inCode
		}
		if inCode || !strings.HasPrefix(line, "#") {
			continue
		}
		l := len(line) - len(strings.TrimLeft(line, "#"))
		text := strings.ToLower(strings.TrimSpace(line[l:]))
		if start < 0 {
			if text == want {
				start, level = i, l
			}
			continue
		}
		if l <= level {
			return strings.Join(lines[start:i], "\n")
		}
	}
	if start < 0 {
		return ""
	}
	return strings.Join(lines[start:], "\n")
}
