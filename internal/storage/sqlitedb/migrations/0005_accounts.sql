-- Account lifecycle (docs/en/security.md): one-time tokens for email
-- verification and password reset, invitations, MFA and mail throttling.
-- Every token is stored as SHA-256 hash only.

CREATE TABLE user_tokens (
    token_hash  TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose     TEXT NOT NULL CHECK (purpose IN ('verify', 'reset')),
    email       TEXT NOT NULL,                 -- address the token was sent to
    created_at  TEXT NOT NULL,
    expires_at  TEXT NOT NULL,
    used_at     TEXT
) STRICT;

CREATE INDEX user_tokens_user ON user_tokens (user_id, purpose);

-- Invitations to the instance (workspace_id NULL) or to a team workspace.
CREATE TABLE invitations (
    id           TEXT PRIMARY KEY,
    token_hash   TEXT NOT NULL UNIQUE,
    email        TEXT NOT NULL,                -- normalized; the invitation is bound to it
    workspace_id TEXT REFERENCES workspaces (id) ON DELETE CASCADE,
    role         TEXT CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
    invited_by   TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at   TEXT NOT NULL,
    expires_at   TEXT NOT NULL,
    accepted_at  TEXT,
    accepted_by  TEXT REFERENCES users (id) ON DELETE SET NULL,
    revoked_at   TEXT,
    CHECK ((workspace_id IS NULL) = (role IS NULL))
) STRICT;

CREATE INDEX invitations_workspace ON invitations (workspace_id);
CREATE INDEX invitations_email ON invitations (email);

CREATE TABLE user_mfa (
    user_id     TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret_enc  TEXT NOT NULL,                 -- AES-256-GCM, key in SECRET_KEY_FILE
    enabled_at  TEXT,                          -- NULL while setup is not confirmed
    last_step   INTEGER NOT NULL DEFAULT 0     -- last accepted TOTP time step (replay protection)
) STRICT;

CREATE TABLE mfa_recovery_codes (
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    used_at    TEXT,
    PRIMARY KEY (user_id, code_hash)
) STRICT;

-- A session that passed the password but not yet the second factor.
ALTER TABLE sessions ADD COLUMN mfa_pending INTEGER NOT NULL DEFAULT 0;

-- Sent mails, for per-recipient cooldowns across restarts (docs/en/security.md).
CREATE TABLE mail_events (
    id         INTEGER PRIMARY KEY,
    recipient  TEXT NOT NULL,
    kind       TEXT NOT NULL,
    sent_at    TEXT NOT NULL
) STRICT;

CREATE INDEX mail_events_recipient ON mail_events (recipient, kind, sent_at);
