# ADR 0012: Deletion, export, import and the deletion journal

Status: implemented · 2026-12-06 · phase 5, security fixes 2026-12-07

## Context

Users must be able to export their data and delete their account; owners delete team workspaces.
Deletion must lock at once, purge reliably, survive crashes, and must not be undone by restoring an
older backup. Imports must not bring unsafe or oversized data into an instance.

## Decision

- **Deletion:** re-authentication with password and second factor; team workspaces owned alone are
  transferred or deleted. Access ends at once; after `DELETION_GRACE_DAYS` an idempotent job purges
  repositories, index and personal data. The account remains as an anonymous record because team
  histories refer to it; the interface hides the name. Git histories of teams are not rewritten
  automatically; removal is an operator procedure.
- **Deletion journal:** every deletion and its completion are written to the database and to the
  append-only file `deletion-journal.jsonl`. A restore keeps and merges the journal; journalled
  deletions are applied again at start.
- **Export:** background jobs with limits; idea as Git bundle or ZIP, workspace archive (owners),
  account data with all readable ideas; short-lived; only the requester downloads them, with a
  permission check at download.
- **Import:** web only, into workspaces with write permission; every revision is validated; only
  objects reachable from the history are kept; the pack header is checked before parsing; imported
  ideas get a new UUID and `imported_from`; imported commits are marked and their trailers ignored.
- **Backup and restore:** one archive with database, repositories, key and journal; writes pause
  briefly for consistency; restore runs offline and keeps the replaced data.

## Consequences

- Described in [operations.md](../operations.md) and [storage.md](../storage.md).

---

[ADRs](index.md) · [Deutsch](../../de/adr/0012-data-lifecycle.md)
