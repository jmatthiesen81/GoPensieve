# ADR 0003: SQLite driver, search, migrations and backup

Status: implemented · 2026-12-05 · accepted in phase 0

## Decision

- **Driver:** `modernc.org/sqlite` (pure Go, no cgo, static binary).
- **Connections:** one writer connection with `BEGIN IMMEDIATE`, a separate
  read-only pool; WAL, foreign keys, busy timeout 10 s, `trusted_schema=0`.
- **Search:** two FTS5 indexes over the same documents: `unicode61
  remove_diacritics 2` with prefix indexes for words and ranking, and
  `trigram` for parts of words (German compounds). Kept in sync by triggers.
  `ß`/`ss` folding happens in the indexer, SQLite does not do it.
- **Migrations:** numbered SQL files embedded in the binary, applied in one
  transaction each; a database newer than the binary refuses to start. No
  external migration library.
- **Backup:** `VACUUM INTO` produces a consistent snapshot while the server
  runs; the copy is checked with `PRAGMA integrity_check`.

## Verified

"Zugriff" finds "Zugriffsverwaltung", "zugange" finds "Zugänge", English
prefix search works, results are scoped by workspace, updates and deletes keep
both indexes in sync, concurrent reads and writes succeed, a backup restores
with working search.

---

[ADRs](index.md) · [Deutsch](../../de/adr/0003-sqlite-search-and-migrations.md)
