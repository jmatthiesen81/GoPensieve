-- Browser sessions (docs/en/security.md). The cookie carries a random token; only its
-- SHA-256 hash is stored. Sessions and MCP tokens are separate credentials.

CREATE TABLE sessions (
    token_hash    TEXT PRIMARY KEY,
    id            TEXT NOT NULL UNIQUE,           -- public id for listing and revoking
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    csrf_token    TEXT NOT NULL,
    created_at    TEXT NOT NULL,
    last_seen_at  TEXT NOT NULL,
    expires_at    TEXT NOT NULL,
    ip            TEXT NOT NULL DEFAULT '',
    user_agent    TEXT NOT NULL DEFAULT '',
    revoked_at    TEXT
) STRICT;

CREATE INDEX sessions_user ON sessions (user_id);
