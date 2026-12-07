# Storage

Git is the authoritative store of all content: one bare repository per idea. SQLite holds accounts,
permissions, technical state and the search index. This document describes both and how a write
keeps them consistent.

## Data directory

Everything persistent lives below `DATA_DIR` (`/data` in the container, bind-mounted from
`./volumes/gopensieve`):

```text
/data/
  .instance.lock            single-instance lock (host, PID, start, version)
  admin.sock                admin socket of the running server (0600)
  database.sqlite (+ -wal, -shm)
  deletion-journal.jsonl    append-only journal of deletions, kept by restores
  keys/secret.key           encrypts the TOTP secrets; must be backed up
  workspaces/<workspace-uuid>/repositories/<idea-uuid>.git/
  tmp/                      staging of new repositories, imports, purges, uploads
  exports/                  short-lived export files
  backups/                  archives written by `gopensieve backup`
```

`tmp/` is on the same file system as `workspaces/`, so a staged repository is published with one
atomic `rename`. Leftovers in `tmp/` are removed at start.

## Git repositories

- Bare repositories, no working trees; branch `main` with linear history.
- One write is one commit, also across several files. No empty commits for unchanged content.
- Git stores snapshots and reuses unchanged objects; diffs are computed between commits when needed.
  There is no separate diff or snapshot table.
- The server sets author, committer and reserved trailers; clients cannot claim an identity. The
  author is the account's display name with a pseudonymous address
  (`<user id>@users.gopensieve.invalid`); real email addresses never enter the history.
- Trailers: `Operation-Id`, `User-Id`, `Client-Id`, optionally `Model` (reported by the client,
  marked "unverified").
- Historical documents are read directly from the commit's tree.
- Restoring creates a new commit with the old content. No reset, rebase or force push over MCP.
- Git is not a tamper-proof audit system against administrators with file system access; immutable
  external backups add stronger evidence where needed.

Commits that came in with an import keep the author data of their origin. The web interface marks
them "imported" and ignores their trailers: a commit counts as written by this instance only if its
`Operation-Id` belongs to an operation of this instance on that idea.

## Atomic writes

Every write tool and the import go through the same changeset engine
(`internal/service/ideas.go`, `internal/storage/gitrepo`):

1. Authentication, workspace membership, idea permission, scope, rate limit, storage reservation,
   schema, path and size validation.
2. Exclusive lock per repository; different ideas are written in parallel (at most
   `MAX_PARALLEL_WRITES` at a time).
3. Compare `base_commit` with the current `main`; on a difference nothing changes and the client gets
   `REVISION_CONFLICT` with the current head.
4. Build the complete new tree and validate all resulting metadata and files.
5. Check permission and quota again right before publishing. Permission changes and ref updates are
   serialized by one lock, so a revoked member cannot publish a prepared write. Write the commit and
   update `main` by compare-and-swap with Git's lock-file protocol and `fsync`. Only this ref update
   publishes the change.
6. Update the SQLite index in one transaction.
7. Return commit ID, statistics and index state.

An error before step 5 never leaves a partly visible change; unreferenced objects can be cleaned up
later. If the index update after step 5 fails, the commit is valid: the answer says
`committed: true, index_pending: true`, and reconciliation repairs the index.

### Idempotency and recovery

- An idempotency key is stored per workspace, user, client and operation, together with a hash of
  the payload and the result. The same key with another payload is refused; a replay returns the
  stored result and needs current permissions.
- After a crash between the ref update and the SQL update, startup recovery finds the commit by its
  `Operation-Id` trailer and completes the operation.
- New ideas reserve their UUID first, initialize the repository in `tmp/` and publish it atomically;
  interrupted reservations are resolved at start.

## Path rules

Only relative, normalized UTF-8 paths of regular Markdown files (`.md`) and `idea.yaml` are allowed
(`internal/storage/repopath`). Rejected: absolute paths, `..`, `.git` (also case-insensitive and as
prefix), hidden segments, NUL and control characters, backslashes, characters that are not portable,
paths that differ only in case, symlinks, submodules and executable files. Path and ID parameters
never reach Git unchecked; no hooks, filters, external diff programs or remotes are used.

Secrets do not belong into repositories: deleting a file from the current tree does not remove it
from the history. Removing data from a history is an operator procedure outside the normal tools
([operations.md](operations.md#personal-data-in-the-git-history-of-team-workspaces)).

## Limits and quotas

| Limit                                        | Default                     |
| -------------------------------------------- | --------------------------- |
| File size (also every revision of an import) | 1 MiB                       |
| Changeset size / files                       | 5 MiB / 100 files           |
| Files per idea                               | 1000                        |
| Ideas per workspace                          | 100                         |
| Storage per workspace (including history)    | 512 MiB                     |
| Instance storage, accounts                   | unlimited unless configured |
| Search results per page                      | at most 100                 |
| Context budget                               | 100 KiB (at most 400 KiB)   |

A write reserves a conservative storage budget before it starts and is measured again afterwards, so
parallel writes cannot exceed a quota together. Over the limit, writes fail with `LIMIT_EXCEEDED`;
reading, exporting and deleting files stay possible. All values are configurable
([dotenv.md](dotenv.md#limits-and-abuse-protection)).

## SQLite

`modernc.org/sqlite` with WAL, busy timeout and foreign keys; one write connection, several readers.
Migrations are numbered SQL files in `internal/storage/sqlitedb/migrations`, recorded in
`schema_migrations` ([ADR 0003](adr/0003-sqlite-search-and-migrations.md)).

| Tables                                                                                                          | Purpose                                                                  |
| --------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------ |
| `users`, `sessions`, `user_tokens`, `user_mfa`, `mfa_recovery_codes`                                            | Accounts, browser sessions, verification and reset tokens (hashed), TOTP |
| `workspaces`, `workspace_members`, `invitations`                                                                | Tenants, roles, invitations (hashed one-time tokens)                     |
| `idea_registry`, `idea_access`                                                                                  | Authoritative assignment of ideas to workspaces; concept permissions     |
| `oauth_clients`, `oauth_consent_requests`, `oauth_grants`, `oauth_grant_targets`, `oauth_codes`, `oauth_tokens` | OAuth clients, grants with their workspaces, codes and tokens (hashed)   |
| `ideas_index`, `documents_index`, `relations_index`, `documents_fts`, `documents_fts_trigram`                   | Search index derived from Git                                            |
| `operations`                                                                                                    | Idempotency, recovery, verified commit origin                            |
| `audit_log`                                                                                                     | Security-relevant events                                                 |
| `quarantine`                                                                                                    | Repositories on disk without registry entry                              |
| `auth_failures`, `mail_events`                                                                                  | Sign-in throttling, mail cooldowns                                       |
| `deletion_journal`, `export_jobs`                                                                               | Deletions, export jobs                                                   |

The database is **not rebuildable**: accounts, permissions, tokens and the audit log are independent
data and must be backed up ([operations.md](operations.md#backup-and-restore)). A reindex rebuilds
only the index tables and never changes the tenant assignment; `idea_registry` is separate from
`ideas_index` for that reason.

## Index and search

- Git is the source of all indexed data. At start and every five minutes, `indexed_commit` is
  compared with the repository head; stale entries are rebuilt. Direct reads always use Git.
- Search may be marked as temporarily stale; the idea list shows a notice then.
- Repository directories without registry entry are **quarantined**, never imported automatically.
- Search joins hits with the readable ideas of the caller before ranking, snippets, counts and
  pagination. No global hit counts, no suggestions across tenants. Permission changes act at once,
  independent of the index.

Full-text search covers English and German:

- `documents_fts` (`unicode61 remove_diacritics 2`, prefix indexes) for words and BM25 ranking;
- `documents_fts_trigram` for parts of words from three characters, so "Zugriff" finds
  "Zugriffsverwaltung";
- word hits rank before part-of-word hits; text is folded for search (`ä`/`ae`, `ß`/`ss`), so both
  spellings match;
- queries are parsed into at most 8 plain word terms; `-word` excludes. Raw FTS5 syntax never
  reaches SQLite.

---

[Index](index.md) · [Deutsch](../de/storage.md)
