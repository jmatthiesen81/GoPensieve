package domain

import (
	"reflect"
	"testing"
)

// FuzzParseIdea: arbitrary idea.yaml never panics; a valid one survives a
// marshal/parse round trip unchanged.
func FuzzParseIdea(f *testing.F) {
	f.Add("schema_version: 1\nid: 019a8b2c-0000-7000-8000-000000000001\ntitle: T\nslug: t\nsummary: s\nstatus: idea\ncreated_at: 2026-12-06T10:00:00Z\ntags: [a]\nrelations: []\n")
	f.Add("id: [\n")
	f.Add("&a [*a, *a, *a]")
	f.Add("title: !!binary aGVsbG8=\n")
	f.Fuzz(func(t *testing.T, src string) {
		m, err := ParseIdea([]byte(src))
		if err != nil {
			return
		}
		b, err := m.Marshal()
		if err != nil {
			t.Fatalf("marshal of a parsed idea: %v", err)
		}
		m2, err := ParseIdea(b)
		if err != nil {
			t.Fatalf("round trip parse: %v\n%s", err, b)
		}
		if !reflect.DeepEqual(m, m2) {
			t.Fatalf("round trip changed the idea:\n%+v\n%+v", m, m2)
		}
	})
}

// FuzzStructured: frontmatter splitting, entry parsing and schema
// validation of decisions, questions and progress reports never panic.
func FuzzStructured(f *testing.F) {
	f.Add("decisions/0001-x.md", "---\nschema_version: 1\nid: D-0001\ntitle: X\nstatus: proposed\ndate: 2026-12-06\ndecided_by: null\n---\n\nBody\n")
	f.Add("questions/0001-q.md", "---\n---\n")
	f.Add("progress/2026-12-06-x.md", "---\nevidence: [{type: verified}]\n---")
	f.Add("decisions/0002-y.md", "---\n: : :\n---\n")
	f.Fuzz(func(t *testing.T, p, content string) {
		front, body := SplitFrontmatter(content)
		if len(front)+len(body) > len(content)+16 {
			t.Fatalf("split grew the content")
		}
		_ = ParseEntry(p, content)
		_ = ValidateStructured(p, content)
		_ = DocumentTitle(p, content)
		_ = CheckDecisionChange(p, content, content)
	})
}
