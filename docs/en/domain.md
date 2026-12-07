# Domain model

Workspaces separate tenants; an idea belongs to exactly one workspace and is a versioned set of
Markdown documents with typed metadata. Decisions, open questions and progress reports are
structured documents with fixed schemas.

## Workspaces

A workspace is the business and security boundary between tenants.

- Accounts are unique per instance; one account can be a member of several workspaces.
- Every account receives exactly one **personal workspace** when it is activated, with exactly one
  member. Collaboration happens in **team workspaces**, which permitted users create and to which
  they invite members.
- No visibility between workspaces and no public concepts. Public registration concerns accounts only.
- A workspace has a UUID, type (`personal` or `team`), name, status (`active` or `deleting`),
  creation date, quotas and memberships.
- Every team keeps at least one owner. The last owner cannot be removed before the ownership was
  transferred or the workspace deleted.
- Instance administrators manage accounts, operation and quotas; they do not get read access to
  content. Administrators with file system access to the server remain technically trusted; there
  is no cryptographic isolation from the operator.
- Workspaces and permissions are authoritative SQLite data; no document change over MCP can alter them.
- The workspace is always chosen explicitly, in MCP and in the web interface.

Roles and permissions are described in [security.md](security.md#roles-and-permissions).

## Ideas

An idea is an independent, versioned aggregate: stable UUID, title, slug, summary, status, tags,
relations and any number of documents. "Idea" also covers mature concepts and implemented projects.
The ID never changes; the slug is only for display.

| Status           | Meaning                               |
| ---------------- | ------------------------------------- |
| `idea`           | Raw idea                              |
| `concept`        | Worked-out concept                    |
| `ready`          | Ready for implementation              |
| `in_development` | Being implemented                     |
| `implemented`    | Implemented                           |
| `on_hold`        | Paused                                |
| `archived`       | Archived; hidden in active overviews  |
| `discarded`      | Discarded; hidden in active overviews |

Status changes are deliberate: an agent changes the status only when the user agrees. Archiving is
not deleting; archived and discarded ideas stay searchable.

An idea belongs to one workspace for its whole life. Moving it means export and import as a copy with
a new UUID ([operations.md](operations.md#export-and-import)).

### idea.yaml

Every repository contains `idea.yaml`, validated by the server on every write:

```yaml
schema_version: 1
id: 019a8b2c-0000-7000-8000-000000000001
title: SSH Access Gateway
slug: ssh-access-gateway
summary: Central SSH access to customer servers
status: concept
created_at: 2026-12-05T10:00:00Z
tags: [ssh, security, infrastructure]
relations: []
imported_from: 019a…   # only after an import: ID in the source instance
```

- `id`, `created_at` and `imported_from` are immutable.
- Unknown fields are rejected.
- The workspace is never part of `idea.yaml`: it comes only from the SQL registry. Permissions are
  never stored in documents that MCP clients can change.
- Last change and current commit come from Git.
- MCP clients change `idea.yaml` only through typed metadata (`idea_update` or `meta` of a changeset),
  never by writing the file.

### Relations

Types: `related`, `depends_on`, `extends`, `supersedes`, `integrates_with`. Relations use UUIDs and
point to ideas in the same workspace; self-references and duplicates are rejected. Backlinks come
from the index. A relation never grants access: targets the reader may not read are not shown.

## Documents

Markdown is the primary format, and the set of documents is open. `README.md` is the entry point and
mandatory; further files are created as needed. Only regular `.md` files and `idea.yaml` are allowed
([storage.md](storage.md#path-rules)).

A typical repository:

```text
idea.yaml
README.md
requirements.md
architecture.md
decisions/0001-storage.md
questions/0001-auth.md
progress/2026-12-05-initial.md
```

Decisions, open questions and progress reports live in Git like every other document; there is no
second store for them in SQL. Their format is fixed so that the web interface and `context_get` can
evaluate them reliably.

### Proposals and decisions

Proposals and decisions are strictly separated:

- An agent creates decisions only as `proposed`.
- An agent sets `accepted` or `rejected` only if the user confirmed it explicitly in the conversation;
  `decided_by` records who, when and where.
- An accepted decision is never edited; a new decision with `supersedes` replaces it, and the old one
  becomes `superseded`.
- Progress reports separate claims of the agent (`claimed`) from results backed by tests, CI runs or
  external references (`verified`).

### Structured documents

Structured documents consist of YAML frontmatter and a Markdown body. The server validates the
frontmatter on every write (unknown fields, invalid statuses, IDs or dates lead to `INVALID_INPUT`)
and assigns sequential IDs itself. Every schema carries `schema_version`; a schema change needs a
documented migration.

| Type                    | Path                            | Fields                                                                                                                                                   | Status                                           |
| ----------------------- | ------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------ |
| Decision                | `decisions/NNNN-<slug>.md`      | `id` (`D-0001`), `title`, `status`, `date`, `decided_by`; optional `supersedes`, `superseded_by`, `sources`                                              | `proposed`, `accepted`, `rejected`, `superseded` |
| Open question           | `questions/NNNN-<slug>.md`      | `id` (`Q-0001`), `title`, `status`, `raised_at`; optional `resolved_at`, `resolution`, `related_decisions`                                               | `open`, `answered`, `obsolete`                   |
| Progress report         | `progress/YYYY-MM-DD-<slug>.md` | `id` (`P-…`), `date`, `summary`, `evidence` (list of `type`: `claimed`/`verified`, `ref`); optional `repository`, `commits`, `requirements`, `remaining` | –                                                |
| Requirements (optional) | `requirements.md`               | Sections with anchor IDs `R-0001` …, so progress reports can refer to them                                                                               | –                                                |

Transition rules: `accepted` and `rejected` need `decided_by`; `superseded` needs `superseded_by`;
`answered` needs `resolution`; accepted decisions are final. Free documents (`README.md`,
`architecture.md` …) have no mandatory frontmatter.

```markdown
---
schema_version: 1
id: D-0003
title: go-git instead of the Git binary
status: proposed
date: 2026-12-05
decided_by: null       # accepted/rejected: who, when, source of the confirmation
supersedes: null
sources:
  - https://github.com/go-git/go-git
---

## Context
…
## Decision
…
## Consequences
…
```

---

[Index](index.md) · [Deutsch](../de/domain.md)
