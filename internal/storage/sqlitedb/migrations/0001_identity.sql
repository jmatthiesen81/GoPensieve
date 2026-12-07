-- Identities, workspaces and the authoritative idea registry (docs/en/domain.md, docs/en/storage.md).
-- These tables are independent data: a search index rebuild never touches
-- them, and they must be part of every backup.

CREATE TABLE users (
    id             TEXT PRIMARY KEY,
    email          TEXT NOT NULL UNIQUE,          -- normalized (lower case, trimmed)
    name           TEXT NOT NULL,
    password_hash  TEXT NOT NULL DEFAULT '',      -- Argon2id PHC string
    status         TEXT NOT NULL CHECK (status IN ('pending', 'active', 'locked', 'deleting')),
    instance_role  TEXT NOT NULL CHECK (instance_role IN ('admin', 'member')),
    locale         TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL,
    last_login_at  TEXT
) STRICT;

CREATE TABLE workspaces (
    id                 TEXT PRIMARY KEY,
    type               TEXT NOT NULL CHECK (type IN ('personal', 'team')),
    name               TEXT NOT NULL,
    status             TEXT NOT NULL CHECK (status IN ('active', 'deleting')),
    personal_owner     TEXT REFERENCES users (id),  -- set only for personal workspaces
    max_ideas          INTEGER,                     -- NULL = instance default
    max_storage_bytes  INTEGER,
    created_at         TEXT NOT NULL,
    CHECK ((type = 'personal') = (personal_owner IS NOT NULL))
) STRICT;

-- Exactly one personal workspace per user, even if activation runs twice.
CREATE UNIQUE INDEX workspaces_one_personal ON workspaces (personal_owner) WHERE personal_owner IS NOT NULL;

CREATE TABLE workspace_members (
    workspace_id  TEXT NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role          TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
    joined_at     TEXT NOT NULL,
    PRIMARY KEY (workspace_id, user_id)
) STRICT;

CREATE INDEX workspace_members_user ON workspace_members (user_id);

-- Authoritative assignment of ideas to workspaces. Never derived from Git.
CREATE TABLE idea_registry (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces (id),
    status        TEXT NOT NULL CHECK (status IN ('creating', 'active', 'deleting')),
    restricted    INTEGER NOT NULL DEFAULT 0 CHECK (restricted IN (0, 1)),
    created_by    TEXT NOT NULL REFERENCES users (id),
    created_at    TEXT NOT NULL,
    UNIQUE (workspace_id, id)
) STRICT;

-- Concept permissions for restricted ideas (docs/en/security.md). They never extend
-- the workspace role: a viewer stays read-only even with 'writer'.
CREATE TABLE idea_access (
    workspace_id  TEXT NOT NULL,
    idea_id       TEXT NOT NULL,
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    permission    TEXT NOT NULL CHECK (permission IN ('owner', 'writer', 'reader')),
    PRIMARY KEY (idea_id, user_id),
    FOREIGN KEY (workspace_id, idea_id) REFERENCES idea_registry (workspace_id, id) ON DELETE CASCADE
) STRICT;

-- Idempotency and crash recovery of write operations (docs/en/storage.md).
CREATE TABLE operations (
    id               TEXT PRIMARY KEY,              -- also written as Operation-Id commit trailer
    workspace_id     TEXT NOT NULL REFERENCES workspaces (id),
    idea_id          TEXT,
    actor_user_id    TEXT NOT NULL REFERENCES users (id),
    client_id        TEXT NOT NULL DEFAULT '',
    kind             TEXT NOT NULL,
    idempotency_key  TEXT,
    payload_hash     TEXT NOT NULL,
    status           TEXT NOT NULL CHECK (status IN ('pending', 'committed', 'failed')),
    commit_id        TEXT,
    result           TEXT,                          -- JSON returned on replay
    error            TEXT,
    created_at       TEXT NOT NULL,
    finished_at      TEXT
) STRICT;

CREATE UNIQUE INDEX operations_idempotency ON operations (workspace_id, actor_user_id, client_id, kind, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
CREATE INDEX operations_pending ON operations (status) WHERE status = 'pending';

CREATE TABLE audit_log (
    id            INTEGER PRIMARY KEY,
    at            TEXT NOT NULL,
    user_id       TEXT,
    client_id     TEXT,
    action        TEXT NOT NULL,
    workspace_id  TEXT,
    target        TEXT,
    result        TEXT NOT NULL,
    commit_id     TEXT,
    detail        TEXT
) STRICT;

CREATE INDEX audit_log_at ON audit_log (at);

-- Repository directories found on disk without a registry entry. They stay
-- locked until an administrator assigns them (docs/en/storage.md, AC-13).
CREATE TABLE quarantine (
    path      TEXT PRIMARY KEY,
    found_at  TEXT NOT NULL,
    reason    TEXT NOT NULL
) STRICT;
