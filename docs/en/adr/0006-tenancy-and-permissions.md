# ADR 0006: Workspaces as tenant boundary, roles and concept permissions

Status: implemented · 2026-12-05 · decided by the maintainer (scope), technical design from the concept

## Context

The same instance serves individuals, teams and public sign-ups. Nobody may see foreign content, also
not through search, history, relations, exports or counts.

## Decision

- Workspaces are the tenant boundary. Every account has exactly one personal workspace; collaboration
  happens in team workspaces. An idea belongs to exactly one workspace for its whole life.
- Workspace roles owner, admin, member, viewer; instance roles admin and member. The instance role
  gives no access to content.
- Ideas can be restricted; members and viewers then need a concept permission (owner, writer,
  reader). Concept permissions never extend the workspace role.
- Every team keeps at least one owner.
- Checks are central in the services, deny by default, on every access path; foreign IDs answer
  `NOT_FOUND`. MCP access is additionally limited to the workspaces and scopes of the grant; new
  memberships never extend a grant.
- No public content in 1.0.

## Consequences

- Described in [domain.md](../domain.md#workspaces) and [security.md](../security.md#roles-and-permissions).
- An isolation test matrix covers every access path ([quality.md](../quality.md)).

---

[ADRs](index.md) · [Deutsch](../../de/adr/0006-tenancy-and-permissions.md)
