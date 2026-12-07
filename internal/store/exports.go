package store

import (
	"context"
	"database/sql"
	"time"
)

// ExportJob is a requested export (docs/en/operations.md).
type ExportJob struct {
	ID          string
	UserID      string
	Kind        string // idea_bundle | idea_zip | workspace | account
	WorkspaceID string
	IdeaID      string
	Label       string
	Status      string // queued | running | ready | failed
	FileName    string // download name
	Size        int64
	Error       string
	CreatedAt   time.Time
	FinishedAt  time.Time
	ExpiresAt   time.Time
}

const exportCols = `id, user_id, kind, workspace_id, idea_id, label, status, file_name, size, error, created_at, finished_at, expires_at`

func scanExport(row interface{ Scan(...any) error }) (*ExportJob, error) {
	var j ExportJob
	var created, expires string
	var finished sql.NullString
	if err := row.Scan(&j.ID, &j.UserID, &j.Kind, &j.WorkspaceID, &j.IdeaID, &j.Label, &j.Status, &j.FileName, &j.Size,
		&j.Error, &created, &finished, &expires); err != nil {
		return nil, notFound(err)
	}
	j.CreatedAt, j.FinishedAt, j.ExpiresAt = parseTS(created), parseNullTS(finished), parseTS(expires)
	return &j, nil
}

// CreateExportJob queues a job if the user has fewer than maxPerUser and
// the instance fewer than maxTotal open jobs; otherwise ErrConflict.
func (s *Store) CreateExportJob(ctx context.Context, j *ExportJob, maxPerUser, maxTotal int) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var mine, total int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM export_jobs WHERE user_id = ? AND status IN ('queued', 'running')`, j.UserID).Scan(&mine); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM export_jobs WHERE status IN ('queued', 'running')`).Scan(&total); err != nil {
			return err
		}
		if mine >= maxPerUser || total >= maxTotal {
			return ErrConflict
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO export_jobs (id, user_id, kind, workspace_id, idea_id, label, status, created_at, expires_at)
			VALUES (?,?,?,?,?,?,'queued',?,?)`, j.ID, j.UserID, j.Kind, j.WorkspaceID, j.IdeaID, j.Label, TS(j.CreatedAt), TS(j.ExpiresAt))
		return err
	})
}

// ClaimExportJob marks the oldest queued job as running and returns it;
// ErrNotFound if the queue is empty.
func (s *Store) ClaimExportJob(ctx context.Context) (*ExportJob, error) {
	return scanExport(s.DB.W.QueryRowContext(ctx, `UPDATE export_jobs SET status = 'running'
		WHERE id = (SELECT id FROM export_jobs WHERE status = 'queued' ORDER BY created_at LIMIT 1)
		RETURNING `+exportCols))
}

// FinishExportJob records the outcome of a job.
func (s *Store) FinishExportJob(ctx context.Context, id, status, fileName string, size int64, errMsg string, at time.Time) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE export_jobs SET status = ?, file_name = ?, size = ?, error = ?, finished_at = ? WHERE id = ?`,
		status, fileName, size, errMsg, TS(at), id)
	return err
}

// RequeueRunningExports puts jobs interrupted by a restart back in the queue.
func (s *Store) RequeueRunningExports(ctx context.Context) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE export_jobs SET status = 'queued' WHERE status = 'running'`)
	return err
}

// ExportJobByID loads a job.
func (s *Store) ExportJobByID(ctx context.Context, id string) (*ExportJob, error) {
	return scanExport(s.DB.R.QueryRowContext(ctx, `SELECT `+exportCols+` FROM export_jobs WHERE id = ?`, id))
}

// UserExportJobs lists the jobs of a user that have not expired, newest first.
func (s *Store) UserExportJobs(ctx context.Context, userID string, now time.Time) ([]ExportJob, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+exportCols+` FROM export_jobs WHERE user_id = ? AND expires_at > ?
		ORDER BY created_at DESC`, userID, TS(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExportJob
	for rows.Next() {
		j, err := scanExport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

// DeleteExpiredExports removes expired jobs and returns their IDs.
func (s *Store) DeleteExpiredExports(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.DB.W.QueryContext(ctx, `DELETE FROM export_jobs WHERE expires_at <= ? AND status != 'running' RETURNING id`, TS(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ExportJobIDs returns the IDs of all jobs (to find orphaned files).
func (s *Store) ExportJobIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT id FROM export_jobs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
