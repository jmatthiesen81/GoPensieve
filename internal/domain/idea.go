// Package domain contains the business types and their validation rules,
// independent of HTTP, MCP and storage (docs/en/development.md).
package domain

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

// MetadataFile is the typed metadata document of every idea.
const MetadataFile = "idea.yaml"

// SchemaVersion of idea.yaml written by this version.
const SchemaVersion = 1

// Status of an idea (docs/en/domain.md).
type Status string

const (
	StatusIdea          Status = "idea"
	StatusConcept       Status = "concept"
	StatusReady         Status = "ready"
	StatusInDevelopment Status = "in_development"
	StatusImplemented   Status = "implemented"
	StatusOnHold        Status = "on_hold"
	StatusArchived      Status = "archived"
	StatusDiscarded     Status = "discarded"
)

// Statuses in display order.
var Statuses = []Status{StatusIdea, StatusConcept, StatusReady, StatusInDevelopment,
	StatusImplemented, StatusOnHold, StatusArchived, StatusDiscarded}

// Valid reports whether s is a known status.
func (s Status) Valid() bool { return slices.Contains(Statuses, s) }

// Active reports whether the idea appears in active overviews.
func (s Status) Active() bool { return s != StatusArchived && s != StatusDiscarded }

// RelationType of a link between ideas (docs/en/domain.md).
type RelationType string

// RelationTypes allowed in idea.yaml.
var RelationTypes = []RelationType{"related", "depends_on", "extends", "supersedes", "integrates_with"}

// Relation links to another idea in the same workspace.
type Relation struct {
	Type   RelationType `yaml:"type"`
	Target string       `yaml:"target"`
}

// Idea is the content of idea.yaml. Workspace assignment and permissions
// are never part of it (docs/en/storage.md): they live in the SQL registry.
type Idea struct {
	SchemaVersion int        `yaml:"schema_version"`
	ID            string     `yaml:"id"`
	Title         string     `yaml:"title"`
	Slug          string     `yaml:"slug"`
	Summary       string     `yaml:"summary"`
	Status        Status     `yaml:"status"`
	CreatedAt     time.Time  `yaml:"created_at"`
	Tags          []string   `yaml:"tags"`
	Relations     []Relation `yaml:"relations"`
	ImportedFrom  string     `yaml:"imported_from,omitempty"`
}

// ValidationError lists every problem found, so a client can fix all at once.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid input: " + strings.Join(e.Problems, "; ")
}

// ErrInvalid is matched by errors.Is for every ValidationError.
var ErrInvalid = errors.New("invalid input")

func (e *ValidationError) Is(target error) bool { return target == ErrInvalid }

type problems []string

func (p *problems) add(format string, args ...any) { *p = append(*p, fmt.Sprintf(format, args...)) }
func (p problems) err() error {
	if len(p) == 0 {
		return nil
	}
	return &ValidationError{Problems: p}
}

const (
	maxTitle   = 160
	maxSummary = 500
	maxTags    = 20
	maxTagLen  = 40
	maxRels    = 50
)

var tagRe = regexp.MustCompile(`^[\p{Ll}\p{N}][\p{Ll}\p{N}._-]*$`)

// NormalizeTag lower-cases a tag and replaces spaces by dashes.
func NormalizeTag(t string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(norm.NFC.String(t))), " ", "-")
}

// Validate checks all fields. It does not check that relation targets exist;
// that needs the registry and is done by the service.
func (m *Idea) Validate() error {
	var p problems
	if m.SchemaVersion != SchemaVersion {
		p.add("schema_version must be %d", SchemaVersion)
	}
	if _, err := uuid.Parse(m.ID); err != nil || strings.ToLower(m.ID) != m.ID {
		p.add("id must be a lower-case UUID")
	}
	title := strings.TrimSpace(m.Title)
	switch {
	case title == "":
		p.add("title is required")
	case len([]rune(title)) > maxTitle:
		p.add("title is longer than %d characters", maxTitle)
	case title != m.Title:
		p.add("title must not start or end with spaces")
	}
	if containsControl(m.Title) || containsControl(m.Summary) {
		p.add("title and summary must not contain control characters")
	}
	if len([]rune(m.Summary)) > maxSummary {
		p.add("summary is longer than %d characters", maxSummary)
	}
	if m.Slug == "" || m.Slug != Slugify(m.Slug) {
		p.add("slug must consist of lower-case letters, digits and dashes")
	}
	if !m.Status.Valid() {
		p.add("status %q is not one of %v", m.Status, Statuses)
	}
	if m.CreatedAt.IsZero() {
		p.add("created_at is required")
	}
	if len(m.Tags) > maxTags {
		p.add("at most %d tags are allowed", maxTags)
	}
	seen := map[string]bool{}
	for _, t := range m.Tags {
		if !tagRe.MatchString(t) || len(t) > maxTagLen {
			p.add("tag %q must be lower case, start with a letter or digit and be at most %d characters", t, maxTagLen)
		}
		if seen[t] {
			p.add("tag %q appears twice", t)
		}
		seen[t] = true
	}
	if len(m.Relations) > maxRels {
		p.add("at most %d relations are allowed", maxRels)
	}
	type relKey struct{ t, target string }
	rels := map[relKey]bool{}
	for _, r := range m.Relations {
		if !slices.Contains(RelationTypes, r.Type) {
			p.add("relation type %q is not one of %v", r.Type, RelationTypes)
		}
		if _, err := uuid.Parse(r.Target); err != nil {
			p.add("relation target %q is not a UUID", r.Target)
		}
		if r.Target == m.ID {
			p.add("an idea cannot be related to itself")
		}
		k := relKey{string(r.Type), r.Target}
		if rels[k] {
			p.add("relation %s → %s appears twice", r.Type, r.Target)
		}
		rels[k] = true
	}
	if m.ImportedFrom != "" {
		if _, err := uuid.Parse(m.ImportedFrom); err != nil {
			p.add("imported_from must be a UUID")
		}
	}
	return p.err()
}

func containsControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return true
		}
	}
	return false
}

// CheckImmutable rejects changes of fields that must never change.
func (m *Idea) CheckImmutable(old *Idea) error {
	var p problems
	if m.ID != old.ID {
		p.add("id cannot be changed")
	}
	if !m.CreatedAt.Equal(old.CreatedAt) {
		p.add("created_at cannot be changed")
	}
	if m.ImportedFrom != old.ImportedFrom {
		p.add("imported_from cannot be changed")
	}
	return p.err()
}

// ParseIdea decodes and validates idea.yaml. Unknown fields are rejected.
func ParseIdea(b []byte) (*Idea, error) {
	var m Idea
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return nil, &ValidationError{Problems: []string{"idea.yaml: " + err.Error()}}
	}
	if m.Tags == nil {
		m.Tags = []string{}
	}
	if m.Relations == nil {
		m.Relations = []Relation{}
	}
	return &m, m.Validate()
}

// Marshal encodes idea.yaml in a stable, readable form.
func (m *Idea) Marshal() ([]byte, error) {
	c := *m
	c.CreatedAt = c.CreatedAt.UTC().Truncate(time.Second)
	if c.Tags == nil {
		c.Tags = []string{}
	}
	if c.Relations == nil {
		c.Relations = []Relation{}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&c); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

// Slugify derives a URL slug from a title, transliterating German umlauts.
func Slugify(s string) string {
	s = strings.ToLower(norm.NFC.String(s))
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(s)
	s = norm.NFD.String(s)
	var b strings.Builder
	dash := false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue // drop combining accents: é → e
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	out := strings.TrimSuffix(b.String(), "-")
	if len(out) > 80 {
		out = strings.TrimSuffix(out[:80], "-")
	}
	if out == "" {
		out = "idea"
	}
	return out
}

// NewID returns a new time-ordered UUID (v7).
func NewID() string {
	return uuid.Must(uuid.NewV7()).String()
}

// ValidID reports whether s is a lower-case UUID.
func ValidID(s string) bool {
	u, err := uuid.Parse(s)
	return err == nil && u.String() == s
}
