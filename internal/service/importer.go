package service

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"

	"gopensieve/internal/domain"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/storage/repopath"
	"gopensieve/internal/store"
)

// Import of whole ideas through the web interface (docs/en/operations.md, AC-10,
// AC-32): a GoPensieve export (idea bundle or workspace/account archive),
// any Git bundle, or a ZIP with Markdown files. Every imported idea gets a
// new UUID; idea.yaml records the origin. Imports use the same policy,
// quota and write admission as MCP writes.

// ImportRequest describes an uploaded file.
type ImportRequest struct {
	WorkspaceID string
	FileName    string
	File        *os.File // the upload, already limited to ImportMaxBytes
	Size        int64
	// Snapshot imports only the newest revision if the history is invalid.
	Snapshot bool
}

// ImportedIdea is one idea created by an import.
type ImportedIdea struct {
	IdeaID   string
	Title    string
	Snapshot bool
}

// ImportResult lists the created ideas and everything worth reporting.
type ImportResult struct {
	Ideas    []ImportedIdea
	Warnings []string
}

// Import creates ideas from an uploaded file.
func (s *Service) Import(ctx context.Context, userID string, r ImportRequest) (*ImportResult, error) {
	p := Session(userID)
	role, err := s.access(ctx, p, r.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if role == "viewer" {
		return nil, ErrForbidden
	}
	head := make([]byte, 16)
	n, _ := io.ReadFull(r.File, head)
	if _, err := r.File.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	head = head[:n]
	name := path.Base(strings.ReplaceAll(r.FileName, "\\", "/"))
	res := &ImportResult{}
	switch {
	case bytes.HasPrefix(head, []byte("# v2 git bundle")), bytes.HasPrefix(head, []byte("# v3 git bundle")):
		if err := s.checkIdeaSlots(ctx, r.WorkspaceID, 1); err != nil {
			return nil, err
		}
		idea, warns, err := s.importBundle(ctx, p, r.WorkspaceID, r.File, r.Size, name, r.Snapshot, nil)
		if err != nil {
			return nil, err
		}
		res.Ideas, res.Warnings = append(res.Ideas, idea), warns
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		zr, err := zip.NewReader(r.File, r.Size)
		if err != nil {
			return nil, invalid("the ZIP file cannot be read: %v", err)
		}
		if f := zipEntry(zr, "manifest.json"); f != nil {
			return s.importArchive(ctx, p, r, zr, f, name)
		}
		if err := s.checkIdeaSlots(ctx, r.WorkspaceID, 1); err != nil {
			return nil, err
		}
		idea, warns, err := s.importZip(ctx, p, r.WorkspaceID, zr, name)
		if err != nil {
			return nil, err
		}
		res.Ideas, res.Warnings = append(res.Ideas, idea), warns
	default:
		return nil, invalid("unsupported file: upload a Git bundle (.bundle) or a ZIP archive")
	}
	return res, nil
}

// checkIdeaSlots fails early if n more ideas do not fit the workspace quota.
// Each idea is checked again when it is created.
func (s *Service) checkIdeaSlots(ctx context.Context, workspaceID string, n int) error {
	w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return ErrNotFound
	}
	max := int64(s.opt.DefaultMaxIdeas)
	if w.MaxIdeas.Valid {
		max = w.MaxIdeas.Int64
	}
	have, err := s.st.CountIdeas(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return err
	}
	if int64(have+n) > max {
		return fmt.Errorf("%w: the workspace has %d of %d ideas; %d more do not fit", ErrLimitExceeded, have, max, n)
	}
	return nil
}

func zipEntry(zr *zip.Reader, name string) *zip.File {
	for _, f := range zr.File {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// importArchive imports every idea of a GoPensieve workspace or account
// archive. Relations between the imported ideas are restored with the new
// IDs in a second commit. If one idea fails, the ideas already created by
// this import are removed again, so nothing is left behind.
func (s *Service) importArchive(ctx context.Context, p Principal, r ImportRequest, zr *zip.Reader, mf *zip.File, name string) (*ImportResult, error) {
	var m Manifest
	rc, err := mf.Open()
	if err != nil {
		return nil, invalid("manifest.json cannot be read")
	}
	err = json.NewDecoder(io.LimitReader(rc, 4<<20)).Decode(&m)
	rc.Close()
	if err != nil || m.Format != ExportFormat {
		return nil, invalid("manifest.json is not a GoPensieve export manifest")
	}
	var ideas []ManifestIdea
	for _, w := range m.Workspaces {
		ideas = append(ideas, w.Ideas...)
	}
	if len(ideas) == 0 {
		return nil, invalid("the archive contains no ideas")
	}
	if err := s.checkIdeaSlots(ctx, r.WorkspaceID, len(ideas)); err != nil {
		return nil, err
	}
	res := &ImportResult{}
	idMap := map[string]string{}
	pending := map[string][]domain.Relation{} // new id → relations with old targets
	rollback := func() {
		for _, x := range res.Ideas {
			s.removeImported(ctx, r.WorkspaceID, x.IdeaID)
		}
	}
	for _, mi := range ideas {
		f := zipEntry(zr, mi.File)
		if f == nil {
			rollback()
			return nil, invalid("the archive misses %s", mi.File)
		}
		if f.UncompressedSize64 > uint64(s.opt.ImportMaxBytes) {
			rollback()
			return nil, fmt.Errorf("%w: %s is larger than the import limit", ErrLimitExceeded, mi.File)
		}
		rc, err := f.Open()
		if err != nil {
			rollback()
			return nil, invalid("%s cannot be read", mi.File)
		}
		rels := map[string][]domain.Relation{}
		idea, warns, err := s.importBundle(ctx, p, r.WorkspaceID, rc, int64(f.UncompressedSize64), name+"/"+mi.File, r.Snapshot, rels)
		rc.Close()
		if err != nil {
			rollback()
			return nil, fmt.Errorf("%s: %w", mi.Title, err)
		}
		if mi.ID != "" {
			idMap[mi.ID] = idea.IdeaID
		}
		pending[idea.IdeaID] = rels[idea.IdeaID]
		res.Ideas = append(res.Ideas, idea)
		res.Warnings = append(res.Warnings, warns...)
	}
	// Restore relations between the imported ideas with their new IDs.
	ids := make([]string, 0, len(pending))
	for id := range pending {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		var add []domain.Relation
		for _, rel := range pending[id] {
			if nt, ok := idMap[rel.Target]; ok {
				add = append(add, domain.Relation{Type: rel.Type, Target: nt})
			} else {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s: relation %s to %s removed, the target is not part of the archive", titleOf(res, id), rel.Type, rel.Target))
			}
		}
		if len(add) == 0 {
			continue
		}
		if err := s.addImportedRelations(ctx, p, r.WorkspaceID, id, add); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: relations could not be restored: %v", titleOf(res, id), err))
		}
	}
	return res, nil
}

func titleOf(res *ImportResult, id string) string {
	for _, x := range res.Ideas {
		if x.IdeaID == id {
			return x.Title
		}
	}
	return id
}

// importBundle imports one Git bundle as a new idea. If rels is not nil,
// relations of the source are not checked but returned there (archive
// import); otherwise relations to ideas that are not readable in the target
// workspace are removed with a warning.
func (s *Service) importBundle(ctx context.Context, p Principal, workspaceID string, rd io.Reader, size int64, src string, snapshot bool,
	rels map[string][]domain.Relation) (ImportedIdea, []string, error) {
	id := domain.NewID()
	var warns []string
	var title string
	opID := domain.NewID()
	sig, err := s.signature(ctx, p.UserID)
	if err != nil {
		return ImportedIdea{}, nil, err
	}
	tr := trailers(opID, p, "")
	prepare := func(files map[string][]byte) (*gitrepo.CommitRequest, error) {
		changes, t, w, rr, err := s.prepareImport(ctx, p, workspaceID, id, files, src, rels != nil)
		if err != nil {
			return nil, err
		}
		title, warns = t, w
		if rels != nil {
			rels[id] = rr
		}
		return &gitrepo.CommitRequest{Message: "Import from " + src, Author: sig, Trailers: tr, Changes: changes,
			Validate: func(all map[string][]byte) error { return s.validateTree(ctx, p, workspaceID, id, all, nil) }}, nil
	}
	var res gitrepo.Result
	var snap bool
	err = s.importIdea(ctx, p, workspaceID, id, opID, writeEstimate(int(size), 0), func() error {
		var err error
		res, snap, err = s.repos.ImportBundle(workspaceID, id, bufio.NewReader(rd), gitrepo.ImportOptions{
			MaxBytes: s.opt.ImportMaxBytes, MaxFileBytes: int64(s.opt.Limits.MaxFileBytes), MaxFiles: s.opt.Quota.IdeaMaxFiles,
			Snapshot:       snapshot,
			SnapshotCommit: gitrepo.CommitRequest{Message: "Import snapshot of " + src + " (history not importable)", Author: sig, Trailers: tr},
			Prepare:        prepare,
		})
		return err
	}, &res)
	if err != nil {
		return ImportedIdea{}, nil, err
	}
	if snap {
		warns = append([]string{"the history could not be imported; only the newest revision was imported as one commit"}, warns...)
	}
	return ImportedIdea{IdeaID: id, Title: title, Snapshot: snap}, warns, nil
}

// importZip imports a ZIP with Markdown files as a new idea (one commit).
func (s *Service) importZip(ctx context.Context, p Principal, workspaceID string, zr *zip.Reader, src string) (ImportedIdea, []string, error) {
	files, warns, err := s.readZip(zr)
	if err != nil {
		return ImportedIdea{}, nil, err
	}
	id := domain.NewID()
	opID := domain.NewID()
	sig, err := s.signature(ctx, p.UserID)
	if err != nil {
		return ImportedIdea{}, nil, err
	}
	extra, title, w, _, err := s.prepareImport(ctx, p, workspaceID, id, files, src, false)
	if err != nil {
		return ImportedIdea{}, nil, translate(err)
	}
	warns = append(warns, w...)
	for _, c := range extra {
		files[c.Path] = c.Content
	}
	var changes []gitrepo.Change
	total := 0
	for _, pth := range sortedPaths(files) {
		changes = append(changes, gitrepo.Change{Path: pth, Op: gitrepo.OpCreate, Content: files[pth]})
		total += len(files[pth])
	}
	var res gitrepo.Result
	err = s.importIdea(ctx, p, workspaceID, id, opID, writeEstimate(total, len(changes)), func() error {
		var err error
		res, err = s.repos.Create(workspaceID, id, gitrepo.CommitRequest{Message: "Import from " + src, Author: sig,
			Trailers: trailers(opID, p, ""), Changes: changes,
			Validate: func(all map[string][]byte) error { return s.validateTree(ctx, p, workspaceID, id, all, nil) }})
		return err
	}, &res)
	if err != nil {
		return ImportedIdea{}, nil, err
	}
	return ImportedIdea{IdeaID: id, Title: title}, warns, nil
}

// importIdea registers the idea, runs write under the write admission and
// the permission lock, and activates and indexes the idea. On error the
// registration is removed and nothing is left behind.
func (s *Service) importIdea(ctx context.Context, p Principal, workspaceID, id, opID string, estimate int64, write func() error, res *gitrepo.Result) error {
	slot, err := s.admitWrite(ctx, p, workspaceID, estimate, false)
	if err != nil {
		return err
	}
	created := ""
	defer func() { slot.done(created) }()
	unlock := s.workspaceLock(workspaceID)
	defer unlock()
	if err := s.checkIdeaQuota(ctx, workspaceID); err != nil {
		return err
	}
	op := &store.Operation{ID: opID, WorkspaceID: workspaceID, IdeaID: id, ActorUserID: p.UserID, Kind: "idea_import",
		PayloadHash: payloadHash(id), CreatedAt: s.now()}
	if _, err := s.st.BeginOperation(ctx, op); err != nil {
		return err
	}
	rec := &store.IdeaRecord{ID: id, WorkspaceID: workspaceID, CreatedBy: p.UserID, CreatedAt: s.now()}
	if err := s.st.ReserveIdea(ctx, s.st.DB.W, rec); err != nil {
		_ = s.st.DeleteOperation(ctx, opID)
		return err
	}
	s.policyMu.RLock()
	err = func() error {
		// Re-check the permission right before publishing (docs/en/storage.md).
		if role, err := s.access(ctx, p, workspaceID); err != nil || role == "viewer" {
			return ErrForbidden
		}
		return write()
	}()
	s.policyMu.RUnlock()
	if err != nil {
		_ = s.st.DeleteIdeaRecord(ctx, s.st.DB.W, id)
		_ = s.st.DeleteOperation(ctx, opID)
		return translate(err)
	}
	created = id
	if err := s.st.SetIdeaStatus(ctx, s.st.DB.W, id, "active"); err != nil {
		s.log.Error("activate imported idea", "idea", id, "err", err)
	}
	rec.Status = "active"
	s.finish(ctx, opID, rec, resultFrom(id, *res))
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: p.UserID, Action: "idea.import", WorkspaceID: workspaceID, Target: id,
		Result: "ok", CommitID: res.Commit})
	return nil
}

// removeImported deletes an idea created by a failed archive import.
func (s *Service) removeImported(ctx context.Context, workspaceID, id string) {
	if dir, err := s.repos.Path(workspaceID, id); err == nil {
		_ = os.RemoveAll(dir)
	}
	_, _ = s.st.DB.W.ExecContext(ctx, `DELETE FROM documents_index WHERE idea_id = ?`, id)
	_, _ = s.st.DB.W.ExecContext(ctx, `DELETE FROM relations_index WHERE source_id = ?`, id)
	_, _ = s.st.DB.W.ExecContext(ctx, `DELETE FROM ideas_index WHERE idea_id = ?`, id)
	_, _ = s.st.DB.W.ExecContext(ctx, `DELETE FROM operations WHERE idea_id = ?`, id)
	_ = s.st.DeleteIdeaRecord(ctx, s.st.DB.W, id)
	s.usage.mu.Lock()
	s.usage.dropIdea(id)
	s.usage.mu.Unlock()
}

// addImportedRelations adds relations to a freshly imported idea.
func (s *Service) addImportedRelations(ctx context.Context, p Principal, workspaceID, id string, add []domain.Relation) error {
	head, err := s.repos.Head(workspaceID, id)
	if err != nil {
		return err
	}
	raw, _, err := s.repos.ReadFile(workspaceID, id, head, domain.MetadataFile)
	if err != nil {
		return err
	}
	meta, err := domain.ParseIdea(raw)
	if err != nil {
		return err
	}
	meta.Relations = append(meta.Relations, add...)
	yml, err := meta.Marshal()
	if err != nil {
		return err
	}
	sig, err := s.signature(ctx, p.UserID)
	if err != nil {
		return err
	}
	slot, err := s.admitWrite(ctx, p, workspaceID, writeEstimate(len(yml), 1), false)
	if err != nil {
		return err
	}
	defer slot.done(id)
	opID := domain.NewID()
	s.policyMu.RLock()
	r, err := s.repos.Commit(workspaceID, id, gitrepo.CommitRequest{Base: head, Message: "Restore relations after import", Author: sig,
		Trailers: trailers(opID, p, ""), Changes: []gitrepo.Change{{Path: domain.MetadataFile, Op: gitrepo.OpUpdate, Content: yml}},
		Validate: func(all map[string][]byte) error { return s.validateTree(ctx, p, workspaceID, id, all, nil) }})
	s.policyMu.RUnlock()
	if err != nil {
		return translate(err)
	}
	if rec, err := s.st.Idea(ctx, s.st.DB.R, workspaceID, id); err == nil {
		if err := s.Index(ctx, rec); err != nil {
			s.log.Error("index after import", "idea", id, "err", err)
		}
	}
	_ = r
	return nil
}

// prepareImport builds the import commit: a new idea.yaml with the new ID
// and the origin, and README.md if it is missing. Structured documents with
// invalid frontmatter are reported, never changed (docs/en/operations.md). With
// deferRelations, the source relations are returned instead of checked.
func (s *Service) prepareImport(ctx context.Context, p Principal, workspaceID, id string, files map[string][]byte, src string,
	deferRelations bool) ([]gitrepo.Change, string, []string, []domain.Relation, error) {
	var warns []string
	var meta *domain.Idea
	var deferred []domain.Relation
	raw, hasMeta := files[domain.MetadataFile]
	if hasMeta {
		m, err := domain.ParseIdea(raw)
		if err != nil {
			warns = append(warns, "idea.yaml was not valid and was created again: "+err.Error())
		} else {
			meta = m
		}
	}
	if meta == nil {
		title := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(src, ".zip"), ".bundle"), ".git")
		if t := readmeTitle(files["README.md"]); t != "" {
			title = t
		}
		if r := []rune(title); len(r) > 200 {
			title = string(r[:200])
		}
		meta = &domain.Idea{SchemaVersion: domain.SchemaVersion, Title: strings.TrimSpace(title), Status: domain.StatusIdea,
			CreatedAt: s.now().UTC().Truncate(1e9), Tags: []string{}, Relations: []domain.Relation{}}
		if meta.Title == "" {
			meta.Title = "Imported idea"
		}
		meta.Slug = domain.Slugify(meta.Title)
	} else {
		if domain.ValidID(meta.ID) {
			meta.ImportedFrom = meta.ID
		}
		var keep []domain.Relation
		for _, r := range meta.Relations {
			if deferRelations {
				deferred = append(deferred, r)
				continue
			}
			if _, err := s.ideaFor(ctx, p, workspaceID, r.Target); err == nil {
				keep = append(keep, r)
			} else {
				warns = append(warns, fmt.Sprintf("relation %s to %s removed: the target is not in this workspace", r.Type, r.Target))
			}
		}
		meta.Relations = keep
		if meta.Relations == nil {
			meta.Relations = []domain.Relation{}
		}
	}
	meta.ID = id
	if err := meta.Validate(); err != nil {
		return nil, "", nil, nil, err
	}
	yml, err := meta.Marshal()
	if err != nil {
		return nil, "", nil, nil, err
	}
	op := gitrepo.OpCreate
	if hasMeta {
		op = gitrepo.OpUpdate
	}
	changes := []gitrepo.Change{{Path: domain.MetadataFile, Op: op, Content: yml}}
	if _, ok := files["README.md"]; !ok {
		changes = append(changes, gitrepo.Change{Path: "README.md", Op: gitrepo.OpCreate,
			Content: []byte("# " + meta.Title + "\n\n" + meta.Summary + "\n")})
		warns = append(warns, "README.md was missing and was created")
	}
	for _, pth := range sortedPaths(files) {
		kind := domain.KindOf(pth)
		if kind != domain.KindDecision && kind != domain.KindQuestion && kind != domain.KindProgress {
			continue
		}
		if err := domain.ValidateStructured(pth, string(files[pth])); err != nil {
			warns = append(warns, fmt.Sprintf("%s: %v (left unchanged)", pth, err))
		}
	}
	return changes, meta.Title, warns, deferred, nil
}

func readmeTitle(b []byte) string {
	for _, line := range strings.Split(string(b), "\n") {
		if t, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok {
			return strings.TrimSpace(t)
		}
	}
	return ""
}

func sortedPaths(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// readZip reads the Markdown files of a ZIP within the limits. A single
// top-level directory is removed. Symlinks reject the archive; files that
// GoPensieve cannot store (images, hidden files) are skipped with a warning.
func (s *Service) readZip(zr *zip.Reader) (map[string][]byte, []string, error) {
	var entries []*zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, nil, invalid("the archive contains a symbolic link (%s)", f.Name)
		}
		if !f.Mode().IsRegular() {
			return nil, nil, invalid("the archive contains a special file (%s)", f.Name)
		}
		entries = append(entries, f)
	}
	if len(entries) == 0 {
		return nil, nil, invalid("the archive contains no files")
	}
	prefix := ""
	if first, _, ok := strings.Cut(entries[0].Name, "/"); ok {
		prefix = first + "/"
		for _, f := range entries {
			if !strings.HasPrefix(f.Name, prefix) {
				prefix = ""
				break
			}
		}
	}
	files := map[string][]byte{}
	var warns []string
	var total int64
	skipped := 0
	for _, f := range entries {
		name := strings.TrimPrefix(f.Name, prefix)
		clean, err := repopath.Clean(name)
		if err != nil {
			if path.Base(name) != ".DS_Store" {
				skipped++
				if skipped <= 20 {
					warns = append(warns, fmt.Sprintf("%s skipped: %v", name, errors.Unwrap(err)))
				}
			}
			continue
		}
		if len(files) >= s.opt.Quota.IdeaMaxFiles {
			return nil, nil, fmt.Errorf("%w: the archive has more than %d files", ErrLimitExceeded, s.opt.Quota.IdeaMaxFiles)
		}
		max := int64(s.opt.Limits.MaxFileBytes)
		if f.UncompressedSize64 > uint64(max) {
			return nil, nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrLimitExceeded, name, max)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, nil, invalid("%s cannot be read", name)
		}
		b, err := io.ReadAll(io.LimitReader(rc, max+1)) // the header size may lie
		rc.Close()
		if err != nil {
			return nil, nil, invalid("%s cannot be read: %v", name, err)
		}
		if int64(len(b)) > max {
			return nil, nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrLimitExceeded, name, max)
		}
		if total += int64(len(b)); total > s.opt.ImportMaxBytes {
			return nil, nil, fmt.Errorf("%w: the archive is larger than %d bytes when unpacked", ErrLimitExceeded, s.opt.ImportMaxBytes)
		}
		if _, dup := files[clean]; dup {
			return nil, nil, invalid("%s appears twice", clean)
		}
		files[clean] = b
	}
	if skipped > 20 {
		warns = append(warns, fmt.Sprintf("%d more files skipped", skipped-20))
	}
	if len(files) == 0 {
		return nil, nil, invalid("the archive contains no Markdown files")
	}
	return files, warns, nil
}
