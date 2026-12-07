package domain

import (
	"strings"
	"testing"
)

const proposed = "---\nschema_version: 1\nid: D-0003\ntitle: Use go-git\nstatus: proposed\ndate: 2026-12-06\ndecided_by: null\nsupersedes: null\n---\n\n## Context\nWhy.\n"

func TestValidateStructured(t *testing.T) {
	ok := map[string]string{
		"decisions/0003-use-go-git.md": proposed,
		"questions/0001-sso.md":        "---\nschema_version: 1\nid: Q-0001\ntitle: Which SSO?\nstatus: open\nraised_at: 2026-12-06\n---\n\nKeycloak or Entra?\n",
		"progress/2026-12-06-proto.md": "---\nschema_version: 1\nid: P-2026-12-06\ndate: 2026-12-06\nsummary: Prototype works\nevidence:\n  - type: verified\n    ref: https://ci.example/1\n---\n",
		"README.md":                    "anything goes",
	}
	for p, c := range ok {
		if err := ValidateStructured(p, c); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	bad := map[string]string{
		"decisions/0003-use-go-git.md": strings.Replace(proposed, "status: proposed", "status: accepted", 1),
		"decisions/0004-x.md":          proposed,
		"decisions/x.md":               proposed,
		"decisions/0003-a.md ":         proposed,
		"questions/0001-sso.md":        "---\nschema_version: 1\nid: Q-0001\ntitle: Which SSO?\nstatus: answered\nraised_at: 2026-12-06\n---\n\nbody\n",
		"progress/2026-12-06-proto.md": "---\nschema_version: 1\nid: P-2026-12-06\ndate: 2026-12-06\nsummary: works\nevidence: []\n---\n",
		"decisions/0005-unknown.md":    "---\nschema_version: 1\nid: D-0005\ntitle: x\nstatus: proposed\ndate: 2026-12-06\ndecided_by: null\nsupersedes: null\napproved: true\n---\nbody\n",
		"questions/0002-no-front.md":   "just text",
	}
	for p, c := range bad {
		if err := ValidateStructured(p, c); err == nil {
			t.Errorf("%s accepted", p)
		}
	}
}

func TestAcceptedDecisionsAreFinal(t *testing.T) {
	accepted := strings.Replace(proposed, "status: proposed\ndate: 2026-12-06\ndecided_by: null", "status: accepted\ndate: 2026-12-06\ndecided_by: Alex (chat 2026-12-06)", 1)
	p := "decisions/0003-use-go-git.md"
	if err := CheckDecisionChange(p, proposed, accepted); err != nil {
		t.Fatalf("accepting a proposal: %v", err)
	}
	if err := CheckDecisionChange(p, accepted, strings.Replace(accepted, "Why.", "Because.", 1)); err == nil {
		t.Fatal("accepted decision edited")
	}
	if err := CheckDecisionChange(p, accepted, ""); err == nil {
		t.Fatal("accepted decision deleted")
	}
	superseded := strings.Replace(accepted, "status: accepted", "status: superseded", 1)
	superseded = strings.Replace(superseded, "supersedes: null", "supersedes: null\nsuperseded_by: D-0007", 1)
	if err := CheckDecisionChange(p, accepted, superseded); err != nil {
		t.Fatalf("superseding: %v", err)
	}
	if NextNumber([]string{"decisions/0001-a.md", "decisions/0007-b.md", "questions/0009-c.md"}, "decisions") != 8 {
		t.Fatal("NextNumber")
	}
}
