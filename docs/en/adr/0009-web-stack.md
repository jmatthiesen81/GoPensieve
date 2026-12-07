# ADR 0009: Server-rendered web interface without frontend framework

Status: implemented · 2026-12-05 · technical decision in phase 1, interface approved by the maintainer

## Context

The concept proposed Go templates with HTMX and Tailwind CSS. The interface is read-only, must work
with a strict Content Security Policy, and must not load anything from external sources.

## Decision

- Pages are rendered on the server with `html/template`; plain CSS with custom properties for the
  brand colors and light/dark schemes; one small script for theme, menu and the polling of pending
  exports.
- No HTMX, no Tailwind, no build step for assets; asset URLs carry a content hash for caching.
- Content Security Policy without inline scripts or styles; no external resources.

## Alternatives

- HTMX and Tailwind: not needed for a read-only interface; Tailwind would add a build stage.
- A single-page application: more code, an API to secure, no benefit for reading.

## Consequences

- The design is approved and is extended, not restyled ([web.md](../web.md)).

---

[ADRs](index.md) · [Deutsch](../../de/adr/0009-web-stack.md)
