// Package demo implements view.Source with built-in sample data. It backs the
// `gopensieve demo` command, which shows every view of the web interface
// without a database, repositories or login. It is never used by `run`.
package demo

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"html"
	"path"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"gopensieve/internal/markdown"
	"gopensieve/internal/textdiff"
	"gopensieve/internal/view"
)

type commit struct {
	view.Commit
	files map[string]string // full snapshot after this commit
}

type idea struct {
	ws        string
	summary   view.IdeaSummary
	created   time.Time
	commits   []commit // oldest first
	relations []relation
}

type relation struct {
	typ    string
	target string
}

// Source is the demo data source.
type Source struct {
	now        time.Time
	started    time.Time
	user       view.User
	workspaces []view.Workspace
	ideas      []*idea
	byID       map[string]*idea
	version    string
}

// New builds the sample data relative to now.
func New(now time.Time, version string) *Source {
	s := &Source{now: now, started: now.Add(-73 * time.Hour), byID: map[string]*idea{}, version: version}
	s.build()
	return s
}

// step is one commit of an idea's history: path → new content, "" deletes.
type step struct {
	ago     time.Duration
	message string
	author  string
	client  string
	model   string
	changes map[string]string
}

const deleted = "\x00"

func (s *Source) addIdea(ws string, sum view.IdeaSummary, rels []relation, steps []step) {
	id := &idea{ws: ws, summary: sum, relations: rels}
	files := map[string]string{}
	parent := ""
	for i, st := range steps {
		next := make(map[string]string, len(files))
		for k, v := range files {
			next[k] = v
		}
		ins, del, changed := 0, 0, 0
		for p, content := range st.changes {
			old := next[p]
			if content == deleted {
				delete(next, p)
				content = ""
			} else {
				next[p] = content
			}
			_, a, d := textdiff.Diff(old, content, 0)
			ins += a
			del += d
			changed++
		}
		h := sha1.Sum([]byte(fmt.Sprintf("%s/%d/%s", sum.ID, i, st.message)))
		c := commit{
			Commit: view.Commit{
				ID: hex.EncodeToString(h[:]), Parent: parent, Message: st.message,
				Author: st.author, Client: st.client, Model: st.model,
				Time: s.now.Add(-st.ago), Files: changed, Insertions: ins, Deletions: del,
			},
			files: next,
		}
		id.commits = append(id.commits, c)
		files = next
		parent = c.ID
	}
	id.created = id.commits[0].Time
	id.summary.UpdatedAt = id.commits[len(id.commits)-1].Time
	id.summary.Documents = len(files)
	id.summary.OpenQuestions = 0
	for p, content := range files {
		if strings.HasPrefix(p, "questions/") && frontValue(content, "status") == "open" {
			id.summary.OpenQuestions++
		}
	}
	s.ideas = append(s.ideas, id)
	s.byID[sum.ID] = id
}

func (s *Source) head(i *idea) commit { return i.commits[len(i.commits)-1] }

func (s *Source) find(wsID, ideaID string) (*idea, error) {
	i, ok := s.byID[ideaID]
	if !ok || i.ws != wsID {
		return nil, view.ErrNotFound
	}
	if _, err := s.Workspace(context.Background(), wsID); err != nil {
		return nil, view.ErrNotFound
	}
	return i, nil
}

func (s *Source) commitAt(i *idea, id string) (commit, bool) {
	if id == "" {
		return s.head(i), true
	}
	for _, c := range i.commits {
		if c.ID == id || (len(id) >= 7 && strings.HasPrefix(c.ID, id)) {
			return c, true
		}
	}
	return commit{}, false
}

// CurrentUser implements view.Source.
func (s *Source) CurrentUser(context.Context) (view.User, error) { return s.user, nil }

// Workspaces implements view.Source.
func (s *Source) Workspaces(context.Context) ([]view.Workspace, error) {
	out := make([]view.Workspace, len(s.workspaces))
	copy(out, s.workspaces)
	return out, nil
}

// Workspace implements view.Source.
func (s *Source) Workspace(_ context.Context, wsID string) (view.Workspace, error) {
	for _, w := range s.workspaces {
		if w.ID == wsID {
			return w, nil
		}
	}
	return view.Workspace{}, view.ErrNotFound
}

func (s *Source) ideasIn(wsID string) []*idea {
	var out []*idea
	for _, i := range s.ideas {
		if i.ws == wsID {
			out = append(out, i)
		}
	}
	return out
}

// Dashboard implements view.Source.
func (s *Source) Dashboard(ctx context.Context, wsID string) (view.Dashboard, error) {
	if _, err := s.Workspace(ctx, wsID); err != nil {
		return view.Dashboard{}, err
	}
	d := view.Dashboard{StatusCounts: map[view.Status]int{}}
	ideas := s.ideasIn(wsID)
	for _, i := range ideas {
		d.StatusCounts[i.summary.Status]++
		for _, c := range i.commits {
			d.Activity = append(d.Activity, view.Activity{Idea: i.summary, Commit: c.Commit})
		}
		for _, e := range s.entries(i, s.head(i), "question") {
			if e.Status == "open" {
				d.OpenQuestions = append(d.OpenQuestions, view.QuestionRef{Idea: i.summary, Entry: e})
			}
		}
		if i.summary.Status.Active() {
			d.Recent = append(d.Recent, i.summary)
		}
	}
	sort.Slice(d.Recent, func(a, b int) bool { return d.Recent[a].UpdatedAt.After(d.Recent[b].UpdatedAt) })
	sort.Slice(d.Activity, func(a, b int) bool { return d.Activity[a].Commit.Time.After(d.Activity[b].Commit.Time) })
	d.Recent = limit(d.Recent, 6)
	d.Activity = limit(d.Activity, 8)
	return d, nil
}

func limit[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Ideas implements view.Source.
func (s *Source) Ideas(ctx context.Context, wsID string, q view.IdeaQuery) (view.IdeaPage, error) {
	if _, err := s.Workspace(ctx, wsID); err != nil {
		return view.IdeaPage{}, err
	}
	tags := map[string]bool{}
	var hits []view.SearchHit
	needle := normalize(strings.TrimSpace(q.Text))
	for _, i := range s.ideasIn(wsID) {
		for _, t := range i.summary.Tags {
			tags[t] = true
		}
		if q.Status != "" && i.summary.Status != q.Status {
			continue
		}
		if q.Status == "" && !q.IncludeInactive && !i.summary.Status.Active() {
			continue
		}
		if q.Tag != "" && !contains(i.summary.Tags, q.Tag) {
			continue
		}
		hit := view.SearchHit{IdeaSummary: i.summary}
		if needle != "" {
			snippet, p, ok := s.match(i, needle, q.Text)
			if !ok {
				continue
			}
			hit.Snippet, hit.Path = snippet, p
		}
		hits = append(hits, hit)
	}
	switch q.Sort {
	case "title":
		sort.Slice(hits, func(a, b int) bool { return strings.ToLower(hits[a].Title) < strings.ToLower(hits[b].Title) })
	case "status":
		order := map[view.Status]int{}
		for n, st := range view.AllStatuses {
			order[st] = n
		}
		sort.SliceStable(hits, func(a, b int) bool { return order[hits[a].Status] < order[hits[b].Status] })
	default:
		sort.Slice(hits, func(a, b int) bool { return hits[a].UpdatedAt.After(hits[b].UpdatedAt) })
	}
	size := q.PageSize
	if size <= 0 {
		size = 20
	}
	page := max(q.Page, 1)
	pages := max((len(hits)+size-1)/size, 1)
	page = min(page, pages)
	start := (page - 1) * size
	end := min(start+size, len(hits))
	out := view.IdeaPage{Items: hits[start:end], Total: len(hits), Page: page, Pages: pages}
	for t := range tags {
		out.Tags = append(out.Tags, t)
	}
	sort.Strings(out.Tags)
	return out, nil
}

// normalize folds case and German special characters so that "Strasse"
// finds "Straße" and "Zugriff" finds "Zugriffsverwaltung" (docs/en/storage.md).
func normalize(s string) string {
	return strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(strings.ToLower(s))
}

func (s *Source) match(i *idea, needle, original string) (string, string, bool) {
	if strings.Contains(normalize(i.summary.Title+" "+i.summary.Summary+" "+strings.Join(i.summary.Tags, " ")), needle) {
		return highlight(i.summary.Summary, original), "", true
	}
	files := s.head(i).files
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		_, body := markdown.SplitFrontmatter(files[p])
		for _, line := range strings.Split(body, "\n") {
			if strings.Contains(normalize(line), needle) {
				return highlight(strings.TrimLeft(line, "#-* "), original), p, true
			}
		}
	}
	return "", "", false
}

// highlight escapes text and wraps case-insensitive matches in <mark>.
func highlight(text, term string) string {
	runes := []rune(text)
	if len(runes) > 220 {
		text = string(runes[:220]) + "…"
	}
	term = strings.TrimSpace(term)
	if term == "" {
		return html.EscapeString(text)
	}
	lower, lt := strings.ToLower(text), strings.ToLower(term)
	var b strings.Builder
	for {
		idx := strings.Index(lower, lt)
		if idx < 0 {
			b.WriteString(html.EscapeString(text))
			break
		}
		b.WriteString(html.EscapeString(text[:idx]))
		b.WriteString("<mark>" + html.EscapeString(text[idx:idx+len(term)]) + "</mark>")
		text, lower = text[idx+len(term):], lower[idx+len(term):]
	}
	return b.String()
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func kindOf(p string) string {
	switch {
	case p == "idea.yaml":
		return "metadata"
	case strings.HasPrefix(p, "decisions/"):
		return "decision"
	case strings.HasPrefix(p, "questions/"):
		return "question"
	case strings.HasPrefix(p, "progress/"):
		return "progress"
	}
	return "document"
}

func titleOf(p, content string) string {
	if t := frontValue(content, "title"); t != "" {
		return t
	}
	_, body := markdown.SplitFrontmatter(content)
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(line[2:])
		}
	}
	return path.Base(p)
}

func tree(files map[string]string) []view.TreeEntry {
	out := make([]view.TreeEntry, 0, len(files))
	for p, c := range files {
		out = append(out, view.TreeEntry{Path: p, Title: titleOf(p, c), Size: int64(len(c)), Kind: kindOf(p)})
	}
	order := map[string]int{"metadata": 0, "document": 1, "decision": 2, "question": 3, "progress": 4}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Path == "README.md" || out[b].Path == "README.md" {
			return out[a].Path == "README.md"
		}
		if order[out[a].Kind] != order[out[b].Kind] {
			return order[out[a].Kind] < order[out[b].Kind]
		}
		return out[a].Path < out[b].Path
	})
	return out
}

// Idea implements view.Source.
func (s *Source) Idea(_ context.Context, wsID, ideaID string) (view.IdeaDetail, error) {
	i, err := s.find(wsID, ideaID)
	if err != nil {
		return view.IdeaDetail{}, err
	}
	h := s.head(i)
	d := view.IdeaDetail{
		IdeaSummary: i.summary, CreatedAt: i.created, Head: h.ID, Tree: tree(h.files),
		LastCommit: h.Commit, CommitCount: len(i.commits),
	}
	for _, e := range s.entries(i, h, "decision") {
		d.Decisions = append(d.Decisions, e)
	}
	for _, e := range s.entries(i, h, "question") {
		if e.Status == "open" {
			d.Questions = append(d.Questions, e)
		}
	}
	if p := s.entries(i, h, "progress"); len(p) > 0 {
		d.LastProgress = &p[0]
	}
	for _, r := range i.relations {
		if t, ok := s.byID[r.target]; ok && t.ws == wsID {
			d.Relations = append(d.Relations, view.Relation{Type: r.typ, Target: t.summary})
		}
	}
	for _, other := range s.ideasIn(wsID) {
		for _, r := range other.relations {
			if r.target == ideaID {
				d.Relations = append(d.Relations, view.Relation{Type: r.typ, Target: other.summary, Incoming: true})
			}
		}
	}
	return d, nil
}

// Document implements view.Source.
func (s *Source) Document(_ context.Context, wsID, ideaID, p, at string) (view.Document, error) {
	i, err := s.find(wsID, ideaID)
	if err != nil {
		return view.Document{}, err
	}
	c, ok := s.commitAt(i, at)
	if !ok {
		return view.Document{}, view.ErrNotFound
	}
	content, ok := c.files[p]
	if !ok {
		return view.Document{}, view.ErrNotFound
	}
	return view.Document{
		Idea: i.summary, Path: p, Title: titleOf(p, content), Commit: c.ID,
		Historical: c.ID != s.head(i).ID, Raw: content, Size: int64(len(content)), Tree: tree(c.files),
	}, nil
}

// History implements view.Source.
func (s *Source) History(_ context.Context, wsID, ideaID string, q view.HistoryQuery) (view.HistoryPage, error) {
	i, err := s.find(wsID, ideaID)
	if err != nil {
		return view.HistoryPage{}, err
	}
	var all []view.Commit
	prev := map[string]string{}
	for _, c := range i.commits {
		if q.Path == "" || prev[q.Path] != c.files[q.Path] {
			all = append(all, c.Commit)
		}
		prev = c.files
	}
	for a, b := 0, len(all)-1; a < b; a, b = a+1, b-1 {
		all[a], all[b] = all[b], all[a]
	}
	size, page := max(q.PageSize, 1), max(q.Page, 1)
	from := min((page-1)*size, len(all))
	to := min(from+size, len(all))
	return view.HistoryPage{Commits: all[from:to], Page: page, HasMore: to < len(all)}, nil
}

// Changeset implements view.Source.
func (s *Source) Changeset(_ context.Context, wsID, ideaID, id string) (view.Changeset, error) {
	i, err := s.find(wsID, ideaID)
	if err != nil {
		return view.Changeset{}, err
	}
	var prev map[string]string
	for n, c := range i.commits {
		if c.ID != id {
			continue
		}
		if n > 0 {
			prev = i.commits[n-1].files
		}
		cs := view.Changeset{Idea: i.summary, Commit: c.Commit}
		paths := map[string]bool{}
		for p := range c.files {
			paths[p] = true
		}
		for p := range prev {
			paths[p] = true
		}
		sorted := make([]string, 0, len(paths))
		for p := range paths {
			sorted = append(sorted, p)
		}
		sort.Strings(sorted)
		for _, p := range sorted {
			oldC, inOld := prev[p]
			newC, inNew := c.files[p]
			if inOld && inNew && oldC == newC {
				continue
			}
			fd := view.FileDiff{Path: p, Change: "modified"}
			if !inOld {
				fd.Change = "added"
			} else if !inNew {
				fd.Change = "deleted"
			}
			fd.Hunks, fd.Insertions, fd.Deletions = textdiff.Diff(oldC, newC, 3)
			cs.Files = append(cs.Files, fd)
		}
		return cs, nil
	}
	return view.Changeset{}, view.ErrNotFound
}

// Entries implements view.Source.
func (s *Source) Entries(_ context.Context, wsID, ideaID, kind string) ([]view.Entry, error) {
	i, err := s.find(wsID, ideaID)
	if err != nil {
		return nil, err
	}
	return s.entries(i, s.head(i), kind), nil
}

type front struct {
	ID         string `yaml:"id"`
	Title      string `yaml:"title"`
	Status     string `yaml:"status"`
	Date       string `yaml:"date"`
	RaisedAt   string `yaml:"raised_at"`
	DecidedBy  any    `yaml:"decided_by"`
	Summary    string `yaml:"summary"`
	Resolution string `yaml:"resolution"`
	Evidence   []struct {
		Type string `yaml:"type"`
		Ref  string `yaml:"ref"`
		Note string `yaml:"note"`
	} `yaml:"evidence"`
}

func frontValue(content, key string) string {
	f, _ := markdown.SplitFrontmatter(content)
	if f == "" {
		return ""
	}
	m := map[string]any{}
	if yaml.Unmarshal([]byte(f), &m) != nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func (s *Source) entries(i *idea, c commit, kind string) []view.Entry {
	var out []view.Entry
	for p, content := range c.files {
		if kindOf(p) != kind {
			continue
		}
		fm, body := markdown.SplitFrontmatter(content)
		var f front
		_ = yaml.Unmarshal([]byte(fm), &f)
		e := view.Entry{ID: f.ID, Type: kind, Title: f.Title, Status: f.Status, Path: p, Summary: f.Summary}
		if e.Title == "" {
			e.Title = titleOf(p, content)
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
		if kind == "question" && f.Resolution != "" {
			e.Summary = f.Resolution
		}
		if e.Summary == "" {
			e.Summary = firstParagraph(body)
		}
		for _, ev := range f.Evidence {
			e.Evidence = append(e.Evidence, view.Evidence{Type: ev.Type, Ref: ev.Ref, Note: ev.Note})
		}
		out = append(out, e)
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].Date.Equal(out[b].Date) {
			return out[a].Date.After(out[b].Date)
		}
		return out[a].ID > out[b].ID
	})
	return out
}

func firstParagraph(body string) string {
	for _, block := range strings.Split(body, "\n\n") {
		block = strings.TrimSpace(block)
		if block != "" && !strings.HasPrefix(block, "#") {
			return strings.Join(strings.Fields(block), " ")
		}
	}
	return ""
}

// WorkspaceSettings implements view.Source.
func (s *Source) WorkspaceSettings(ctx context.Context, wsID string) (view.WorkspaceSettings, error) {
	w, err := s.Workspace(ctx, wsID)
	if err != nil {
		return view.WorkspaceSettings{}, err
	}
	ws := view.WorkspaceSettings{Workspace: w}
	if w.Type == "personal" {
		ws.Members = []view.Member{{UserID: s.user.ID, Name: s.user.Name, Email: s.user.Email, Role: "owner", JoinedAt: s.now.Add(-90 * 24 * time.Hour), MFA: true}}
	} else if wsID == wsGarden {
		ws.Members = []view.Member{
			{UserID: s.user.ID, Name: s.user.Name, Email: s.user.Email, Role: "owner", JoinedAt: s.now.Add(-20 * 24 * time.Hour), MFA: true},
			{UserID: "u3", Name: "Kim Bauer", Email: "kim@example.org", Role: "member", JoinedAt: s.now.Add(-18 * 24 * time.Hour)},
			{UserID: "u4", Name: "Jo Lindqvist", Email: "jo@example.org", Role: "viewer", JoinedAt: s.now.Add(-6 * 24 * time.Hour), MFA: true},
		}
	} else {
		ws.Members = []view.Member{
			{UserID: "u1", Name: "Sam Rivera", Email: "sam@example.org", Role: "owner", JoinedAt: s.now.Add(-120 * 24 * time.Hour), MFA: true},
			{UserID: s.user.ID, Name: s.user.Name, Email: s.user.Email, Role: "admin", JoinedAt: s.now.Add(-90 * 24 * time.Hour), MFA: true},
			{UserID: "u3", Name: "Kim Bauer", Email: "kim@example.org", Role: "member", JoinedAt: s.now.Add(-40 * 24 * time.Hour), MFA: false},
			{UserID: "u4", Name: "Jo Lindqvist", Email: "jo@example.org", Role: "member", JoinedAt: s.now.Add(-12 * 24 * time.Hour), MFA: true},
			{UserID: "u5", Name: "Robin Okafor", Email: "robin@example.org", Role: "viewer", JoinedAt: s.now.Add(-3 * 24 * time.Hour), MFA: false},
		}
		ws.Invitations = []view.Invitation{
			{Email: "new.colleague@example.org", Role: "member", InvitedBy: s.user.Name, ExpiresAt: s.now.Add(6 * 24 * time.Hour)},
		}
	}
	for _, i := range s.ideasIn(wsID) {
		if i.summary.Restricted {
			ws.Restricted = append(ws.Restricted, i.summary)
		}
	}
	return ws, nil
}

// Account implements view.Source.
func (s *Source) Account(context.Context) (view.Account, error) {
	return view.Account{
		User: s.user,
		Sessions: []view.Session{
			{ID: "s1", Device: "Firefox on Linux", IP: "192.0.2.10", CreatedAt: s.now.Add(-26 * time.Hour), LastSeen: s.now.Add(-time.Minute), Current: true},
			{ID: "s2", Device: "Safari on iPhone", IP: "198.51.100.7", CreatedAt: s.now.Add(-9 * 24 * time.Hour), LastSeen: s.now.Add(-20 * time.Hour)},
		},
		Grants: []view.Grant{
			{ID: "g1", Client: "Claude Code", ClientURI: "https://claude.com/claude-code", Scopes: []string{"workspaces:read", "ideas:read", "ideas:write", "documents:read", "documents:write", "history:read", "progress:write"}, Workspaces: []string{"Personal", "Platform Team"}, CreatedAt: s.now.Add(-30 * 24 * time.Hour), LastUsed: s.now.Add(-2 * time.Hour)},
			{ID: "g2", Client: "ChatGPT", ClientURI: "https://chatgpt.com", Scopes: []string{"workspaces:read", "ideas:read", "ideas:write", "documents:read", "documents:write"}, Workspaces: []string{"Personal"}, CreatedAt: s.now.Add(-14 * 24 * time.Hour), LastUsed: s.now.Add(-26 * time.Hour)},
			{ID: "g3", Client: "MCP Inspector", ClientURI: "https://github.com/modelcontextprotocol/inspector", Scopes: []string{"workspaces:read", "ideas:read", "documents:read", "history:read"}, Workspaces: []string{"Research Guild"}, CreatedAt: s.now.Add(-5 * 24 * time.Hour), LastUsed: s.now.Add(-5 * 24 * time.Hour)},
		},
		RecoveryCodes: 8,
	}, nil
}

// Admin implements view.Source.
func (s *Source) Admin(context.Context) (view.Admin, error) {
	day := 24 * time.Hour
	return view.Admin{
		Users: []view.AdminUser{
			{User: s.user, Status: "active", Workspaces: 3, CreatedAt: s.now.Add(-90 * day), LastLogin: s.now.Add(-26 * time.Hour)},
			{User: view.User{ID: "u1", Name: "Sam Rivera", Email: "sam@example.org", MFAEnabled: true}, Status: "active", Workspaces: 2, CreatedAt: s.now.Add(-120 * day), LastLogin: s.now.Add(-3 * time.Hour)},
			{User: view.User{ID: "u3", Name: "Kim Bauer", Email: "kim@example.org"}, Status: "active", Workspaces: 2, CreatedAt: s.now.Add(-40 * day), LastLogin: s.now.Add(-2 * day)},
			{User: view.User{ID: "u5", Name: "Robin Okafor", Email: "robin@example.org"}, Status: "pending", Workspaces: 0, CreatedAt: s.now.Add(-3 * day)},
			{User: view.User{ID: "u6", Name: "Spam Account", Email: "spam@example.net"}, Status: "locked", Workspaces: 1, CreatedAt: s.now.Add(-8 * day), LastLogin: s.now.Add(-8 * day)},
		},
		Version: s.version, RegistrationMode: "invite", MFARequired: "admins",
		Uptime: s.now.Sub(s.started), Repositories: len(s.ideas), StaleIndexes: 0, Quarantined: 1,
		DiskUsed: 48 << 20, DiskFree: 37 << 30, LastBackup: s.now.Add(-5 * time.Hour), PendingDeletions: 1,
		Deletions: []view.PendingDeletion{{ID: "d1", Kind: "user", Label: "former.colleague@example.org",
			RequestedAt: s.now.Add(-2 * day), PurgeAfter: s.now.Add(5 * day)}},
	}, nil
}

// Exports implements view.Source.
func (s *Source) Exports(context.Context) ([]view.Export, error) {
	return []view.Export{
		{ID: "e1", Kind: "workspace", Label: "Platform Team", Status: "running", CreatedAt: s.now.Add(-time.Minute), ExpiresAt: s.now.Add(24 * time.Hour)},
		{ID: "e2", Kind: "idea_bundle", Label: "GoPensieve", Status: "ready", Size: 184 << 10, CreatedAt: s.now.Add(-2 * time.Hour), ExpiresAt: s.now.Add(22 * time.Hour)},
		{ID: "e3", Kind: "account", Status: "ready", Size: 2<<20 + 312<<10, CreatedAt: s.now.Add(-5 * time.Hour), ExpiresAt: s.now.Add(19 * time.Hour)},
	}, nil
}

// DeletionPlan implements view.Source.
func (s *Source) DeletionPlan(context.Context) (view.DeletionPlan, error) {
	return view.DeletionPlan{
		PersonalIdeas: len(s.ideasIn(s.workspaces[0].ID)),
		SoleTeams: []view.SoleTeam{{ID: wsGarden, Name: "Garden Club", Ideas: 0, Members: []view.Member{
			{UserID: "u3", Name: "Kim Bauer", Email: "kim@example.org", Role: "member"},
			{UserID: "u4", Name: "Jo Lindqvist", Email: "jo@example.org", Role: "viewer"},
		}}},
		OtherTeams: []string{"Platform Team", "Research Guild"},
		PurgeAfter: s.now.Add(7 * 24 * time.Hour),
		NeedsCode:  true,
	}, nil
}

var _ view.Source = (*Source)(nil)
