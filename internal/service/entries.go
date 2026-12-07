package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"gopensieve/internal/domain"
)

// EntryRequest records or updates a decision, question or progress report
// (MCP entry_record). The server assigns ids, paths and frontmatter.
type EntryRequest struct {
	WorkspaceID    string            `json:"workspace_id"`
	IdeaID         string            `json:"idea_id"`
	BaseCommit     string            `json:"base_commit"`
	IdempotencyKey string            `json:"-"`
	Model          string            `json:"model,omitempty"`
	Type           string            `json:"type"`             // decision | question | progress
	ID             string            `json:"id,omitempty"`     // existing entry to update (D-0003, Q-0001)
	Title          string            `json:"title,omitempty"`  // decision, question
	Status         string            `json:"status,omitempty"` // decision, question
	Body           string            `json:"body,omitempty"`   // Markdown body
	DecidedBy      string            `json:"decided_by,omitempty"`
	Supersedes     string            `json:"supersedes,omitempty"`
	Sources        []string          `json:"sources,omitempty"`
	Resolution     string            `json:"resolution,omitempty"`
	Related        []string          `json:"related_decisions,omitempty"`
	Summary        string            `json:"summary,omitempty"` // progress
	Evidence       []domain.Evidence `json:"evidence,omitempty"`
	Repository     string            `json:"repository,omitempty"`
	Commits        []string          `json:"commits,omitempty"`
	Requirements   []string          `json:"requirements,omitempty"`
	Remaining      []string          `json:"remaining,omitempty"`
}

// EntryResult is the outcome of entry_record.
type EntryResult struct {
	WriteResult
	EntryID string `json:"entry_id"`
	Path    string `json:"path"`
}

func renderEntry(front any, body string) (string, error) {
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(front); err != nil {
		return "", err
	}
	_ = enc.Close()
	body = strings.TrimSpace(body)
	out := "---\n" + b.String() + "---\n"
	if body != "" {
		out += "\n" + body + "\n"
	}
	return out, nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// RecordEntry writes a structured document through the changeset engine.
// Superseding a decision also marks the old one as superseded, in the same
// commit.
func (s *Service) RecordEntry(ctx context.Context, p Principal, r EntryRequest) (*EntryResult, error) {
	// Permission first: no answer may depend on the content of an idea the
	// caller cannot read (docs/en/security.md).
	if p.Grant == nil {
		return nil, ErrForbidden
	}
	if _, err := s.ideaFor(ctx, p, r.WorkspaceID, r.IdeaID); err != nil {
		return nil, err
	}
	if len(r.BaseCommit) != 40 {
		return nil, invalid("base_commit must be the full 40-character commit id you read")
	}
	tree, _, err := s.repos.Tree(r.WorkspaceID, r.IdeaID, r.BaseCommit)
	if err != nil {
		if _, aerr := s.ideaFor(ctx, p, r.WorkspaceID, r.IdeaID); aerr != nil {
			return nil, aerr
		}
		head, _ := s.repos.Head(r.WorkspaceID, r.IdeaID)
		return nil, &RevisionConflict{Head: head}
	}
	var paths []string
	for _, e := range tree {
		paths = append(paths, e.Path)
	}
	today := s.now().UTC().Format("2006-01-02")
	slug := domain.Slugify(r.Title)
	if len(slug) > 50 {
		slug = strings.TrimSuffix(slug[:50], "-")
	}
	var changes []FileChange
	var entryID, path, msg string
	switch r.Type {
	case "decision":
		status := r.Status
		if status == "" {
			status = "proposed"
		}
		if r.ID != "" {
			path, err = findEntry(paths, "decisions", r.ID, "D-")
			if err != nil {
				return nil, err
			}
			raw, _, err := s.repos.ReadFile(r.WorkspaceID, r.IdeaID, r.BaseCommit, path)
			if err != nil {
				return nil, translate(err)
			}
			front, body := domain.SplitFrontmatter(string(raw))
			var f domain.DecisionFront
			if err := yaml.Unmarshal([]byte(front), &f); err != nil {
				return nil, invalid("%s has invalid frontmatter", path)
			}
			f.Status = status
			if r.DecidedBy != "" {
				f.DecidedBy = strPtr(r.DecidedBy)
			}
			if r.Title != "" {
				f.Title = r.Title
			}
			if len(r.Sources) > 0 {
				f.Sources = r.Sources
			}
			if strings.TrimSpace(r.Body) != "" {
				body = r.Body
			}
			content, err := renderEntry(f, body)
			if err != nil {
				return nil, err
			}
			changes = append(changes, FileChange{Path: path, Operation: "update", Content: content})
			entryID, msg = f.ID, fmt.Sprintf("Decision %s: %s", f.ID, status)
			break
		}
		n := domain.NextNumber(paths, "decisions")
		entryID = fmt.Sprintf("D-%04d", n)
		path = fmt.Sprintf("decisions/%04d-%s.md", n, slug)
		f := domain.DecisionFront{SchemaVersion: 1, ID: entryID, Title: strings.TrimSpace(r.Title), Status: status, Date: today,
			DecidedBy: strPtr(r.DecidedBy), Supersedes: strPtr(r.Supersedes), Sources: r.Sources}
		content, err := renderEntry(f, r.Body)
		if err != nil {
			return nil, err
		}
		changes = append(changes, FileChange{Path: path, Operation: "create", Content: content})
		msg = fmt.Sprintf("Decision %s (%s): %s", entryID, status, f.Title)
		if r.Supersedes != "" {
			oldPath, err := findEntry(paths, "decisions", r.Supersedes, "D-")
			if err != nil {
				return nil, err
			}
			raw, _, err := s.repos.ReadFile(r.WorkspaceID, r.IdeaID, r.BaseCommit, oldPath)
			if err != nil {
				return nil, translate(err)
			}
			front, body := domain.SplitFrontmatter(string(raw))
			var of domain.DecisionFront
			if err := yaml.Unmarshal([]byte(front), &of); err != nil {
				return nil, invalid("%s has invalid frontmatter", oldPath)
			}
			of.Status, of.SupersededBy = "superseded", strPtr(entryID)
			content, err := renderEntry(of, body)
			if err != nil {
				return nil, err
			}
			changes = append(changes, FileChange{Path: oldPath, Operation: "update", Content: content})
		}
	case "question":
		status := r.Status
		if status == "" {
			status = "open"
		}
		if r.ID != "" {
			path, err = findEntry(paths, "questions", r.ID, "Q-")
			if err != nil {
				return nil, err
			}
			raw, _, err := s.repos.ReadFile(r.WorkspaceID, r.IdeaID, r.BaseCommit, path)
			if err != nil {
				return nil, translate(err)
			}
			front, body := domain.SplitFrontmatter(string(raw))
			var f domain.QuestionFront
			if err := yaml.Unmarshal([]byte(front), &f); err != nil {
				return nil, invalid("%s has invalid frontmatter", path)
			}
			f.Status = status
			if r.Resolution != "" {
				f.Resolution, f.ResolvedAt = r.Resolution, today
			}
			if len(r.Related) > 0 {
				f.RelatedDecisions = r.Related
			}
			if strings.TrimSpace(r.Body) != "" {
				body = r.Body
			}
			content, err := renderEntry(f, body)
			if err != nil {
				return nil, err
			}
			changes = append(changes, FileChange{Path: path, Operation: "update", Content: content})
			entryID, msg = f.ID, fmt.Sprintf("Question %s: %s", f.ID, status)
			break
		}
		n := domain.NextNumber(paths, "questions")
		entryID = fmt.Sprintf("Q-%04d", n)
		path = fmt.Sprintf("questions/%04d-%s.md", n, slug)
		f := domain.QuestionFront{SchemaVersion: 1, ID: entryID, Title: strings.TrimSpace(r.Title), Status: status, RaisedAt: today,
			Resolution: r.Resolution, RelatedDecisions: r.Related}
		if r.Resolution != "" {
			f.ResolvedAt = today
		}
		content, err := renderEntry(f, r.Body)
		if err != nil {
			return nil, err
		}
		changes = append(changes, FileChange{Path: path, Operation: "create", Content: content})
		msg = fmt.Sprintf("Question %s: %s", entryID, f.Title)
	case "progress":
		if r.ID != "" {
			return nil, invalid("progress reports are not updated; record a new one")
		}
		// One report per day keeps the plain id P-YYYY-MM-DD; further ones on
		// the same day get a running number.
		n := 1
		for _, x := range paths {
			if strings.HasPrefix(x, "progress/"+today+"-") {
				n++
			}
		}
		ps := domain.Slugify(r.Summary)
		if len(ps) > 40 {
			ps = strings.TrimSuffix(ps[:40], "-")
		}
		entryID, path = "P-"+today, "progress/"+today+"-"+ps+".md"
		if n > 1 {
			entryID, path = fmt.Sprintf("P-%s-%d", today, n), fmt.Sprintf("progress/%s-%s-%d.md", today, ps, n)
		}
		f := domain.ProgressFront{SchemaVersion: 1, ID: entryID, Date: today, Summary: strings.TrimSpace(r.Summary), Evidence: r.Evidence,
			Repository: r.Repository, Commits: r.Commits, Requirements: r.Requirements, Remaining: r.Remaining}
		content, err := renderEntry(f, r.Body)
		if err != nil {
			return nil, err
		}
		changes = append(changes, FileChange{Path: path, Operation: "create", Content: content})
		msg = "Progress: " + f.Summary
	default:
		return nil, invalid("type must be decision, question or progress")
	}
	if len([]rune(msg)) > 200 {
		msg = string([]rune(msg)[:200])
	}
	res, err := s.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: r.WorkspaceID, IdeaID: r.IdeaID, BaseCommit: r.BaseCommit,
		IdempotencyKey: r.IdempotencyKey, Message: msg, Model: r.Model, Changes: changes})
	if err != nil {
		return nil, err
	}
	return &EntryResult{WriteResult: *res, EntryID: entryID, Path: path}, nil
}

func findEntry(paths []string, dir, id, prefix string) (string, error) {
	num := strings.TrimPrefix(id, prefix)
	if len(num) != 4 || num == id {
		return "", invalid("id must look like %sNNNN", prefix)
	}
	for _, p := range paths {
		if strings.HasPrefix(p, dir+"/"+num+"-") {
			return p, nil
		}
	}
	return "", invalid("%s does not exist", id)
}

// RestoreRequest restores files from a historical commit as a new commit
// (MCP revision_restore). Without paths, the complete tree is restored.
type RestoreRequest struct {
	WorkspaceID    string   `json:"workspace_id"`
	IdeaID         string   `json:"idea_id"`
	BaseCommit     string   `json:"base_commit"`
	Commit         string   `json:"commit"`
	Paths          []string `json:"paths,omitempty"`
	IdempotencyKey string   `json:"-"`
	Message        string   `json:"message,omitempty"`
}

// Restore never rewrites history: it creates a new commit with the old
// content (docs/en/storage.md, AC-07). idea.yaml is restored too, subject to the
// usual validation (id and created_at cannot change).
func (s *Service) Restore(ctx context.Context, p Principal, r RestoreRequest) (*WriteResult, error) {
	if p.Grant == nil {
		return nil, ErrForbidden // content is written only by MCP clients
	}
	if err := p.requireScope(ScopeHistoryRead); err != nil {
		return nil, err
	}
	if _, err := s.ideaFor(ctx, p, r.WorkspaceID, r.IdeaID); err != nil {
		return nil, err
	}
	old, oldCommit, err := s.repos.Tree(r.WorkspaceID, r.IdeaID, r.Commit)
	if err != nil {
		return nil, translate(err)
	}
	cur, _, err := s.repos.Tree(r.WorkspaceID, r.IdeaID, r.BaseCommit)
	if err != nil {
		head, _ := s.repos.Head(r.WorkspaceID, r.IdeaID)
		return nil, &RevisionConflict{Head: head}
	}
	want := map[string]bool{}
	for _, x := range r.Paths {
		want[x] = true
	}
	inOld, inCur := map[string]bool{}, map[string]bool{}
	for _, e := range old {
		inOld[e.Path] = true
	}
	for _, e := range cur {
		inCur[e.Path] = true
	}
	var changes []FileChange
	var metaContent []byte
	all := len(want) == 0
	for path := range inOld {
		if !all && !want[path] {
			continue
		}
		raw, _, err := s.repos.ReadFile(r.WorkspaceID, r.IdeaID, oldCommit, path)
		if err != nil {
			return nil, translate(err)
		}
		if path == domain.MetadataFile {
			metaContent = raw
			continue
		}
		op := "update"
		if !inCur[path] {
			op = "create"
		}
		changes = append(changes, FileChange{Path: path, Operation: op, Content: string(raw)})
	}
	for path := range inCur {
		if (all || want[path]) && !inOld[path] && path != domain.MetadataFile {
			changes = append(changes, FileChange{Path: path, Operation: "delete"})
		}
	}
	for x := range want {
		if !inOld[x] && !inCur[x] {
			return nil, invalid("%s exists neither at %s nor now", x, r.Commit)
		}
	}
	var meta *MetaPatch
	if metaContent != nil {
		m, err := domain.ParseIdea(metaContent)
		if err != nil {
			return nil, translate(err)
		}
		tags := m.Tags
		meta = &MetaPatch{Title: &m.Title, Summary: &m.Summary, Status: &m.Status, Tags: &tags}
		curRaw, _, err := s.repos.ReadFile(r.WorkspaceID, r.IdeaID, r.BaseCommit, domain.MetadataFile)
		if err == nil {
			if c, err := domain.ParseIdea(curRaw); err == nil {
				meta.RemoveRelations = c.Relations
				meta.AddRelations = m.Relations
			}
		}
	}
	slices.SortFunc(changes, func(a, b FileChange) int { return strings.Compare(a.Path, b.Path) })
	msg := r.Message
	if strings.TrimSpace(msg) == "" {
		msg = "Restore from " + oldCommit[:8]
	}
	if len(changes) == 0 && meta == nil {
		return nil, invalid("nothing to restore")
	}
	return s.ApplyChangeset(ctx, p, ChangesetRequest{WorkspaceID: r.WorkspaceID, IdeaID: r.IdeaID, BaseCommit: r.BaseCommit,
		IdempotencyKey: r.IdempotencyKey, Message: msg, Changes: changes, Meta: meta})
}
