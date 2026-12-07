# ADR 0008: Twelve tools, document schemas, progressive context

Status: implemented · 2026-12-05 · from the concept review (version 1.2)

## Context

MCP clients choose worse from long tool lists, and every tool description costs context. Decisions,
questions and progress must be machine-readable for the web interface and for other agents. Agents
often have little context budget.

## Decision

- Twelve tools cover every operation ([mcp.md](../mcp.md#tools)); all write tools use one changeset
  engine. No destructive tools, no command executors.
- Structured documents (decisions, open questions, progress reports) have fixed, versioned YAML
  frontmatter schemas, validated on every write; the server assigns IDs.
- Proposals and decisions are separated: agents create `proposed`; `accepted` and `rejected` need
  explicit confirmation by the user, recorded in `decided_by`. Progress separates `claimed` from
  `verified`.
- `context_get` loads context progressively (`overview`, `standard`, `full`) with a fixed commit and
  `next` hints.

## Consequences

- Described in [mcp.md](../mcp.md) and [domain.md](../domain.md#structured-documents).
- MCP resources and prompts are a later topic ([roadmap.md](../roadmap.md#after-release-10)).

---

[ADRs](index.md) · [Deutsch](../../de/adr/0008-mcp-interface.md)
