package service

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"gopensieve/internal/apperr"
	"gopensieve/internal/auth"
	"gopensieve/internal/domain"
	"gopensieve/internal/store"
)

// Deletion of accounts and workspaces (docs/en/operations.md). A deletion request
// locks the account or workspace immediately and ends all sessions and
// grants; the physical purge of repositories, index and personal data runs
// after the grace period in an idempotent background job. Every request and
// completion is written to the database journal and to an append-only file
// that a restore keeps (AC-24).

// SoleTeam is a team workspace in which the user is the only owner.
type SoleTeam struct {
	ID      string
	Name    string
	Ideas   int
	Members []store.Member // other members, candidates for the ownership
}

// DeletionPlan shows the impact of deleting an account before it happens.
type DeletionPlan struct {
	PersonalWorkspace string
	PersonalIdeas     int
	SoleTeams         []SoleTeam
	OtherTeams        []string // names of teams the user leaves
	PurgeAfter        time.Time
	NeedsCode         bool // MFA active: a code is required
}

// AccountDeletionPlan describes what deleting the account would do.
func (s *Service) AccountDeletionPlan(ctx context.Context, userID string) (*DeletionPlan, error) {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil || u.Status != "active" {
		return nil, ErrNotFound
	}
	plan := &DeletionPlan{PurgeAfter: s.now().Add(s.opt.DeletionGrace)}
	if m, err := s.st.UserMFA(ctx, userID); err == nil && m.Enabled {
		plan.NeedsCode = true
	}
	if w, err := s.st.PersonalWorkspace(ctx, s.st.DB.R, userID); err == nil {
		plan.PersonalWorkspace = w.ID
		plan.PersonalIdeas, _ = s.st.CountIdeas(ctx, s.st.DB.R, w.ID)
	}
	sole, _, err := s.st.SoleOwnedTeams(ctx, s.st.DB.R, userID)
	if err != nil {
		return nil, err
	}
	soleIDs := map[string]bool{}
	for _, m := range sole {
		soleIDs[m.ID] = true
		t := SoleTeam{ID: m.ID, Name: m.Name}
		t.Ideas, _ = s.st.CountIdeas(ctx, s.st.DB.R, m.ID)
		members, err := s.st.Members(ctx, s.st.DB.R, m.ID)
		if err != nil {
			return nil, err
		}
		for _, x := range members {
			if x.User.ID != userID && x.User.Status == "active" {
				t.Members = append(t.Members, x)
			}
		}
		plan.SoleTeams = append(plan.SoleTeams, t)
	}
	ms, err := s.st.Memberships(ctx, s.st.DB.R, userID)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		if m.Type == "team" && !soleIDs[m.ID] {
			plan.OtherTeams = append(plan.OtherTeams, m.Name)
		}
	}
	return plan, nil
}

// reauthenticate checks password and, with active MFA, a TOTP or recovery
// code before a destructive action (docs/en/operations.md). Failures count towards the
// sign-in throttling.
func (s *Service) reauthenticate(ctx context.Context, u *store.User, password, code, ip string) error {
	if err := s.checkThrottle(ctx, "login", u.Email, ip); err != nil {
		return err
	}
	if auth.Verify(password, u.PasswordHash) != nil {
		s.recordFailure(ctx, "login", u.Email, ip)
		return apperr.New("password_wrong", "the password is not correct")
	}
	secret, m, err := s.mfaSecret(ctx, u.ID)
	if err != nil || !m.Enabled {
		return nil
	}
	if err := s.checkThrottle(ctx, "mfa", u.ID, ip); err != nil {
		return err
	}
	if step, ok := auth.VerifyTOTP(secret, code, s.now()); ok {
		if fresh, err := s.st.AdvanceMFAStep(ctx, u.ID, step); err == nil && fresh {
			return nil
		}
		return apperr.New("mfa_code_used", "this code was already used; wait for the next one")
	}
	if used, err := s.st.UseRecoveryCode(ctx, u.ID, hashToken(auth.NormalizeRecoveryCode(code))); err == nil && used {
		return nil
	}
	s.recordFailure(ctx, "mfa", u.ID, ip)
	return apperr.New("mfa_code", "the code is not correct")
}

// DeleteAccountRequest confirms an account deletion.
type DeleteAccountRequest struct {
	Password, Code, IP string
	// Teams decides every team workspace the user owns alone: the user ID
	// of the new owner, or "delete" to delete the workspace with it.
	Teams map[string]string
}

// DeleteAccount starts the deletion of the caller's own account.
func (s *Service) DeleteAccount(ctx context.Context, userID string, r DeleteAccountRequest) error {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil || u.Status != "active" {
		return ErrNotFound
	}
	if err := s.reauthenticate(ctx, u, r.Password, r.Code, r.IP); err != nil {
		return err
	}
	if u.InstanceRole == "admin" {
		if n, err := s.st.CountActiveAdmins(ctx, s.st.DB.R); err != nil || n <= 1 {
			return apperr.New("last_admin", "the last administrator cannot delete the account; make another account administrator first")
		}
	}
	plan, err := s.AccountDeletionPlan(ctx, userID)
	if err != nil {
		return err
	}
	now := s.now()
	purge := now.Add(s.opt.DeletionGrace)
	var entries []store.JournalEntry
	newEntry := func(kind, target string) store.JournalEntry {
		e := store.JournalEntry{ID: domain.NewID(), Kind: kind, TargetID: target, RequestedBy: userID, RequestedAt: now, PurgeAfter: purge}
		entries = append(entries, e)
		return e
	}
	transfers := map[string]string{}
	for _, t := range plan.SoleTeams {
		d := r.Teams[t.ID]
		switch {
		case d == "delete":
			newEntry("workspace", t.ID)
		case d != "":
			ok := false
			for _, m := range t.Members {
				ok = ok || m.User.ID == d
			}
			if !ok {
				return apperr.New("deletion_team_owner", "choose a member as new owner or delete the workspace")
			}
			transfers[t.ID] = d
		default:
			return apperr.New("deletion_team_decision", "decide for every team workspace you own alone")
		}
	}
	if plan.PersonalWorkspace != "" {
		newEntry("workspace", plan.PersonalWorkspace)
	}
	newEntry("user", userID)

	// The write lock waits for writes that already passed their last
	// permission check; afterwards nothing of this account publishes.
	s.policyMu.Lock()
	err = s.st.Tx(ctx, func(tx *sql.Tx) error {
		for ws, owner := range transfers {
			if err := s.st.SetRole(ctx, tx, ws, owner, "owner"); err != nil {
				return err
			}
		}
		for _, e := range entries {
			if err := s.st.AddJournal(ctx, tx, e); err != nil {
				return err
			}
			if e.Kind == "workspace" {
				if err := s.st.SetWorkspaceStatus(ctx, tx, e.TargetID, "deleting"); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM workspace_members WHERE user_id = ? AND workspace_id IN
			(SELECT id FROM workspaces WHERE type = 'team' AND status = 'active')`, userID); err != nil {
			return err
		}
		return s.st.SetUserStatus(ctx, tx, userID, "deleting")
	})
	s.policyMu.Unlock()
	if err != nil {
		return err
	}
	s.revokeAllAccess(ctx, userID)
	for _, e := range entries {
		s.appendJournal(journalRecord{Event: "requested", Entry: e})
	}
	for ws, owner := range transfers {
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: userID, Action: "workspace.transfer", WorkspaceID: ws, Target: owner, Result: "ok", Detail: "account deletion"})
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: userID, Action: "account.delete", Target: userID, Result: "requested",
		Detail: "purge after " + purge.UTC().Format(time.RFC3339)})
	_ = s.notify(ctx, "account_deleted", u.Email, u.Locale, map[string]string{"name": u.Name, "date": purge.UTC().Format("2006-01-02")})
	return nil
}

// DeleteWorkspace starts the deletion of a team workspace (owners only).
func (s *Service) DeleteWorkspace(ctx context.Context, userID, workspaceID, password, code, ip string) error {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil || u.Status != "active" {
		return ErrNotFound
	}
	role, err := s.access(ctx, Session(userID), workspaceID)
	if err != nil {
		return err
	}
	w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, workspaceID)
	if err != nil {
		return ErrNotFound
	}
	if role != "owner" || w.Type != "team" {
		return ErrForbidden
	}
	if err := s.reauthenticate(ctx, u, password, code, ip); err != nil {
		return err
	}
	now := s.now()
	e := store.JournalEntry{ID: domain.NewID(), Kind: "workspace", TargetID: workspaceID, RequestedBy: userID,
		RequestedAt: now, PurgeAfter: now.Add(s.opt.DeletionGrace)}
	s.policyMu.Lock()
	err = s.st.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.st.AddJournal(ctx, tx, e); err != nil {
			return err
		}
		return s.st.SetWorkspaceStatus(ctx, tx, workspaceID, "deleting")
	})
	s.policyMu.Unlock()
	if err != nil {
		return err
	}
	s.appendJournal(journalRecord{Event: "requested", Entry: e})
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: userID, Action: "workspace.delete", WorkspaceID: workspaceID, Result: "requested"})
	return nil
}

// PendingDeletion is an open journal entry for the administration.
type PendingDeletion struct {
	store.JournalEntry
	Label string // email or workspace name; never content
}

// PendingDeletions lists open deletions (instance admins only).
func (s *Service) PendingDeletions(ctx context.Context, adminID string) ([]PendingDeletion, error) {
	if err := s.requireAdmin(ctx, adminID); err != nil {
		return nil, err
	}
	open, err := s.st.OpenJournal(ctx)
	if err != nil {
		return nil, err
	}
	var out []PendingDeletion
	for _, e := range open {
		p := PendingDeletion{JournalEntry: e}
		if e.Kind == "user" {
			if u, err := s.st.UserByID(ctx, s.st.DB.R, e.TargetID); err == nil {
				p.Label = u.Email
			}
		} else if w, err := s.st.WorkspaceByID(ctx, s.st.DB.R, e.TargetID); err == nil {
			p.Label = w.Name
			if w.Type == "personal" {
				p.Label = ""
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// PurgeNow moves the purge of an open deletion to now and runs the job.
func (s *Service) PurgeNow(ctx context.Context, adminID, entryID string) error {
	if err := s.requireAdmin(ctx, adminID); err != nil {
		return err
	}
	e, err := s.st.Journal(ctx, entryID)
	if err != nil || !e.CompletedAt.IsZero() {
		return ErrNotFound
	}
	now := s.now()
	ids := []string{entryID}
	if e.Kind == "user" { // the personal workspace goes with the account
		if w, err := s.st.PersonalWorkspace(ctx, s.st.DB.R, e.TargetID); err == nil {
			open, _ := s.st.OpenJournal(ctx)
			for _, o := range open {
				if o.TargetID == w.ID {
					ids = append(ids, o.ID)
				}
			}
		}
	}
	for _, id := range ids {
		if _, err := s.st.DB.W.ExecContext(ctx, `UPDATE deletion_journal SET purge_after = ? WHERE id = ?`, store.TS(now), id); err != nil {
			return err
		}
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: adminID, Action: "deletion.purge_now", Target: e.TargetID, Result: "ok"})
	_, err = s.RunDeletions(ctx)
	return err
}

func (s *Service) requireAdmin(ctx context.Context, userID string) error {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil || u.InstanceRole != "admin" || u.Status != "active" {
		return ErrForbidden
	}
	return nil
}

// RunDeletions purges every due deletion. It is idempotent and safe to
// run after a crash at any point: each step tolerates finished work.
func (s *Service) RunDeletions(ctx context.Context) (int, error) {
	s.maint.Lock()
	defer s.maint.Unlock()
	open, err := s.st.OpenJournal(ctx)
	if err != nil {
		return 0, err
	}
	now := s.now()
	// Workspaces first, so an account is anonymized after its data is gone.
	sort.SliceStable(open, func(i, j int) bool { return open[i].Kind == "workspace" && open[j].Kind != "workspace" })
	done := 0
	for _, e := range open {
		if e.PurgeAfter.After(now) {
			continue
		}
		var err error
		switch e.Kind {
		case "workspace":
			err = s.purgeWorkspace(ctx, e.TargetID)
		case "user":
			if w, werr := s.st.PersonalWorkspace(ctx, s.st.DB.R, e.TargetID); werr == nil {
				err = s.purgeWorkspace(ctx, w.ID)
			}
			if err == nil {
				err = s.st.AnonymizeUser(ctx, e.TargetID, now)
				if errors.Is(err, store.ErrNotFound) {
					err = nil // pruned or never restored
				}
			}
		}
		if err != nil {
			s.log.Error("purge failed; will retry", "kind", e.Kind, "target", e.TargetID, "err", err)
			_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{Action: e.Kind + ".purge", Target: e.TargetID, Result: "error", Detail: err.Error()})
			continue
		}
		if err := s.st.CompleteJournal(ctx, s.st.DB.W, e.ID, now); err != nil {
			return done, err
		}
		s.appendJournal(journalRecord{Event: "completed", Entry: store.JournalEntry{ID: e.ID, Kind: e.Kind, TargetID: e.TargetID, CompletedAt: now}})
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{Action: e.Kind + ".purge", Target: e.TargetID, Result: "ok"})
		done++
	}
	return done, nil
}

// purgeWorkspace removes the repositories and every database row of a
// workspace. The directory is renamed into the temp directory first, so a
// crash never leaves a half-deleted repository in place; leftovers in the
// temp directory are removed at startup.
func (s *Service) purgeWorkspace(ctx context.Context, workspaceID string) error {
	if !domain.ValidID(workspaceID) {
		return fmt.Errorf("invalid workspace id %q", workspaceID)
	}
	dir := filepath.Join(s.repos.Root(), workspaceID)
	if _, err := os.Stat(dir); err == nil {
		tmp := filepath.Join(s.opt.TempDir, "purge-"+workspaceID+"-"+domain.NewID())
		if err := os.Rename(dir, tmp); err != nil {
			return err
		}
		if err := os.RemoveAll(tmp); err != nil {
			return err
		}
	}
	if err := s.st.PurgeWorkspace(ctx, workspaceID); err != nil {
		return err
	}
	s.forgetWorkspace(workspaceID)
	return nil
}

// journalRecord is one line of the deletion journal file.
type journalRecord struct {
	Event string             `json:"event"` // requested | completed
	Entry store.JournalEntry `json:"entry"`
}

// appendJournal appends a record to the journal file and syncs it. A
// failure is logged; SyncJournal repairs a missing line at the next start.
func (s *Service) appendJournal(r journalRecord) {
	if s.opt.JournalPath == "" {
		return
	}
	s.journal.Lock()
	defer s.journal.Unlock()
	if err := appendJournalFile(s.opt.JournalPath, r); err != nil {
		s.log.Error("write deletion journal", "err", err)
	}
}

func appendJournalFile(path string, r journalRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ReadJournalFile parses the journal file; a missing file is empty.
// Malformed lines (e.g. a torn last line after a crash) are skipped.
func ReadJournalFile(path string) ([]journalRecord, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []journalRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var r journalRecord
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Entry.ID != "" {
			out = append(out, r)
		}
	}
	return out, sc.Err()
}

// MergeJournalFiles writes the union of two journal files to dst; used by
// restore so that deletions after the backup are kept.
func MergeJournalFiles(dst string, srcs ...string) error {
	seen := map[string]bool{}
	var all []journalRecord
	for _, src := range srcs {
		recs, err := ReadJournalFile(src)
		if err != nil {
			return err
		}
		for _, r := range recs {
			k := r.Event + "/" + r.Entry.ID
			if !seen[k] {
				seen[k] = true
				all = append(all, r)
			}
		}
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	for _, r := range all {
		if err := appendJournalFile(tmp, r); err != nil {
			return err
		}
	}
	if len(all) == 0 {
		return nil
	}
	return os.Rename(tmp, dst)
}

// SyncJournal reconciles the database journal with the journal file at
// startup. Entries only in the file come from deletions after the restored
// backup: they are added and their targets locked again; completed ones are
// purged again by the next run, so restored data of deleted accounts never
// becomes visible (AC-24). Entries only in the database (crash before the
// file write) are appended to the file.
func (s *Service) SyncJournal(ctx context.Context) (int, error) {
	if s.opt.JournalPath == "" {
		return 0, nil
	}
	recs, err := ReadJournalFile(s.opt.JournalPath)
	if err != nil {
		return 0, err
	}
	inFile := map[string]bool{}
	completed := map[string]bool{}
	requested := map[string]store.JournalEntry{}
	for _, r := range recs {
		switch r.Event {
		case "requested":
			inFile[r.Entry.ID] = true
			requested[r.Entry.ID] = r.Entry
		case "completed":
			completed[r.Entry.ID] = true
		}
	}
	reapplied := 0
	for id, e := range requested {
		cur, err := s.st.Journal(ctx, id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			e.CompletedAt = time.Time{}
			if err := s.st.AddJournal(ctx, s.st.DB.W, e); err != nil {
				return reapplied, err
			}
			reapplied++
		case err != nil:
			return reapplied, err
		case !cur.CompletedAt.IsZero():
			continue // purged in this database already
		}
		if err := s.lockTarget(ctx, e); err != nil {
			return reapplied, err
		}
		if completed[id] {
			// Purged before, but the data came back with a restore: purge
			// again right away.
			if _, err := s.st.DB.W.ExecContext(ctx, `UPDATE deletion_journal SET purge_after = ? WHERE id = ? AND purge_after > ?`,
				store.TS(e.RequestedAt), id, store.TS(e.RequestedAt)); err != nil {
				return reapplied, err
			}
		}
	}
	open, err := s.st.OpenJournal(ctx)
	if err != nil {
		return reapplied, err
	}
	for _, e := range open {
		if !inFile[e.ID] {
			s.appendJournal(journalRecord{Event: "requested", Entry: e})
		}
		if err := s.lockTarget(ctx, e); err != nil {
			return reapplied, err
		}
	}
	return reapplied, nil
}

func (s *Service) lockTarget(ctx context.Context, e store.JournalEntry) error {
	if e.Kind == "workspace" {
		return s.st.SetWorkspaceStatus(ctx, s.st.DB.W, e.TargetID, "deleting")
	}
	if _, err := s.st.UserByID(ctx, s.st.DB.R, e.TargetID); err != nil {
		return nil
	}
	if err := s.st.SetUserStatus(ctx, s.st.DB.W, e.TargetID, "deleting"); err != nil {
		return err
	}
	return s.st.RevokeSessions(ctx, e.TargetID, "", "")
}

// PrunePendingAccounts removes unverified accounts older than maxAge.
func (s *Service) PrunePendingAccounts(ctx context.Context, maxAge time.Duration) (int64, error) {
	return s.st.PrunePendingUsers(ctx, s.now().Add(-maxAge))
}

// AuthorDeleted reports whether the author of a commit (User-Id trailer)
// deleted the account. The web interface then hides the name (docs/en/operations.md);
// the Git history itself is not rewritten.
// CommitVerified reports whether a commit was written by this instance
// (its Operation-Id belongs to an operation on the idea). Imported commits
// keep author names and trailers chosen by whoever made them.
func (s *Service) CommitVerified(ctx context.Context, ideaID, operationID string) bool {
	return s.st.OperationOf(ctx, ideaID, operationID)
}

func (s *Service) AuthorDeleted(ctx context.Context, userID string) bool {
	return userID != "" && s.st.UserDeleted(ctx, userID)
}
