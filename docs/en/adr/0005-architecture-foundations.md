# ADR 0005: MCP-first, one Git repository per idea, single instance

Status: implemented · 2026-12-05 · from the requirements of the maintainer and the concept review

## Context

Agents create and refine ideas in conversations; people read and follow them. Content must keep a
complete history, stay readable without GoPensieve, and be hosted by the operator without external
services.

## Decision

- **MCP is the only way to write content.** The web interface is read-only for content; sign-in,
  administration and the import of whole ideas stay interactive.
- **One bare Git repository per idea**, branch `main`, linear history; one write is one commit.
  Git is the authoritative store of content; there is no separate diff or snapshot store.
- **Typed metadata** in `idea.yaml`, content as Markdown, stable UUIDs.
- **SQLite** holds accounts, permissions, technical state and the search index; the tenant
  assignment of ideas lives only there.
- **Shared application services** contain all rules; adapters (MCP, web, CLI) contain none.
- **Single instance per data directory**, enforced by a file lock; no clustering.
- **One static Go binary** with embedded web interface, delivered as a container image; no external
  service at runtime.

## Alternatives

- Content in a database with own versioning: rejected, Git gives history, diffs and portability.
- One repository per workspace: rejected, histories and exports of unrelated ideas would mix.
- Multiple writers on shared storage: rejected for 1.0; capacity of one instance is sufficient
  ([quality.md](../quality.md#capacity)).

## Consequences

- Described in [architecture.md](../architecture.md) and [storage.md](../storage.md).
- Scaling beyond one instance would need a new ADR (e.g. PostgreSQL, distributed storage), only when
  measured demand requires it.

---

[ADRs](index.md) · [Deutsch](../../de/adr/0005-architecture-foundations.md)
