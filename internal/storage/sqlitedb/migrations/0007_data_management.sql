-- Data management (docs/en/operations.md): deletion journal, export jobs
-- and the completion mark of deleted accounts.

-- Set when an account was purged. The row stays as an anonymous tombstone
-- because team ideas and operations keep referring to its ID.
ALTER TABLE users ADD COLUMN deleted_at TEXT;

-- Every deletion of an account or workspace. Mirrored to the append-only
-- file <data>/deletion-journal.jsonl, which a restore keeps, so restoring an
-- older backup never silently reactivates deleted data (AC-24).
CREATE TABLE deletion_journal (
    id            TEXT PRIMARY KEY,
    kind          TEXT NOT NULL CHECK (kind IN ('user', 'workspace')),
    target_id     TEXT NOT NULL,
    requested_by  TEXT NOT NULL,
    requested_at  TEXT NOT NULL,
    purge_after   TEXT NOT NULL,
    completed_at  TEXT
) STRICT;

CREATE INDEX deletion_journal_due ON deletion_journal (purge_after) WHERE completed_at IS NULL;
CREATE INDEX deletion_journal_target ON deletion_journal (target_id);

-- Export jobs run in a bounded background worker; files are short-lived and
-- only the requesting user may download them (docs/en/operations.md).
CREATE TABLE export_jobs (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('idea_bundle', 'idea_zip', 'workspace', 'account')),
    workspace_id  TEXT NOT NULL DEFAULT '',
    idea_id       TEXT NOT NULL DEFAULT '',
    label         TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL CHECK (status IN ('queued', 'running', 'ready', 'failed')),
    file_name     TEXT NOT NULL DEFAULT '',
    size          INTEGER NOT NULL DEFAULT 0,
    error         TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    finished_at   TEXT,
    expires_at    TEXT NOT NULL
) STRICT;

CREATE INDEX export_jobs_user ON export_jobs (user_id, created_at);
CREATE INDEX export_jobs_status ON export_jobs (status);
