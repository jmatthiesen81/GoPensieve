-- OAuth 2.1 authorization server for MCP clients (docs/en/security.md).
-- All secrets (codes, tokens, client secrets, consent tokens) are stored as
-- SHA-256 hashes only.

CREATE TABLE oauth_clients (
    client_id          TEXT PRIMARY KEY,
    kind               TEXT NOT NULL CHECK (kind IN ('dcr', 'cimd')),
    name               TEXT NOT NULL,
    client_uri         TEXT NOT NULL DEFAULT '',
    redirect_uris      TEXT NOT NULL,          -- JSON array
    grant_types        TEXT NOT NULL,          -- JSON array
    token_auth_method  TEXT NOT NULL CHECK (token_auth_method IN ('none', 'client_secret_basic', 'client_secret_post')),
    secret_hash        TEXT,
    created_at         TEXT NOT NULL,
    fetched_at         TEXT                    -- CIMD: last metadata fetch
) STRICT;

CREATE TABLE oauth_consent_requests (
    token_hash   TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    client_id    TEXT NOT NULL REFERENCES oauth_clients (client_id) ON DELETE CASCADE,
    params       TEXT NOT NULL,                -- JSON of the validated authorization request
    expires_at   TEXT NOT NULL
) STRICT;

CREATE TABLE oauth_grants (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    client_id   TEXT NOT NULL REFERENCES oauth_clients (client_id) ON DELETE CASCADE,
    scopes      TEXT NOT NULL,                 -- space separated
    resource    TEXT NOT NULL,
    created_at  TEXT NOT NULL,
    last_used_at TEXT,
    revoked_at  TEXT
) STRICT;

CREATE INDEX oauth_grants_user ON oauth_grants (user_id);

CREATE TABLE oauth_grant_targets (
    grant_id      TEXT NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
    workspace_id  TEXT NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    PRIMARY KEY (grant_id, workspace_id)
) STRICT;

CREATE TABLE oauth_codes (
    code_hash       TEXT PRIMARY KEY,
    grant_id        TEXT NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
    redirect_uri    TEXT NOT NULL,
    code_challenge  TEXT NOT NULL,
    expires_at      TEXT NOT NULL,
    used_at         TEXT
) STRICT;

CREATE TABLE oauth_tokens (
    token_hash   TEXT PRIMARY KEY,
    grant_id     TEXT NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
    kind         TEXT NOT NULL CHECK (kind IN ('access', 'refresh')),
    created_at   TEXT NOT NULL,
    expires_at   TEXT NOT NULL,
    rotated_at   TEXT,                         -- refresh token was exchanged
    revoked_at   TEXT
) STRICT;

CREATE INDEX oauth_tokens_grant ON oauth_tokens (grant_id);
