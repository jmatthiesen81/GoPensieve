package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func valid() *Idea {
	return &Idea{
		SchemaVersion: 1, ID: NewID(), Title: "SSH Access Gateway", Slug: "ssh-access-gateway",
		Summary: "Central SSH access", Status: StatusConcept, CreatedAt: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC),
		Tags: []string{"ssh", "security"},
	}
}

func TestRoundTrip(t *testing.T) {
	m := valid()
	m.Relations = []Relation{{Type: "depends_on", Target: NewID()}}
	b, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseIdea(b)
	if err != nil {
		t.Fatalf("parse %s: %v", b, err)
	}
	if got.Title != m.Title || !got.CreatedAt.Equal(m.CreatedAt) || len(got.Relations) != 1 {
		t.Fatalf("round trip lost data: %+v", got)
	}
}

func TestValidationCollectsAllProblems(t *testing.T) {
	m := valid()
	m.Title = ""
	m.Status = "done"
	m.Tags = []string{"Upper", "ok", "ok"}
	m.Relations = []Relation{{Type: "parent_of", Target: m.ID}}
	err := m.Validate()
	var ve *ValidationError
	if !errors.As(err, &ve) || !errors.Is(err, ErrInvalid) {
		t.Fatalf("got %v", err)
	}
	for _, want := range []string{"title", "status", "Upper", "twice", "relation type", "itself"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing problem %q in %v", want, err)
		}
	}
}

func TestUnknownFieldsRejected(t *testing.T) {
	b, _ := valid().Marshal()
	b = append(b, []byte("workspace_id: 019a8b2c-0000-7000-8000-000000000099\n")...)
	if _, err := ParseIdea(b); err == nil || !strings.Contains(err.Error(), "workspace_id") {
		t.Fatalf("workspace_id in idea.yaml must be rejected: %v", err)
	}
}

func TestImmutableFields(t *testing.T) {
	old := valid()
	m := *old
	m.ID = NewID()
	m.CreatedAt = m.CreatedAt.Add(time.Hour)
	if err := m.CheckImmutable(old); err == nil || !strings.Contains(err.Error(), "id") || !strings.Contains(err.Error(), "created_at") {
		t.Fatalf("immutable fields: %v", err)
	}
}

func TestSlugifyAndFold(t *testing.T) {
	for in, want := range map[string]string{
		"SSH Access Gateway":                  "ssh-access-gateway",
		"Gartenbewässerung mit Bodensensoren": "gartenbewaesserung-mit-bodensensoren",
		"Café  Größe!":                        "cafe-groesse",
		"   ":                                 "idea",
	} {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if Fold("Straße") != Fold("Strasse") || Fold("Zugänge") != Fold("ZUGAENGE") {
		t.Error("fold does not unify German spellings")
	}
}
