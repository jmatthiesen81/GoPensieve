package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gopensieve/internal/domain"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/storage/repopath"
	"gopensieve/internal/store"
)

// FileChange is one file operation of a changeset (docs/en/mcp.md).
type FileChange struct {
	Path      string `json:"path"`
	Operation string `json:"operation"` // create | update | append | delete
	Content   string `json:"content,omitempty"`
}

// MetaPatch changes idea.yaml in a typed way; nil fields stay unchanged.
type MetaPatch struct {
	Title           *string           `json:"title,omitempty"`
	Summary         *string           `json:"summary,omitempty"`
	Status          *domain.Status    `json:"status,omitempty"`
	Tags            *[]string         `json:"tags,omitempty"`
	AddRelations    []domain.Relation `json:"add_relations,omitempty"`
	RemoveRelations []domain.Relation `json:"remove_relations,omitempty"`
}

// ChangesetRequest changes files and metadata of an idea atomically.
type ChangesetRequest struct {
	WorkspaceID    string       `json:"workspace_id"`
	IdeaID         string       `json:"idea_id"`
	BaseCommit     string       `json:"base_commit"`
	IdempotencyKey string       `json:"-"`
	Message        string       `json:"message"`
	Model          string       `json:"model,omitempty"` // reported by the client, not verified
	Changes        []FileChange `json:"changes,omitempty"`
	Meta           *MetaPatch   `json:"meta,omitempty"`
}

// CreateIdeaRequest creates an idea with idea.yaml and README.md.
type CreateIdeaRequest struct {
	WorkspaceID    string        `json:"workspace_id"`
	Title          string        `json:"title"`
	Summary        string        `json:"summary"`
	Status         domain.Status `json:"status,omitempty"`
	Tags           []string      `json:"tags,omitempty"`
	Readme         string        `json:"readme,omitempty"`
	IdempotencyKey string        `json:"-"`
	Message        string        `json:"message,omitempty"`
	Model          string        `json:"model,omitempty"`
}

// FileStat summarizes the change of one file.
type FileStat struct {
	Path       string `json:"path"`
	Change     string `json:"change"`
	Insertions int    `json:"insertions"`
	Deletions  int    `json:"deletions"`
}

// WriteResult is returned by every write (docs/en/mcp.md).
type WriteResult struct {
	Committed    bool       `json:"committed"`
	IdeaID       string     `json:"idea_id"`
	Commit       string     `json:"commit"`
	ParentCommit string     `json:"parent_commit,omitempty"`
	ChangedFiles int        `json:"changed_files"`
	Insertions   int        `json:"insertions"`
	Deletions    int        `json:"deletions"`
	Files        []FileStat `json:"files,omitempty"`
	Unchanged    bool       `json:"unchanged,omitempty"`
	IndexPending bool       `json:"index_pending"`
	Replayed     bool       `json:"replayed,omitempty"`
}

func payloadHash(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (s *Service) checkLimits(changes []FileChange, extra int) error {
	l := s.opt.Limits
	if len(changes) > l.MaxChangesetFiles {
		return fmt.Errorf("%w: at most %d files per changeset", ErrLimitExceeded, l.MaxChangesetFiles)
	}
	total := extra
	for _, c := range changes {
		if len(c.Content) > l.MaxFileBytes {
			return fmt.Errorf("%w: %s is larger than %d bytes", ErrLimitExceeded, c.Path, l.MaxFileBytes)
		}
		total += len(c.Content)
	}
	if total > l.MaxChangesetBytes {
		return fmt.Errorf("%w: changeset is larger than %d bytes", ErrLimitExceeded, l.MaxChangesetBytes)
	}
	return nil
}

func validMessage(m string) (string, error) {
	m = strings.TrimSpace(m)
	if m == "" {
		return "", invalid("message is required: describe the change in one sentence")
	}
	if len([]rune(m)) > 500 {
		return "", invalid("message is longer than 500 characters")
	}
	return m, nil
}

func validKey(k string) error {
	if len(k) > 128 || strings.ContainsAny(k, "\x00\n\r") {
		return invalid("idempotency_key must be at most 128 characters")
	}
	return nil
}

// signature returns the server-controlled Git author (docs/en/storage.md). The
// email is a pseudonym, so real addresses never enter the history.
func (s *Service) signature(ctx context.Context, userID string) (gitrepo.Signature, error) {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil {
		return gitrepo.Signature{}, ErrNotFound
	}
	return gitrepo.Signature{Name: u.Name, Email: userID + "@users.gopensieve.invalid", When: s.now()}, nil
}

func trailers(opID string, p Principal, model string) []gitrepo.Trailer {
	t := []gitrepo.Trailer{{Key: "Operation-Id", Value: opID}, {Key: "User-Id", Value: p.UserID}}
	if p.ClientID != "" {
		t = append(t, gitrepo.Trailer{Key: "Client-Id", Value: p.ClientID})
	}
	if m := strings.TrimSpace(model); m != "" && len(m) <= 100 {
		t = append(t, gitrepo.Trailer{Key: "Model", Value: m + " (unverified)"})
	}
	return t
}

// beginOp handles idempotency. It returns a stored result for a replay.
func (s *Service) beginOp(ctx context.Context, op *store.Operation, p Principal) (*WriteResult, error) {
	existing, err := s.st.BeginOperation(ctx, op)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, nil
	}
	if existing.PayloadHash != op.PayloadHash {
		return nil, fmt.Errorf("%w: the idempotency_key was already used with a different request", ErrIdempotencyConflict)
	}
	switch existing.Status {
	case "committed":
		var res WriteResult
		if err := json.Unmarshal([]byte(existing.Result), &res); err != nil {
			return nil, ErrUnavailable
		}
		// Replays need current rights as well (docs/en/mcp.md).
		if _, err := s.ideaFor(ctx, p, existing.WorkspaceID, res.IdeaID); err != nil {
			return nil, err
		}
		res.Replayed = true
		return &res, nil
	case "pending":
		return nil, fmt.Errorf("%w: an operation with this idempotency_key is still in progress", ErrConflict)
	default:
		return nil, fmt.Errorf("%w: the operation with this idempotency_key failed: %s", ErrUnavailable, existing.Error)
	}
}

// translate maps storage errors to service errors.
func translate(err error) error {
	var ce *gitrepo.ConflictError
	var ve *domain.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return &RevisionConflict{Head: ce.Head}
	case errors.As(err, &ve):
		return fmt.Errorf("%w: %s", ErrInvalid, strings.Join(ve.Problems, "; "))
	case errors.Is(err, repopath.ErrInvalid), errors.Is(err, gitrepo.ErrInvalidChange), errors.Is(err, gitrepo.ErrNoChanges),
		errors.Is(err, gitrepo.ErrInvalidBundle), errors.Is(err, gitrepo.ErrUnsafeTree):
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	case errors.Is(err, gitrepo.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrForbidden), errors.Is(err, ErrInvalid),
		errors.Is(err, ErrLimitExceeded), errors.Is(err, ErrConflict):
		return err
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}

func resultFrom(ideaID string, r gitrepo.Result) *WriteResult {
	res := &WriteResult{Committed: !r.Unchanged, IdeaID: ideaID, Commit: r.Commit, ParentCommit: r.Parent,
		ChangedFiles: len(r.Files), Insertions: r.Insertions, Deletions: r.Deletions, Unchanged: r.Unchanged}
	for _, f := range r.Files {
		res.Files = append(res.Files, FileStat{Path: f.Path, Change: f.Change, Insertions: f.Insertions, Deletions: f.Deletions})
	}
	return res
}

// finish stores the result and updates the index (docs/en/storage.md steps 6-7).
func (s *Service) finish(ctx context.Context, opID string, rec *store.IdeaRecord, res *WriteResult) *WriteResult {
	if err := s.Index(ctx, rec); err != nil {
		s.log.Error("index after commit failed; reconciliation will retry", "idea", rec.ID, "err", err)
		res.IndexPending = true
	}
	b, _ := json.Marshal(res)
	if err := s.st.FinishOperation(ctx, opID, "committed", res.Commit, string(b), ""); err != nil {
		s.log.Error("record operation result", "op", opID, "err", err)
	}
	return res
}

// CreateIdea creates a new idea repository (MCP idea_create).
func (s *Service) CreateIdea(ctx context.Context, p Principal, req CreateIdeaRequest) (*WriteResult, error) {
	if err := requireContentWrite(p, ScopeIdeasWrite); err != nil {
		return nil, err
	}
	if err := validKey(req.IdempotencyKey); err != nil {
		return nil, err
	}
	role, err := s.access(ctx, p, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if role == "viewer" {
		return nil, ErrForbidden
	}
	if req.Status == "" {
		req.Status = domain.StatusIdea
	}
	tags := make([]string, 0, len(req.Tags))
	for _, t := range req.Tags {
		tags = append(tags, domain.NormalizeTag(t))
	}
	readme := req.Readme
	if strings.TrimSpace(readme) == "" {
		readme = "# " + strings.TrimSpace(req.Title) + "\n\n" + strings.TrimSpace(req.Summary) + "\n"
	}
	if err := s.checkLimits([]FileChange{{Path: "README.md", Content: readme}}, 0); err != nil {
		return nil, err
	}
	msg := req.Message
	if strings.TrimSpace(msg) == "" {
		msg = "Create idea"
	}
	if msg, err = validMessage(msg); err != nil {
		return nil, err
	}
	id := domain.NewID()
	meta := &domain.Idea{SchemaVersion: domain.SchemaVersion, ID: id, Title: strings.TrimSpace(req.Title),
		Slug: domain.Slugify(req.Title), Summary: strings.TrimSpace(req.Summary), Status: req.Status,
		CreatedAt: s.now().UTC().Truncate(1e9), Tags: tags, Relations: []domain.Relation{}}
	if err := meta.Validate(); err != nil {
		return nil, translate(err)
	}
	yml, err := meta.Marshal()
	if err != nil {
		return nil, err
	}

	op := &store.Operation{ID: domain.NewID(), WorkspaceID: req.WorkspaceID, IdeaID: id, ActorUserID: p.UserID, ClientID: p.ClientID,
		Kind: "idea_create", IdempotencyKey: req.IdempotencyKey, PayloadHash: payloadHash(req), CreatedAt: s.now()}
	if replay, err := s.beginOp(ctx, op, p); err != nil || replay != nil {
		return replay, err
	}
	res, err := s.createIdea(ctx, p, req.WorkspaceID, id, op.ID, msg, req.Model, yml, readme)
	if err != nil {
		_ = s.st.DeleteOperation(ctx, op.ID)
		return nil, translate(err)
	}
	return res, nil
}

func (s *Service) createIdea(ctx context.Context, p Principal, workspaceID, id, opID, msg, model string, yml []byte, readme string) (*WriteResult, error) {
	slot, err := s.admitWrite(ctx, p, workspaceID, writeEstimate(len(yml)+len(readme), 2), false)
	if err != nil {
		return nil, err
	}
	created := ""
	defer func() { slot.done(created) }()
	unlock := s.workspaceLock(workspaceID)
	defer unlock()
	if err := s.checkIdeaQuota(ctx, workspaceID); err != nil {
		return nil, err
	}
	rec := &store.IdeaRecord{ID: id, WorkspaceID: workspaceID, CreatedBy: p.UserID, CreatedAt: s.now()}
	if err := s.st.ReserveIdea(ctx, s.st.DB.W, rec); err != nil {
		return nil, err
	}
	sig, err := s.signature(ctx, p.UserID)
	if err != nil {
		_ = s.st.DeleteIdeaRecord(ctx, s.st.DB.W, id)
		return nil, err
	}
	s.policyMu.RLock()
	r, err := s.repos.Create(workspaceID, id, gitrepo.CommitRequest{
		Message: msg, Author: sig, Trailers: trailers(opID, p, model),
		Changes: []gitrepo.Change{
			{Path: domain.MetadataFile, Op: gitrepo.OpCreate, Content: yml},
			{Path: "README.md", Op: gitrepo.OpCreate, Content: []byte(readme)},
		},
		BeforePublish: func() error {
			role, err := s.access(ctx, p, workspaceID)
			if err != nil || role == "viewer" {
				return ErrForbidden
			}
			return nil
		},
	})
	s.policyMu.RUnlock()
	if err != nil {
		_ = s.st.DeleteIdeaRecord(ctx, s.st.DB.W, id)
		return nil, err
	}
	created = id
	if err := s.st.SetIdeaStatus(ctx, s.st.DB.W, id, "active"); err != nil {
		// The repository exists; startup recovery activates it.
		s.log.Error("activate idea", "idea", id, "err", err)
	}
	rec.Status = "active"
	return s.finish(ctx, opID, rec, resultFrom(id, r)), nil
}

func (s *Service) checkIdeaQuota(ctx context.Context, workspaceID string) error {
	w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return ErrNotFound
	}
	max := int64(s.opt.DefaultMaxIdeas)
	if w.MaxIdeas.Valid {
		max = w.MaxIdeas.Int64
	}
	n, err := s.st.CountIdeas(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return err
	}
	if int64(n) >= max {
		return fmt.Errorf("%w: the workspace already has %d of %d ideas", ErrLimitExceeded, n, max)
	}
	return nil
}

// scopeFor returns the scope a changeset needs: progress reports alone need
// progress:write, everything else documents:write, metadata ideas:write.
func scopesFor(req ChangesetRequest) []string {
	var out []string
	onlyProgress := len(req.Changes) > 0
	for _, c := range req.Changes {
		if domain.KindOf(c.Path) != domain.KindProgress {
			onlyProgress = false
		}
	}
	if len(req.Changes) > 0 {
		if onlyProgress {
			out = append(out, ScopeProgressWrite)
		} else {
			out = append(out, ScopeDocumentsWrite)
		}
	}
	if req.Meta != nil {
		out = append(out, ScopeIdeasWrite)
	}
	return out
}

// ApplyChangeset changes files and metadata in one commit (MCP
// changeset_apply and every specialized write tool).
func (s *Service) ApplyChangeset(ctx context.Context, p Principal, req ChangesetRequest) (*WriteResult, error) {
	if p.Grant == nil {
		return nil, ErrForbidden
	}
	for _, sc := range scopesFor(req) {
		if err := p.requireScope(sc); err != nil {
			return nil, err
		}
	}
	if len(req.Changes) == 0 && req.Meta == nil {
		return nil, invalid("changes or meta are required")
	}
	if !domain.ValidID(req.WorkspaceID) || !domain.ValidID(req.IdeaID) {
		return nil, ErrNotFound
	}
	if len(req.BaseCommit) != 40 {
		return nil, invalid("base_commit must be the full 40-character commit id you read")
	}
	if err := validKey(req.IdempotencyKey); err != nil {
		return nil, err
	}
	msg, err := validMessage(req.Message)
	if err != nil {
		return nil, err
	}
	if err := s.checkLimits(req.Changes, 0); err != nil {
		return nil, err
	}
	for _, c := range req.Changes {
		if c.Path == domain.MetadataFile {
			return nil, invalid("idea.yaml cannot be written directly; use meta for title, summary, status, tags and relations")
		}
	}
	acc, err := s.ideaFor(ctx, p, req.WorkspaceID, req.IdeaID)
	if err != nil {
		return nil, err
	}
	if !acc.canWrite {
		return nil, ErrForbidden
	}

	op := &store.Operation{ID: domain.NewID(), WorkspaceID: req.WorkspaceID, IdeaID: req.IdeaID, ActorUserID: p.UserID,
		ClientID: p.ClientID, Kind: "changeset_apply", IdempotencyKey: req.IdempotencyKey, PayloadHash: payloadHash(req), CreatedAt: s.now()}
	if replay, err := s.beginOp(ctx, op, p); err != nil || replay != nil {
		return replay, err
	}
	res, err := s.apply(ctx, p, req, msg, op.ID, acc.record)
	if err != nil {
		_ = s.st.DeleteOperation(ctx, op.ID)
		return nil, translate(err)
	}
	return res, nil
}

func (s *Service) apply(ctx context.Context, p Principal, req ChangesetRequest, msg, opID string, rec *store.IdeaRecord) (*WriteResult, error) {
	var changes []gitrepo.Change
	for _, c := range req.Changes {
		op := gitrepo.Op(c.Operation)
		if !slices.Contains([]gitrepo.Op{gitrepo.OpCreate, gitrepo.OpUpdate, gitrepo.OpAppend, gitrepo.OpDelete}, op) {
			return nil, invalid("operation %q of %s must be create, update, append or delete", c.Operation, c.Path)
		}
		if op != gitrepo.OpDelete && !strings.HasSuffix(c.Content, "\n") && c.Content != "" {
			c.Content += "\n" // Markdown files end with a newline
		}
		changes = append(changes, gitrepo.Change{Path: c.Path, Op: op, Content: []byte(c.Content)})
	}
	var old *domain.Idea
	if req.Meta != nil {
		raw, at, err := s.repos.ReadFile(req.WorkspaceID, req.IdeaID, req.BaseCommit, domain.MetadataFile)
		if err != nil || at != req.BaseCommit {
			head, _ := s.repos.Head(req.WorkspaceID, req.IdeaID)
			return nil, &gitrepo.ConflictError{Head: head}
		}
		if old, err = domain.ParseIdea(raw); err != nil {
			return nil, err
		}
		next, err := applyMeta(old, req.Meta)
		if err != nil {
			return nil, err
		}
		yml, err := next.Marshal()
		if err != nil {
			return nil, err
		}
		changes = append(changes, gitrepo.Change{Path: domain.MetadataFile, Op: gitrepo.OpUpdate, Content: yml})
	}
	sig, err := s.signature(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	content, reduceOnly := 0, req.Meta == nil
	for _, c := range changes {
		content += len(c.Content)
		if c.Op != gitrepo.OpDelete {
			reduceOnly = false
		}
	}
	slot, err := s.admitWrite(ctx, p, req.WorkspaceID, writeEstimate(content, len(changes)), reduceOnly)
	if err != nil {
		return nil, err
	}
	defer slot.done(req.IdeaID)
	s.policyMu.RLock()
	r, err := s.repos.Commit(req.WorkspaceID, req.IdeaID, gitrepo.CommitRequest{
		Base: req.BaseCommit, Message: msg, Author: sig, Trailers: trailers(opID, p, req.Model), Changes: changes,
		Validate: func(files map[string][]byte) error {
			if err := s.validateTree(ctx, p, req.WorkspaceID, req.IdeaID, files, old); err != nil {
				return err
			}
			return s.validateStructured(req.WorkspaceID, req.IdeaID, req.BaseCommit, req.Changes, files)
		},
		BeforePublish: func() error {
			acc, err := s.ideaFor(ctx, p, req.WorkspaceID, req.IdeaID)
			if err != nil || !acc.canWrite {
				return ErrForbidden
			}
			return nil
		},
	})
	s.policyMu.RUnlock()
	if err != nil {
		return nil, err
	}
	res := resultFrom(req.IdeaID, r)
	if r.Unchanged {
		_ = s.st.FinishOperation(ctx, opID, "committed", r.Commit, mustJSON(res), "")
		return res, nil
	}
	return s.finish(ctx, opID, rec, res), nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func applyMeta(old *domain.Idea, m *MetaPatch) (*domain.Idea, error) {
	n := *old
	n.Tags = slices.Clone(old.Tags)
	n.Relations = slices.Clone(old.Relations)
	if m.Title != nil {
		n.Title = strings.TrimSpace(*m.Title)
		n.Slug = domain.Slugify(n.Title)
	}
	if m.Summary != nil {
		n.Summary = strings.TrimSpace(*m.Summary)
	}
	if m.Status != nil {
		n.Status = *m.Status
	}
	if m.Tags != nil {
		n.Tags = []string{}
		for _, t := range *m.Tags {
			if t = domain.NormalizeTag(t); t != "" && !slices.Contains(n.Tags, t) {
				n.Tags = append(n.Tags, t)
			}
		}
	}
	for _, r := range m.RemoveRelations {
		i := slices.IndexFunc(n.Relations, func(x domain.Relation) bool { return x == r })
		if i < 0 {
			return nil, invalid("relation %s → %s does not exist", r.Type, r.Target)
		}
		n.Relations = slices.Delete(n.Relations, i, i+1)
	}
	for _, r := range m.AddRelations {
		if slices.Contains(n.Relations, r) {
			return nil, invalid("relation %s → %s already exists", r.Type, r.Target)
		}
		n.Relations = append(n.Relations, r)
	}
	return &n, nil
}

// validateTree checks the complete resulting tree before it is published.
func (s *Service) validateTree(ctx context.Context, p Principal, workspaceID, ideaID string, files map[string][]byte, old *domain.Idea) error {
	raw, ok := files[domain.MetadataFile]
	if !ok {
		return invalid("idea.yaml must not be deleted")
	}
	if _, ok := files["README.md"]; !ok {
		return invalid("README.md must not be deleted")
	}
	if len(files) > s.opt.Quota.IdeaMaxFiles {
		return fmt.Errorf("%w: an idea may contain at most %d files", ErrLimitExceeded, s.opt.Quota.IdeaMaxFiles)
	}
	// Final sizes, so append cannot grow a file beyond the limit.
	for p, b := range files {
		if len(b) > s.opt.Limits.MaxFileBytes {
			return fmt.Errorf("%w: %s would be larger than %d bytes", ErrLimitExceeded, p, s.opt.Limits.MaxFileBytes)
		}
	}
	meta, err := domain.ParseIdea(raw)
	if err != nil {
		return err
	}
	if meta.ID != ideaID {
		return invalid("idea.yaml id does not match the idea")
	}
	if old != nil {
		if err := meta.CheckImmutable(old); err != nil {
			return err
		}
	}
	for _, r := range meta.Relations {
		// Targets must be readable ideas of the same workspace; unreadable
		// targets are reported like missing ones (docs/en/domain.md).
		if _, err := s.ideaFor(ctx, p, workspaceID, r.Target); err != nil {
			return invalid("relation target %s was not found in this workspace", r.Target)
		}
	}
	return nil
}

// validateStructured checks every changed decision, question and progress
// report against its schema (docs/en/domain.md) and keeps accepted decisions final.
// Unchanged documents are not checked, so imported histories stay readable.
func (s *Service) validateStructured(workspaceID, ideaID, base string, changes []FileChange, files map[string][]byte) error {
	for _, c := range changes {
		kind := domain.KindOf(c.Path)
		if kind != domain.KindDecision && kind != domain.KindQuestion && kind != domain.KindProgress {
			continue
		}
		next, exists := files[c.Path]
		if exists {
			if err := domain.ValidateStructured(c.Path, string(next)); err != nil {
				return err
			}
		}
		if old, _, err := s.repos.ReadFile(workspaceID, ideaID, base, c.Path); err == nil {
			if err := domain.CheckDecisionChange(c.Path, string(old), string(next)); err != nil {
				return err
			}
		}
	}
	return nil
}
