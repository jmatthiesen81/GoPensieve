package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"gopensieve/internal/domain"
	"gopensieve/internal/service"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/store"
	"gopensieve/internal/textdiff"
	"gopensieve/internal/view"
)

// source implements view.Source for one browser session. Every call goes
// through the services and therefore through the policy.
type source struct {
	app  *App
	sess *service.SessionInfo
	p    service.Principal
}

func viewErr(err error) error {
	if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrForbidden) {
		return view.ErrNotFound
	}
	return err
}

func (s *source) CurrentUser(ctx context.Context) (view.User, error) {
	u, err := s.app.Svc.User(ctx, s.p.UserID)
	if err != nil {
		return view.User{}, viewErr(err)
	}
	return view.User{ID: u.ID, Name: u.Name, Email: u.Email, InstanceAdm: u.InstanceRole == "admin", Locale: u.Locale}, nil
}

func (s *source) workspace(ctx context.Context, w service.WorkspaceInfo) view.Workspace {
	v := view.Workspace{ID: w.ID, Name: w.Name, Type: w.Type, Role: w.Role}
	if st, err := s.app.Svc.WorkspaceStats(ctx, s.p, w.ID); err == nil {
		v.IdeaCount, v.MemberCount = st.Ideas, st.Members
		v.Quota = view.Quota{Ideas: st.TotalIdeas, MaxIdeas: st.MaxIdeas, StorageBytes: st.StorageBytes, MaxStorage: st.MaxStorageBytes}
	}
	return v
}

func (s *source) Workspaces(ctx context.Context) ([]view.Workspace, error) {
	ws, err := s.app.Svc.Workspaces(ctx, s.p)
	if err != nil {
		return nil, viewErr(err)
	}
	out := make([]view.Workspace, 0, len(ws))
	for _, w := range ws {
		out = append(out, s.workspace(ctx, w))
	}
	return out, nil
}

func (s *source) Workspace(ctx context.Context, id string) (view.Workspace, error) {
	w, err := s.app.Svc.Workspace(ctx, s.p, id)
	if err != nil {
		return view.Workspace{}, viewErr(err)
	}
	return s.workspace(ctx, w), nil
}

func summary(x store.IdeaIndex, restricted bool) view.IdeaSummary {
	return view.IdeaSummary{ID: x.IdeaID, Title: x.Title, Slug: x.Slug, Summary: x.Summary, Status: view.Status(x.Status),
		Tags: x.Tags, UpdatedAt: x.UpdatedAt, OpenQuestions: x.OpenQuestions, Documents: x.Documents, Restricted: restricted}
}

func (s *source) Dashboard(ctx context.Context, wsID string) (view.Dashboard, error) {
	d, err := s.app.Svc.Dashboard(ctx, s.p, wsID)
	if err != nil {
		return view.Dashboard{}, viewErr(err)
	}
	out := view.Dashboard{StatusCounts: map[view.Status]int{}}
	for st, n := range d.StatusCounts {
		out.StatusCounts[view.Status(st)] = n
	}
	for _, r := range d.Recent {
		out.Recent = append(out.Recent, summary(r.IdeaIndex, r.Restricted))
	}
	for _, q := range d.OpenQuestions {
		out.OpenQuestions = append(out.OpenQuestions, view.QuestionRef{Idea: summary(q.Idea, false), Entry: entry(q.Entry)})
	}
	for _, a := range d.Activity {
		out.Activity = append(out.Activity, view.Activity{Idea: summary(a.Idea, false), Commit: s.commit(ctx, wsID, a.Idea.IdeaID, a.Commit, false)})
	}
	return out, nil
}

func (s *source) Ideas(ctx context.Context, wsID string, q view.IdeaQuery) (view.IdeaPage, error) {
	size := q.PageSize
	if size <= 0 {
		size = 20
	}
	page := max(q.Page, 1)
	list, err := s.app.Svc.ListIdeas(ctx, s.p, wsID, service.ListQuery{Text: q.Text, Status: domain.Status(q.Status), Tag: q.Tag,
		Sort: q.Sort, IncludeInactive: q.IncludeInactive, Offset: (page - 1) * size, Limit: size})
	if err != nil {
		return view.IdeaPage{}, viewErr(err)
	}
	out := view.IdeaPage{Total: list.Total, Page: page, Pages: max(1, (list.Total+size-1)/size), Tags: list.Tags, IndexStale: list.Stale}
	for _, it := range list.Items {
		out.Items = append(out.Items, view.SearchHit{IdeaSummary: summary(it.IdeaIndex, it.Restricted), Snippet: it.Snippet, Path: it.MatchPath})
	}
	return out, nil
}

func entry(e domain.Entry) view.Entry {
	v := view.Entry{ID: e.ID, Type: e.Kind, Title: e.Title, Status: e.Status, Date: e.Date, Path: e.Path, DecidedBy: e.DecidedBy, Summary: e.Summary}
	for _, ev := range e.Evidence {
		v.Evidence = append(v.Evidence, view.Evidence{Type: ev.Type, Ref: ev.Ref, Note: ev.Note})
	}
	return v
}

// commit converts history entries; stats are computed from the diff when
// withStats is set (history and changeset pages).
func (s *source) commit(ctx context.Context, wsID, ideaID string, c gitrepo.CommitInfo, withStats bool) view.Commit {
	v := view.Commit{ID: c.Hash, Parent: c.Parent, Message: c.Message, Author: c.Author.Name, Time: c.Author.When}
	if !s.app.Svc.CommitVerified(ctx, ideaID, c.Trailers["Operation-Id"]) {
		v.Imported = true // trailers of imported history are not trusted
	} else {
		if s.app.Svc.AuthorDeleted(ctx, c.Trailers["User-Id"]) {
			v.Author, v.AuthorDeleted = "", true
		}
		if id := c.Trailers["Client-Id"]; id != "" {
			v.Client = s.app.OAuth.ClientName(ctx, id)
		}
		v.Model = strings.TrimSuffix(c.Trailers["Model"], " (unverified)")
	}
	if withStats {
		if diff, err := s.app.Repos.Diff(wsID, ideaID, "", c.Hash); err == nil {
			v.Files = len(diff)
			for _, d := range diff {
				_, ins, del := textdiff.Diff(string(d.Old), string(d.New), 0)
				v.Insertions += ins
				v.Deletions += del
			}
		}
	}
	return v
}

// tree builds the document tree. Titles come from the search index when it
// is current for this commit, so a page view does not read every file.
func (s *source) tree(ctx context.Context, wsID, ideaID, commit string, entries []gitrepo.Entry) []view.TreeEntry {
	titles := s.app.Svc.DocumentTitles(ctx, s.p, wsID, ideaID, commit)
	out := make([]view.TreeEntry, 0, len(entries))
	for _, e := range entries {
		title, ok := titles[e.Path]
		if !ok || title == "" {
			title = e.Path
			if raw, _, err := s.app.Repos.ReadFile(wsID, ideaID, commit, e.Path); err == nil {
				title = domain.DocumentTitle(e.Path, string(raw))
			}
		}
		out = append(out, view.TreeEntry{Path: e.Path, Title: title, Size: e.Size, Kind: domain.KindOf(e.Path)})
	}
	order := map[string]int{domain.KindMetadata: 0, domain.KindDocument: 1, domain.KindDecision: 2, domain.KindQuestion: 3, domain.KindProgress: 4}
	sortStable(out, func(a, b view.TreeEntry) bool {
		if (a.Path == "README.md") != (b.Path == "README.md") {
			return a.Path == "README.md"
		}
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		return a.Path < b.Path
	})
	return out
}

func sortStable[T any](s []T, less func(a, b T) bool) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && less(s[j], s[j-1]); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func (s *source) Idea(ctx context.Context, wsID, ideaID string) (view.IdeaDetail, error) {
	d, err := s.app.Svc.Idea(ctx, s.p, wsID, ideaID)
	if err != nil {
		return view.IdeaDetail{}, viewErr(err)
	}
	out := view.IdeaDetail{IdeaSummary: summary(d.Summary.IdeaIndex, d.Summary.Restricted), Head: d.Head,
		Tree: s.tree(ctx, wsID, ideaID, d.Head, d.Tree), LastCommit: s.commit(ctx, wsID, ideaID, d.LastCommit, true), CommitCount: d.CommitCount}
	if d.Meta != nil {
		out.CreatedAt = d.Meta.CreatedAt
	}
	for _, e := range d.Decisions {
		out.Decisions = append(out.Decisions, entry(e))
	}
	for _, e := range d.Questions {
		out.Questions = append(out.Questions, entry(e))
	}
	if d.Progress != nil {
		e := entry(*d.Progress)
		out.LastProgress = &e
	}
	for _, r := range d.Relations {
		out.Relations = append(out.Relations, view.Relation{Type: r.Type, Incoming: r.Incoming, Target: summary(r.Target, false)})
	}
	return out, nil
}

func (s *source) ideaSummary(ctx context.Context, wsID, ideaID string) (view.IdeaSummary, error) {
	d, err := s.app.Svc.Idea(ctx, s.p, wsID, ideaID)
	if err != nil {
		return view.IdeaSummary{}, viewErr(err)
	}
	return summary(d.Summary.IdeaIndex, d.Summary.Restricted), nil
}

func (s *source) Document(ctx context.Context, wsID, ideaID, path, commit string) (view.Document, error) {
	doc, err := s.app.Svc.Document(ctx, s.p, wsID, ideaID, path, commit)
	if err != nil {
		return view.Document{}, viewErr(err)
	}
	sum, err := s.ideaSummary(ctx, wsID, ideaID)
	if err != nil {
		return view.Document{}, err
	}
	return view.Document{Idea: sum, Path: doc.Path, Title: domain.DocumentTitle(doc.Path, doc.Content), Commit: doc.Commit,
		Historical: doc.Historical, Raw: doc.Content, Size: int64(len(doc.Content)), Tree: s.tree(ctx, wsID, ideaID, doc.Commit, doc.Tree)}, nil
}

func (s *source) History(ctx context.Context, wsID, ideaID string, q view.HistoryQuery) (view.HistoryPage, error) {
	size, page := max(q.PageSize, 1), max(q.Page, 1)
	// One more than needed tells whether another page exists.
	log, err := s.app.Svc.History(ctx, s.p, wsID, ideaID, q.Path, page*size+1)
	if err != nil {
		return view.HistoryPage{}, viewErr(err)
	}
	out := view.HistoryPage{Page: page, Commits: []view.Commit{}}
	from := min((page-1)*size, len(log))
	to := min(from+size, len(log))
	out.HasMore = len(log) > to
	for _, c := range log[from:to] {
		out.Commits = append(out.Commits, s.commit(ctx, wsID, ideaID, c, true)) // stats only for this page
	}
	return out, nil
}

func (s *source) Changeset(ctx context.Context, wsID, ideaID, commit string) (view.Changeset, error) {
	ci, diff, err := s.app.Svc.Changeset(ctx, s.p, wsID, ideaID, commit)
	if err != nil {
		return view.Changeset{}, viewErr(err)
	}
	sum, err := s.ideaSummary(ctx, wsID, ideaID)
	if err != nil {
		return view.Changeset{}, err
	}
	out := view.Changeset{Idea: sum, Commit: s.commit(ctx, wsID, ideaID, *ci, true)}
	for _, d := range diff {
		fd := view.FileDiff{Path: d.Path, Change: d.Change}
		fd.Hunks, fd.Insertions, fd.Deletions = textdiff.Diff(string(d.Old), string(d.New), 3)
		out.Files = append(out.Files, fd)
	}
	return out, nil
}

func (s *source) Entries(ctx context.Context, wsID, ideaID, kind string) ([]view.Entry, error) {
	es, err := s.app.Svc.Entries(ctx, s.p, wsID, ideaID, kind)
	if err != nil {
		return nil, viewErr(err)
	}
	out := make([]view.Entry, 0, len(es))
	for _, e := range es {
		out = append(out, entry(e))
	}
	return out, nil
}

func (s *source) WorkspaceSettings(ctx context.Context, wsID string) (view.WorkspaceSettings, error) {
	w, err := s.Workspace(ctx, wsID)
	if err != nil {
		return view.WorkspaceSettings{}, err
	}
	out := view.WorkspaceSettings{Workspace: w}
	members, err := s.app.Svc.Members(ctx, s.p, wsID)
	if err != nil {
		return out, viewErr(err)
	}
	for _, m := range members {
		st, _ := s.app.Svc.MFAStatus(ctx, m.User.ID)
		out.Members = append(out.Members, view.Member{UserID: m.User.ID, Name: m.User.Name, Email: m.User.Email, Role: m.Role,
			JoinedAt: m.JoinedAt, MFA: st.Enabled})
	}
	if invs, err := s.app.Svc.Invitations(ctx, s.p, wsID); err == nil {
		for _, i := range invs {
			out.Invitations = append(out.Invitations, view.Invitation{ID: i.ID, Email: i.Email, Role: i.Role, InvitedBy: i.InviterName, ExpiresAt: i.ExpiresAt})
		}
	}
	list, err := s.app.Svc.ListIdeas(ctx, s.p, wsID, service.ListQuery{IncludeInactive: true, Limit: 1000})
	if err == nil {
		for _, it := range list.Items {
			if it.Restricted {
				out.Restricted = append(out.Restricted, summary(it.IdeaIndex, true))
			}
		}
	}
	return out, nil
}

func (s *source) Account(ctx context.Context) (view.Account, error) {
	u, err := s.CurrentUser(ctx)
	if err != nil {
		return view.Account{}, err
	}
	out := view.Account{User: u}
	if st, err := s.app.Svc.MFAStatus(ctx, u.ID); err == nil {
		out.User.MFAEnabled, out.RecoveryCodes, out.MFARequired = st.Enabled, st.RecoveryCodes, st.Required
	}
	sessions, err := s.app.Svc.Sessions(ctx, u.ID)
	if err != nil {
		return out, err
	}
	for _, x := range sessions {
		out.Sessions = append(out.Sessions, view.Session{ID: x.ID, Device: device(x.UserAgent), IP: x.IP, CreatedAt: x.CreatedAt,
			LastSeen: x.LastSeenAt, Current: x.ID == s.sess.ID})
	}
	grants, err := s.app.OAuth.UserGrants(ctx, u.ID)
	if err != nil {
		return out, err
	}
	names := map[string]string{}
	if ws, err := s.app.Svc.Workspaces(ctx, s.p); err == nil {
		for _, w := range ws {
			names[w.ID] = w.Name
		}
	}
	for _, g := range grants {
		vg := view.Grant{ID: g.ID, Client: g.ClientName, ClientURI: g.ClientURI, Scopes: g.Scopes, CreatedAt: g.CreatedAt, LastUsed: g.LastUsedAt}
		if vg.ClientURI == "" {
			vg.ClientURI = g.ClientID
		}
		if vg.LastUsed.IsZero() {
			vg.LastUsed = g.CreatedAt
		}
		for _, id := range g.Workspaces {
			if n, ok := names[id]; ok {
				vg.Workspaces = append(vg.Workspaces, n)
			}
		}
		out.Grants = append(out.Grants, vg)
	}
	return out, nil
}

// device turns a user agent into a short label like "Firefox on Linux".
func device(ua string) string {
	browser, osName := "Browser", ""
	switch {
	case strings.Contains(ua, "Firefox/"):
		browser = "Firefox"
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "Chrome/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	case ua == "":
		return "–"
	}
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		osName = "iOS"
	case strings.Contains(ua, "Android"):
		osName = "Android"
	case strings.Contains(ua, "Mac OS X"):
		osName = "macOS"
	case strings.Contains(ua, "Windows"):
		osName = "Windows"
	case strings.Contains(ua, "Linux"):
		osName = "Linux"
	}
	if osName == "" {
		return browser
	}
	return browser + " · " + osName
}

func (s *source) Admin(ctx context.Context) (view.Admin, error) {
	o, err := s.app.Svc.AdminOverview(ctx, s.p.UserID)
	if err != nil {
		return view.Admin{}, viewErr(err)
	}
	out := view.Admin{Version: s.app.Version, RegistrationMode: string(s.app.Cfg.RegistrationMode), MFARequired: string(s.app.Cfg.MFARequired),
		Uptime: time.Since(s.app.Started), Repositories: o.Repositories, StaleIndexes: o.StaleIndexes, Quarantined: o.Quarantined,
		DiskUsed: o.DiskUsed, DiskFree: o.DiskFree}
	out.Self = s.p.UserID
	out.LastBackup = s.app.lastBackup()
	if dels, err := s.app.Svc.PendingDeletions(ctx, s.p.UserID); err == nil {
		for _, d := range dels {
			out.Deletions = append(out.Deletions, view.PendingDeletion{ID: d.ID, Kind: d.Kind, Label: d.Label, RequestedAt: d.RequestedAt, PurgeAfter: d.PurgeAfter})
		}
		out.PendingDeletions = len(out.Deletions)
	}
	for _, a := range o.Suspicious {
		out.Suspicious = append(out.Suspicious, view.Suspicious{Account: a.Account, Kind: a.Kind, Failures: a.Failures, IPs: a.IPs, Last: a.Last})
	}
	for _, u := range o.Users {
		st, _ := s.app.Svc.MFAStatus(ctx, u.ID)
		out.Users = append(out.Users, view.AdminUser{User: view.User{ID: u.ID, Name: u.Name, Email: u.Email, InstanceAdm: u.InstanceRole == "admin", MFAEnabled: st.Enabled},
			Status: u.Status, Workspaces: u.Workspaces, CreatedAt: u.CreatedAt, LastLogin: u.LastLoginAt})
	}
	if invs, err := s.app.Svc.InstanceInvitations(ctx, s.p.UserID); err == nil {
		for _, i := range invs {
			out.Invitations = append(out.Invitations, view.Invitation{ID: i.ID, Email: i.Email, InvitedBy: i.InviterName, ExpiresAt: i.ExpiresAt})
		}
	}
	return out, nil
}

var _ view.Source = (*source)(nil)
