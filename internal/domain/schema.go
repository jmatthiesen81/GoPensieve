package domain

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Structured documents (docs/en/domain.md): YAML frontmatter with a strict schema
// and a Markdown body. The server validates them on every write.

// Decision statuses. Agents may only propose; accepted and rejected need
// decided_by (who confirmed it, when, where).
var (
	DecisionStatuses = []string{"proposed", "accepted", "rejected", "superseded"}
	QuestionStatuses = []string{"open", "answered", "obsolete"}
	EvidenceTypes    = []string{"claimed", "verified"}
)

// DecisionFront is the frontmatter of decisions/NNNN-<slug>.md.
type DecisionFront struct {
	SchemaVersion int      `yaml:"schema_version"`
	ID            string   `yaml:"id"`
	Title         string   `yaml:"title"`
	Status        string   `yaml:"status"`
	Date          string   `yaml:"date"`
	DecidedBy     *string  `yaml:"decided_by"`
	Supersedes    *string  `yaml:"supersedes"`
	SupersededBy  *string  `yaml:"superseded_by,omitempty"`
	Sources       []string `yaml:"sources,omitempty"`
}

// QuestionFront is the frontmatter of questions/NNNN-<slug>.md.
type QuestionFront struct {
	SchemaVersion    int      `yaml:"schema_version"`
	ID               string   `yaml:"id"`
	Title            string   `yaml:"title"`
	Status           string   `yaml:"status"`
	RaisedAt         string   `yaml:"raised_at"`
	ResolvedAt       string   `yaml:"resolved_at,omitempty"`
	Resolution       string   `yaml:"resolution,omitempty"`
	RelatedDecisions []string `yaml:"related_decisions,omitempty"`
}

// ProgressFront is the frontmatter of progress/YYYY-MM-DD-<slug>.md.
type ProgressFront struct {
	SchemaVersion int        `yaml:"schema_version"`
	ID            string     `yaml:"id"`
	Date          string     `yaml:"date"`
	Summary       string     `yaml:"summary"`
	Evidence      []Evidence `yaml:"evidence"`
	Repository    string     `yaml:"repository,omitempty"`
	Commits       []string   `yaml:"commits,omitempty"`
	Requirements  []string   `yaml:"requirements,omitempty"`
	Remaining     []string   `yaml:"remaining,omitempty"`
}

var (
	decisionPath = regexp.MustCompile(`^decisions/(\d{4})-[a-z0-9][a-z0-9-]*\.md$`)
	questionPath = regexp.MustCompile(`^questions/(\d{4})-[a-z0-9][a-z0-9-]*\.md$`)
	progressPath = regexp.MustCompile(`^progress/(\d{4}-\d{2}-\d{2})-[a-z0-9][a-z0-9-]*\.md$`)
	decisionID   = regexp.MustCompile(`^D-\d{4}$`)
	questionID   = regexp.MustCompile(`^Q-\d{4}$`)
	progressID   = regexp.MustCompile(`^P-\d{4}-\d{2}-\d{2}(-\d+)?$`)
	requirement  = regexp.MustCompile(`^R-\d{4}$`)
)

func decodeStrict(front string, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader([]byte(front)))
	dec.KnownFields(true)
	return dec.Decode(v)
}

func validDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// ValidateStructured checks a structured document. Free documents (any other
// path) are not checked. It returns nil for non-structured paths.
func ValidateStructured(p, content string) error {
	kind := KindOf(p)
	if kind != KindDecision && kind != KindQuestion && kind != KindProgress {
		return nil
	}
	var pr problems
	front, body := SplitFrontmatter(content)
	if front == "" {
		pr.add("%s: frontmatter (--- … ---) is required for %s documents", p, kind)
		return pr.err()
	}
	switch kind {
	case KindDecision:
		m := decisionPath.FindStringSubmatch(p)
		if m == nil {
			pr.add("%s: decisions must be named decisions/NNNN-<slug>.md", p)
		}
		var f DecisionFront
		if err := decodeStrict(front, &f); err != nil {
			pr.add("%s: %v", p, err)
			return pr.err()
		}
		checkCommon(&pr, p, f.SchemaVersion, f.Title)
		if !decisionID.MatchString(f.ID) || (m != nil && f.ID != "D-"+m[1]) {
			pr.add("%s: id must be D-%s matching the file name", p, firstOr(m, "NNNN"))
		}
		if !slices.Contains(DecisionStatuses, f.Status) {
			pr.add("%s: status must be one of %v", p, DecisionStatuses)
		}
		if !validDate(f.Date) {
			pr.add("%s: date must be YYYY-MM-DD", p)
		}
		if (f.Status == "accepted" || f.Status == "rejected") && (f.DecidedBy == nil || strings.TrimSpace(*f.DecidedBy) == "") {
			pr.add("%s: %s decisions need decided_by: who confirmed it, when and where; agents may only propose", p, f.Status)
		}
		if f.Status == "superseded" && (f.SupersededBy == nil || !decisionID.MatchString(*f.SupersededBy)) {
			pr.add("%s: superseded decisions need superseded_by: D-NNNN", p)
		}
		if f.Supersedes != nil && *f.Supersedes != "" && !decisionID.MatchString(*f.Supersedes) {
			pr.add("%s: supersedes must be D-NNNN", p)
		}
	case KindQuestion:
		m := questionPath.FindStringSubmatch(p)
		if m == nil {
			pr.add("%s: questions must be named questions/NNNN-<slug>.md", p)
		}
		var f QuestionFront
		if err := decodeStrict(front, &f); err != nil {
			pr.add("%s: %v", p, err)
			return pr.err()
		}
		checkCommon(&pr, p, f.SchemaVersion, f.Title)
		if !questionID.MatchString(f.ID) || (m != nil && f.ID != "Q-"+m[1]) {
			pr.add("%s: id must be Q-%s matching the file name", p, firstOr(m, "NNNN"))
		}
		if !slices.Contains(QuestionStatuses, f.Status) {
			pr.add("%s: status must be one of %v", p, QuestionStatuses)
		}
		if !validDate(f.RaisedAt) {
			pr.add("%s: raised_at must be YYYY-MM-DD", p)
		}
		if f.Status == "answered" && (strings.TrimSpace(f.Resolution) == "" || !validDate(f.ResolvedAt)) {
			pr.add("%s: answered questions need resolution and resolved_at", p)
		}
		for _, d := range f.RelatedDecisions {
			if !decisionID.MatchString(d) {
				pr.add("%s: related_decisions must be D-NNNN", p)
			}
		}
	case KindProgress:
		m := progressPath.FindStringSubmatch(p)
		if m == nil {
			pr.add("%s: progress reports must be named progress/YYYY-MM-DD-<slug>.md", p)
		}
		var f ProgressFront
		if err := decodeStrict(front, &f); err != nil {
			pr.add("%s: %v", p, err)
			return pr.err()
		}
		if f.SchemaVersion != 1 {
			pr.add("%s: schema_version must be 1", p)
		}
		if !progressID.MatchString(f.ID) {
			pr.add("%s: id must be P-YYYY-MM-DD", p)
		}
		if !validDate(f.Date) || (m != nil && f.Date != m[1]) {
			pr.add("%s: date must be YYYY-MM-DD matching the file name", p)
		}
		if strings.TrimSpace(f.Summary) == "" {
			pr.add("%s: summary is required", p)
		}
		if len(f.Evidence) == 0 {
			pr.add("%s: at least one evidence entry is required; use type claimed for unverified statements", p)
		}
		for _, e := range f.Evidence {
			if !slices.Contains(EvidenceTypes, e.Type) || strings.TrimSpace(e.Ref) == "" {
				pr.add("%s: evidence needs type (claimed or verified) and ref", p)
			}
		}
		for _, r := range f.Requirements {
			if !requirement.MatchString(r) {
				pr.add("%s: requirements must be R-NNNN", p)
			}
		}
	}
	if strings.TrimSpace(body) == "" && kind != KindProgress {
		pr.add("%s: the body must explain the %s", p, kind)
	}
	return pr.err()
}

func checkCommon(pr *problems, p string, version int, title string) {
	if version != 1 {
		pr.add("%s: schema_version must be 1", p)
	}
	if t := strings.TrimSpace(title); t == "" || len([]rune(t)) > 200 {
		pr.add("%s: title must have 1 to 200 characters", p)
	}
}

func firstOr(m []string, def string) string {
	if len(m) > 1 {
		return m[1]
	}
	return def
}

// CheckDecisionChange enforces that an accepted decision is never changed in
// content: only its status may become superseded with superseded_by.
func CheckDecisionChange(p, old, next string) error {
	if KindOf(p) != KindDecision {
		return nil
	}
	of, ob := SplitFrontmatter(old)
	var o DecisionFront
	if decodeStrict(of, &o) != nil || (o.Status != "accepted" && o.Status != "rejected") {
		return nil
	}
	if next == "" {
		return &ValidationError{Problems: []string{p + ": accepted or rejected decisions cannot be deleted; supersede them with a new decision"}}
	}
	nf, nb := SplitFrontmatter(next)
	var n DecisionFront
	if err := decodeStrict(nf, &n); err != nil {
		return nil // reported by ValidateStructured
	}
	same := strings.TrimSpace(ob) == strings.TrimSpace(nb) && o.SchemaVersion == n.SchemaVersion && o.ID == n.ID &&
		o.Title == n.Title && o.Date == n.Date && deref(o.DecidedBy) == deref(n.DecidedBy) &&
		deref(o.Supersedes) == deref(n.Supersedes) && slices.Equal(o.Sources, n.Sources)
	if !same || (n.Status != o.Status && n.Status != "superseded") {
		return &ValidationError{Problems: []string{p + ": " + o.Status + " decisions are final; record a new decision that supersedes this one"}}
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// NextNumber returns the next free 4-digit number for decisions or questions.
func NextNumber(paths []string, dir string) int {
	max := 0
	for _, p := range paths {
		if path.Dir(p) != dir {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(path.Base(p), "%04d-", &n); err == nil && n > max {
			max = n
		}
	}
	return max + 1
}
