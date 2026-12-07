package store

import (
	"context"
	"database/sql"
	"time"
)

// Operation is a write operation for idempotency and recovery (docs/en/storage.md).
type Operation struct {
	ID             string
	WorkspaceID    string
	IdeaID         string
	ActorUserID    string
	ClientID       string
	Kind           string
	IdempotencyKey string
	PayloadHash    string
	Status         string // pending | committed | failed
	CommitID       string
	Result         string
	Error          string
	CreatedAt      time.Time
}

const opCols = `id, workspace_id, COALESCE(idea_id,''), actor_user_id, client_id, kind, COALESCE(idempotency_key,''), payload_hash,
	status, COALESCE(commit_id,''), COALESCE(result,''), COALESCE(error,''), created_at`

func scanOp(row interface{ Scan(...any) error }) (*Operation, error) {
	var o Operation
	var created string
	if err := row.Scan(&o.ID, &o.WorkspaceID, &o.IdeaID, &o.ActorUserID, &o.ClientID, &o.Kind, &o.IdempotencyKey, &o.PayloadHash,
		&o.Status, &o.CommitID, &o.Result, &o.Error, &created); err != nil {
		return nil, notFound(err)
	}
	o.CreatedAt = parseTS(created)
	return &o, nil
}

// BeginOperation inserts a pending operation. If an operation with the same
// idempotency key exists, it is returned with existing=true instead.
func (s *Store) BeginOperation(ctx context.Context, o *Operation) (existing *Operation, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if o.IdempotencyKey != "" {
			prev, err := scanOp(tx.QueryRowContext(ctx, `SELECT `+opCols+` FROM operations
				WHERE workspace_id = ? AND actor_user_id = ? AND client_id = ? AND kind = ? AND idempotency_key = ?`,
				o.WorkspaceID, o.ActorUserID, o.ClientID, o.Kind, o.IdempotencyKey))
			if err == nil {
				existing = prev
				return nil
			}
			if err != ErrNotFound {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO operations (id, workspace_id, idea_id, actor_user_id, client_id, kind, idempotency_key,
			payload_hash, status, created_at) VALUES (?,?,?,?,?,?,?,?, 'pending', ?)`,
			o.ID, o.WorkspaceID, nullStr(o.IdeaID), o.ActorUserID, o.ClientID, o.Kind, nullStr(o.IdempotencyKey), o.PayloadHash, TS(o.CreatedAt))
		return err
	})
	return existing, err
}

// FinishOperation records the outcome of an operation.
func (s *Store) FinishOperation(ctx context.Context, id, status, commitID, result, errMsg string) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE operations SET status = ?, commit_id = ?, result = ?, error = ?, finished_at = ? WHERE id = ?`,
		status, nullStr(commitID), nullStr(result), nullStr(errMsg), TS(s.Now()), id)
	return err
}

// DeleteOperation removes an operation that never touched Git, so that the
// same idempotency key can be retried (e.g. after a revision conflict).
func (s *Store) DeleteOperation(ctx context.Context, id string) error {
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM operations WHERE id = ?`, id)
	return err
}

// PendingOperations lists operations interrupted by a crash.
func (s *Store) PendingOperations(ctx context.Context) ([]Operation, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+opCols+` FROM operations WHERE status = 'pending' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Operation
	for rows.Next() {
		o, err := scanOp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// OperationOf reports whether opID is an operation of this instance on the
// idea. Commits whose Operation-Id is unknown came in through an import;
// their trailers are not trusted (docs/en/operations.md).
func (s *Store) OperationOf(ctx context.Context, ideaID, opID string) bool {
	if opID == "" {
		return false
	}
	var one int
	return s.DB.R.QueryRowContext(ctx, `SELECT 1 FROM operations WHERE id = ? AND idea_id = ?`, opID, ideaID).Scan(&one) == nil
}
