package service

import (
	"context"
	"sort"
	"strings"

	"gopensieve/internal/domain"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/store"
)

// IdeaSummary is an idea as shown in lists.
type IdeaSummary struct {
	store.IdeaIndex
	Restricted bool
	Snippet    string // HTML-escaped, with <mark>
	MatchPath  string
}

// ListQuery filters the idea list.
type ListQuery struct {
	Text            string
	Status          domain.Status
	Tag             string
	Sort            string // updated | title | status
	IncludeInactive bool
	Offset, Limit   int
}

// IdeaList is a page of ideas.
type IdeaList struct {
	Items []IdeaSummary
	Total int
	Tags  []string
	// Stale is true if some ideas are not indexed yet; search results may
	// then be incomplete (docs/en/storage.md).
	Stale bool
}

// ListIdeas lists and searches the ideas the caller may read. Filtering by
// permissions happens before ranking, paging, snippets and counts (AC-18).
func (s *Service) ListIdeas(ctx context.Context, p Principal, workspaceID string, q ListQuery) (*IdeaList, error) {
	if err := p.requireScope(ScopeIdeasRead); err != nil {
		return nil, err
	}
	ids, _, err := s.readableIdeas(ctx, p, workspaceID)
	if err != nil {
		return nil, err
	}
	indexed, err := s.st.IndexedIdeas(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := &IdeaList{Stale: len(indexed) < len(ids)}
	tagSet := map[string]bool{}
	for _, x := range indexed {
		for _, t := range x.Tags {
			tagSet[t] = true
		}
	}
	for t := range tagSet {
		out.Tags = append(out.Tags, t)
	}
	sort.Strings(out.Tags)

	var order []string
	var hits map[string]store.SearchHit
	if strings.TrimSpace(q.Text) != "" {
		pq := store.ParseQuery(q.Text)
		if hits, err = s.st.Search(ctx, ids, pq); err != nil {
			return nil, err
		}
		order = store.RankedIDs(hits)
	} else {
		for id := range indexed {
			order = append(order, id)
		}
	}
	restricted := map[string]bool{}
	for _, id := range order {
		if rec, err := s.st.Idea(ctx, s.st.DB.R, workspaceID, id); err == nil && rec.Restricted {
			restricted[id] = true
		}
	}
	var items []IdeaSummary
	for _, id := range order {
		x, ok := indexed[id]
		if !ok {
			continue
		}
		st := domain.Status(x.Status)
		if q.Status != "" && st != q.Status {
			continue
		}
		if q.Status == "" && !q.IncludeInactive && !st.Active() {
			continue
		}
		if q.Tag != "" && !contains(x.Tags, q.Tag) {
			continue
		}
		it := IdeaSummary{IdeaIndex: x, Restricted: restricted[id]}
		if h, ok := hits[id]; ok {
			it.Snippet, it.MatchPath = h.Snippet, h.Path
			if it.MatchPath == domain.MetadataFile {
				it.MatchPath = ""
			}
		}
		items = append(items, it)
	}
	if hits == nil || q.Sort != "" {
		sortIdeas(items, q.Sort)
	}
	out.Total = len(items)
	if q.Limit <= 0 {
		q.Limit = 20
	}
	q.Limit = min(q.Limit, 1000)
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Offset < len(items) {
		out.Items = items[q.Offset:min(len(items), q.Offset+q.Limit)]
	}
	return out, nil
}

func sortIdeas(items []IdeaSummary, by string) {
	order := map[string]int{}
	for i, s := range domain.Statuses {
		order[string(s)] = i
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch by {
		case "title":
			return strings.ToLower(a.Title) < strings.ToLower(b.Title)
		case "status":
			if order[a.Status] != order[b.Status] {
				return order[a.Status] < order[b.Status]
			}
		}
		return a.UpdatedAt.After(b.UpdatedAt)
	})
}

// Relation of an idea with the other idea's summary.
type Relation struct {
	Type     string
	Incoming bool
	Target   store.IdeaIndex
}

// IdeaDetail is the overview of one idea at head.
type IdeaDetail struct {
	Summary     IdeaSummary
	Meta        *domain.Idea // nil if idea.yaml is invalid
	Head        string
	Tree        []gitrepo.Entry
	LastCommit  gitrepo.CommitInfo
	CommitCount int
	Decisions   []domain.Entry
	Questions   []domain.Entry // open only
	Progress    *domain.Entry  // latest
	Relations   []Relation
	CanWrite    bool
}

// Idea returns the overview of an idea.
func (s *Service) Idea(ctx context.Context, p Principal, workspaceID, ideaID string) (*IdeaDetail, error) {
	if err := p.requireScope(ScopeIdeasRead); err != nil {
		return nil, err
	}
	acc, err := s.ideaFor(ctx, p, workspaceID, ideaID)
	if err != nil {
		return nil, err
	}
	tree, head, err := s.repos.Tree(workspaceID, ideaID, "")
	if err != nil {
		return nil, translate(err)
	}
	d := &IdeaDetail{Head: head, Tree: tree, CanWrite: acc.canWrite}
	if idx, err := s.st.IndexedIdeas(ctx, []string{ideaID}); err == nil {
		d.Summary = IdeaSummary{IdeaIndex: idx[ideaID], Restricted: acc.record.Restricted}
	}
	if raw, _, err := s.repos.ReadFile(workspaceID, ideaID, head, domain.MetadataFile); err == nil {
		if m, err := domain.ParseIdea(raw); err == nil {
			d.Meta = m
		}
	}
	log, err := s.repos.Log(workspaceID, ideaID, "", 0)
	if err != nil {
		return nil, translate(err)
	}
	d.CommitCount = len(log)
	if len(log) > 0 {
		d.LastCommit = log[0]
	}
	entries, err := s.entries(workspaceID, ideaID, head, tree)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		switch e.Kind {
		case domain.KindDecision:
			d.Decisions = append(d.Decisions, e)
		case domain.KindQuestion:
			if e.Status == "open" {
				d.Questions = append(d.Questions, e)
			}
		case domain.KindProgress:
			if d.Progress == nil {
				e := e
				d.Progress = &e
			}
		}
	}
	readable, _, err := s.readableIdeas(ctx, p, workspaceID)
	if err != nil {
		return nil, err
	}
	idx, err := s.st.IndexedIdeas(ctx, readable)
	if err != nil {
		return nil, err
	}
	if d.Meta != nil {
		for _, r := range d.Meta.Relations {
			if t, ok := idx[r.Target]; ok { // unreadable targets stay hidden
				d.Relations = append(d.Relations, Relation{Type: string(r.Type), Target: t})
			}
		}
	}
	back, err := s.st.Backlinks(ctx, readable, ideaID)
	if err != nil {
		return nil, err
	}
	for _, b := range back {
		if t, ok := idx[b.Target]; ok {
			d.Relations = append(d.Relations, Relation{Type: b.Type, Incoming: true, Target: t})
		}
	}
	return d, nil
}

// entries parses all structured documents at a commit, newest first.
func (s *Service) entries(workspaceID, ideaID, commit string, tree []gitrepo.Entry) ([]domain.Entry, error) {
	var out []domain.Entry
	for _, e := range tree {
		k := domain.KindOf(e.Path)
		if k != domain.KindDecision && k != domain.KindQuestion && k != domain.KindProgress {
			continue
		}
		raw, _, err := s.repos.ReadFile(workspaceID, ideaID, commit, e.Path)
		if err != nil {
			return nil, translate(err)
		}
		out = append(out, domain.ParseEntry(e.Path, string(raw)))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Date.Equal(out[j].Date) {
			return out[i].Date.After(out[j].Date)
		}
		return out[i].Path > out[j].Path
	})
	return out, nil
}

// Entries returns decisions, questions or progress reports of an idea.
func (s *Service) Entries(ctx context.Context, p Principal, workspaceID, ideaID, kind string) ([]domain.Entry, error) {
	if err := p.requireScope(ScopeDocumentsRead); err != nil {
		return nil, err
	}
	if _, err := s.ideaFor(ctx, p, workspaceID, ideaID); err != nil {
		return nil, err
	}
	tree, head, err := s.repos.Tree(workspaceID, ideaID, "")
	if err != nil {
		return nil, translate(err)
	}
	all, err := s.entries(workspaceID, ideaID, head, tree)
	if err != nil {
		return nil, err
	}
	var out []domain.Entry
	for _, e := range all {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out, nil
}

// Document is a file at a commit.
type Document struct {
	Path       string
	Content    string
	Commit     string
	Historical bool
	Tree       []gitrepo.Entry
}

// Document reads a file at commit ("" = head). Historical reads need the
// history scope as well (docs/en/mcp.md).
func (s *Service) Document(ctx context.Context, p Principal, workspaceID, ideaID, path, commit string) (*Document, error) {
	if err := p.requireScope(ScopeDocumentsRead); err != nil {
		return nil, err
	}
	if _, err := s.ideaFor(ctx, p, workspaceID, ideaID); err != nil {
		return nil, err
	}
	head, err := s.repos.Head(workspaceID, ideaID)
	if err != nil {
		return nil, translate(err)
	}
	if commit != "" && commit != head {
		if err := p.requireScope(ScopeHistoryRead); err != nil {
			return nil, err
		}
	}
	raw, at, err := s.repos.ReadFile(workspaceID, ideaID, commit, path)
	if err != nil {
		return nil, translate(err)
	}
	tree, _, err := s.repos.Tree(workspaceID, ideaID, at)
	if err != nil {
		return nil, translate(err)
	}
	return &Document{Path: path, Content: string(raw), Commit: at, Historical: at != head, Tree: tree}, nil
}

// History lists commits, optionally for one path.
func (s *Service) History(ctx context.Context, p Principal, workspaceID, ideaID, path string, limit int) ([]gitrepo.CommitInfo, error) {
	if err := p.requireScope(ScopeHistoryRead); err != nil {
		return nil, err
	}
	if _, err := s.ideaFor(ctx, p, workspaceID, ideaID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 5000)
	log, err := s.repos.Log(workspaceID, ideaID, path, limit)
	return log, translate(err)
}

// Changeset returns a commit with the diff to its parent.
func (s *Service) Changeset(ctx context.Context, p Principal, workspaceID, ideaID, commit string) (*gitrepo.CommitInfo, []gitrepo.FileDiff, error) {
	if err := p.requireScope(ScopeHistoryRead); err != nil {
		return nil, nil, err
	}
	if _, err := s.ideaFor(ctx, p, workspaceID, ideaID); err != nil {
		return nil, nil, err
	}
	log, err := s.repos.Log(workspaceID, ideaID, "", 0)
	if err != nil {
		return nil, nil, translate(err)
	}
	for i := range log {
		if log[i].Hash == commit {
			diff, err := s.repos.Diff(workspaceID, ideaID, "", commit)
			return &log[i], diff, translate(err)
		}
	}
	return nil, nil, ErrNotFound
}

// Activity is a recent commit of an idea.
type Activity struct {
	Idea   store.IdeaIndex
	Commit gitrepo.CommitInfo
}

// QuestionRef is an open question with its idea.
type QuestionRef struct {
	Idea  store.IdeaIndex
	Entry domain.Entry
}

// Dashboard is the workspace start page.
type Dashboard struct {
	StatusCounts  map[domain.Status]int
	Recent        []IdeaSummary
	OpenQuestions []QuestionRef
	Activity      []Activity
	IdeaCount     int
}

// Dashboard aggregates the readable ideas of a workspace.
func (s *Service) Dashboard(ctx context.Context, p Principal, workspaceID string) (*Dashboard, error) {
	list, err := s.ListIdeas(ctx, p, workspaceID, ListQuery{IncludeInactive: true, Limit: 1000})
	if err != nil {
		return nil, err
	}
	d := &Dashboard{StatusCounts: map[domain.Status]int{}, IdeaCount: list.Total}
	for _, it := range list.Items {
		d.StatusCounts[domain.Status(it.Status)]++
		if domain.Status(it.Status).Active() && len(d.Recent) < 6 {
			d.Recent = append(d.Recent, it)
		}
	}
	for i, it := range list.Items {
		if i >= 20 {
			break
		}
		if log, err := s.repos.Log(workspaceID, it.IdeaID, "", 3); err == nil {
			for _, c := range log {
				d.Activity = append(d.Activity, Activity{Idea: it.IdeaIndex, Commit: c})
			}
		}
		if it.OpenQuestions > 0 {
			if tree, head, err := s.repos.Tree(workspaceID, it.IdeaID, ""); err == nil {
				es, _ := s.entries(workspaceID, it.IdeaID, head, tree)
				for _, e := range es {
					if e.Kind == domain.KindQuestion && e.Status == "open" {
						d.OpenQuestions = append(d.OpenQuestions, QuestionRef{Idea: it.IdeaIndex, Entry: e})
					}
				}
			}
		}
	}
	sort.Slice(d.Activity, func(i, j int) bool { return d.Activity[i].Commit.Author.When.After(d.Activity[j].Commit.Author.When) })
	if len(d.Activity) > 8 {
		d.Activity = d.Activity[:8]
	}
	sort.Slice(d.OpenQuestions, func(i, j int) bool { return d.OpenQuestions[i].Entry.Date.After(d.OpenQuestions[j].Entry.Date) })
	return d, nil
}

// DiffCommits compares two commits of an idea; empty from means the parent
// of to.
func (s *Service) DiffCommits(ctx context.Context, p Principal, workspaceID, ideaID, from, to string) ([]gitrepo.FileDiff, error) {
	if err := p.requireScope(ScopeHistoryRead); err != nil {
		return nil, err
	}
	if _, err := s.ideaFor(ctx, p, workspaceID, ideaID); err != nil {
		return nil, err
	}
	diff, err := s.repos.Diff(workspaceID, ideaID, from, to)
	return diff, translate(err)
}

// DocumentTitles returns document titles from the search index if it is
// current for commit; otherwise nil (the caller reads the files).
func (s *Service) DocumentTitles(ctx context.Context, p Principal, workspaceID, ideaID, commit string) map[string]string {
	if _, err := s.ideaFor(ctx, p, workspaceID, ideaID); err != nil {
		return nil
	}
	titles, indexed, err := s.st.DocumentTitles(ctx, ideaID)
	if err != nil || indexed != commit {
		return nil
	}
	return titles
}
