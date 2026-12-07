package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopensieve/internal/domain"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/store"
)

// Index rebuilds the search index of one idea from its head commit. Git is
// the source of all indexed data (docs/en/storage.md).
func (s *Service) Index(ctx context.Context, rec *store.IdeaRecord) error {
	tree, head, err := s.repos.Tree(rec.WorkspaceID, rec.ID, "")
	if err != nil {
		return err
	}
	log, err := s.repos.Log(rec.WorkspaceID, rec.ID, "", 1)
	if err != nil || len(log) == 0 {
		return errors.Join(err, errors.New("empty history"))
	}
	idx := store.IdeaIndex{IdeaID: rec.ID, WorkspaceID: rec.WorkspaceID, IndexedCommit: head, UpdatedAt: log[0].Author.When,
		Title: rec.ID, Slug: "idea", Status: string(domain.StatusIdea), Tags: []string{}}
	var docs []store.DocIndex
	var rels []store.RelIndex
	for _, e := range tree {
		raw, _, err := s.repos.ReadFile(rec.WorkspaceID, rec.ID, head, e.Path)
		if err != nil {
			return err
		}
		content := string(raw)
		if e.Path == domain.MetadataFile {
			// A broken idea.yaml (e.g. imported) still gets indexed with
			// fallbacks instead of disappearing from the overview.
			if m, err := domain.ParseIdea(raw); err == nil || m != nil {
				if m.Title != "" {
					idx.Title = m.Title
				}
				idx.Slug, idx.Summary, idx.Status, idx.Tags = m.Slug, m.Summary, string(m.Status), m.Tags
				for _, r := range m.Relations {
					rels = append(rels, store.RelIndex{Target: r.Target, Type: string(r.Type)})
				}
				docs = append(docs, store.DocIndex{Path: e.Path, Title: m.Title, Body: m.Title + "\n" + m.Summary + "\n" + strings.Join(m.Tags, " ")})
			}
			continue
		}
		idx.Documents++
		kind := domain.KindOf(e.Path)
		if kind == domain.KindQuestion && domain.ParseEntry(e.Path, content).Status == "open" {
			idx.OpenQuestions++
		}
		_, body := domain.SplitFrontmatter(content)
		docs = append(docs, store.DocIndex{Path: e.Path, Title: domain.DocumentTitle(e.Path, content), Body: body})
	}
	if idx.Tags == nil {
		idx.Tags = []string{}
	}
	return s.st.ReplaceIndex(ctx, idx, docs, rels)
}

// RecoveryReport summarizes startup recovery and reconciliation.
type RecoveryReport struct {
	OperationsCommitted int
	OperationsFailed    int
	IdeasActivated      int
	IdeasRemoved        int
	Reindexed           int
	Quarantined         int
	Errors              int
}

// Recover finishes operations interrupted by a crash and reconciles the
// index with Git (docs/en/storage.md; AC-05, AC-06, AC-13). It must run before
// the server accepts requests.
func (s *Service) Recover(ctx context.Context) (RecoveryReport, error) {
	var rep RecoveryReport
	// 0. Leftovers of interrupted imports and purges; deletions recorded in
	// the journal file but missing in the database (restore, AC-24).
	if s.opt.TempDir != "" {
		cleanTemp(s.opt.TempDir)
	}
	if n, err := s.SyncJournal(ctx); err != nil {
		return rep, fmt.Errorf("deletion journal: %w", err)
	} else if n > 0 {
		s.log.Warn("deletions from the journal file applied again (restored backup?)", "entries", n)
	}
	// 1. Ideas whose creation was interrupted.
	creating, err := s.st.IdeasByStatus(ctx, "creating")
	if err != nil {
		return rep, err
	}
	for _, rec := range creating {
		if _, err := s.repos.Head(rec.WorkspaceID, rec.ID); err == nil {
			if err := s.st.SetIdeaStatus(ctx, s.st.DB.W, rec.ID, "active"); err == nil {
				rep.IdeasActivated++
			}
		} else if errors.Is(err, gitrepo.ErrNotFound) {
			if err := s.st.DeleteIdeaRecord(ctx, s.st.DB.W, rec.ID); err == nil {
				rep.IdeasRemoved++
			}
		}
	}
	// 2. Operations without a recorded outcome: find their commit by the
	// Operation-Id trailer.
	pending, err := s.st.PendingOperations(ctx)
	if err != nil {
		return rep, err
	}
	for _, op := range pending {
		commit := ""
		if op.IdeaID != "" {
			if log, err := s.repos.Log(op.WorkspaceID, op.IdeaID, "", 50); err == nil {
				for _, c := range log {
					if c.Trailers["Operation-Id"] == op.ID {
						commit = c.Hash
						break
					}
				}
			}
		}
		if commit == "" {
			_ = s.st.FinishOperation(ctx, op.ID, "failed", "", "", "interrupted before publishing; nothing was changed")
			rep.OperationsFailed++
			continue
		}
		res := WriteResult{Committed: true, IdeaID: op.IdeaID, Commit: commit}
		if d, err := s.repos.Log(op.WorkspaceID, op.IdeaID, "", 0); err == nil {
			for _, c := range d {
				if c.Hash == commit {
					res.ParentCommit = c.Parent
				}
			}
		}
		b, _ := json.Marshal(res)
		_ = s.st.FinishOperation(ctx, op.ID, "committed", commit, string(b), "")
		rep.OperationsCommitted++
	}
	// 3. Reindex everything whose index is behind Git.
	n, errs := s.Reconcile(ctx)
	rep.Reindexed, rep.Errors = n, errs
	// 4. Repositories on disk without registry entry.
	q, err := s.quarantineUnknown(ctx)
	rep.Quarantined = q
	if err != nil {
		return rep, err
	}
	s.log.Info("recovery finished", "operations_committed", rep.OperationsCommitted, "operations_failed", rep.OperationsFailed,
		"ideas_activated", rep.IdeasActivated, "ideas_removed", rep.IdeasRemoved, "reindexed", rep.Reindexed,
		"quarantined", rep.Quarantined, "errors", rep.Errors)
	return rep, nil
}

// Reconcile reindexes every active idea whose indexed commit differs from
// its head. It returns the number of reindexed ideas and errors.
func (s *Service) Reconcile(ctx context.Context) (int, int) {
	active, err := s.st.IdeasByStatus(ctx, "active")
	if err != nil {
		s.log.Error("reconcile: list ideas", "err", err)
		return 0, 1
	}
	done, errs := 0, 0
	for i := range active {
		rec := &active[i]
		head, err := s.repos.Head(rec.WorkspaceID, rec.ID)
		if err != nil {
			s.log.Error("reconcile: repository missing", "idea", rec.ID, "err", err)
			errs++
			continue
		}
		indexed, err := s.st.IndexedCommit(ctx, rec.ID)
		if err == nil && indexed == head {
			continue
		}
		if err := s.Index(ctx, rec); err != nil {
			s.log.Error("reconcile: index", "idea", rec.ID, "err", err)
			errs++
			continue
		}
		done++
	}
	return done, errs
}

// ReindexAll rebuilds the index of every active idea. Authorization data is
// never touched (AC-13, AC-25).
func (s *Service) ReindexAll(ctx context.Context) (int, int) {
	active, err := s.st.IdeasByStatus(ctx, "active")
	if err != nil {
		return 0, 1
	}
	done, errs := 0, 0
	for i := range active {
		if err := s.Index(ctx, &active[i]); err != nil {
			errs++
			continue
		}
		done++
	}
	return done, errs
}

// quarantineUnknown records repositories that exist on disk but not in the
// registry or in another workspace than registered. They are never imported
// automatically (docs/en/storage.md).
func (s *Service) quarantineUnknown(ctx context.Context) (int, error) {
	root := s.repos.Root()
	wss, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, w := range wss {
		if !w.IsDir() {
			continue
		}
		repos, err := os.ReadDir(filepath.Join(root, w.Name(), "repositories"))
		if err != nil {
			continue
		}
		for _, r := range repos {
			id, ok := strings.CutSuffix(r.Name(), ".git")
			rec, err := s.st.Idea(ctx, s.st.DB.R, w.Name(), id)
			if ok && err == nil && rec.Status != "deleting" {
				continue
			}
			rel := filepath.Join(w.Name(), "repositories", r.Name())
			if err := s.st.Quarantine(ctx, rel, "no registry entry for this workspace"); err == nil {
				s.log.Warn("unknown repository quarantined", "path", rel)
				n++
			}
		}
	}
	return n, nil
}
