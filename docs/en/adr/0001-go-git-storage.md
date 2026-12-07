# ADR 0001: go-git for repository storage

Status: implemented · 2026-12-05 · accepted in phase 0

## Context

Every idea is a bare Git repository ([storage.md](../storage.md)). We need atomic
multi-file commits without a working tree, a compare-and-swap update of
`main`, history, diffs, and Git bundles for export and import. The choice
also decides the runtime image: a pure-Go library keeps it distroless.

## Decision

Use go-git v5 (`github.com/go-git/go-git/v5`) for objects, trees, commits and
history, with three additions of our own in `internal/storage/gitrepo`:

1. **Ref update via Git's lock file protocol.** go-git's own compare-and-swap
   truncates and rewrites the ref file in place; a crash in between would
   leave an empty ref. We write `refs/heads/main.lock` exclusively, check the
   old value, fsync and rename, like Git itself.
2. **`syncfs` before every ref update**, so a published commit never points to
   objects lost in a power failure.
3. **Bundle codec.** go-git cannot read or write bundles. We write v2 bundles
   with go-git's packfile encoder and read v2/v3 bundles into a temporary
   repository, validating every revision before publishing.

## Verified

- 16 concurrent writers with the same base: exactly one commit, 15 conflicts.
- `git fsck --strict` passes; bundles clone with `git clone`, bundles made by
  `git bundle create` import.
- Symlinks, submodules, executables or invalid paths anywhere in an imported
  history are rejected without leaving a repository behind.

## Consequences

- The runtime image stays `distroless/static` (no Git binary, no shell).
- Packed refs or `git gc` from outside are not expected; reading handles
  packed refs, writing always creates loose refs.

---

[ADRs](index.md) · [Deutsch](../../de/adr/0001-go-git-storage.md)
