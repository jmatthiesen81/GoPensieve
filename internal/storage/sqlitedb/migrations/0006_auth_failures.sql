-- Failed sign-in and second-factor attempts (docs/en/security.md). Account
-- limits must survive restarts; per-IP limits are kept in memory.
-- Rows older than 24 hours are pruned periodically.

CREATE TABLE auth_failures (
    id       INTEGER PRIMARY KEY,
    kind     TEXT NOT NULL CHECK (kind IN ('login', 'mfa')),
    account  TEXT NOT NULL,          -- normalized email (login) or user id (mfa)
    ip       TEXT NOT NULL,
    at       TEXT NOT NULL
) STRICT;

CREATE INDEX auth_failures_account ON auth_failures (kind, account, at);
CREATE INDEX auth_failures_at ON auth_failures (at);
