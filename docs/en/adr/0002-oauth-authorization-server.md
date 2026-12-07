# ADR 0002: Integrated OAuth authorization server

Status: implemented · 2026-12-05 · accepted in phase 0

## Context

The MCP endpoint is an OAuth protected resource ([security.md](../security.md#mcp-authorization)). The official
MCP Go SDK (v1.9.0, protocol versions up to 2026-07-28) provides the resource
server side (bearer middleware, protected resource metadata) and a client,
but no authorization server. MCP clients register either with a Client ID
Metadata Document (CIMD) or with Dynamic Client Registration (DCR).

ory/fosite was the candidate library. Its last release (v0.49.0) dates from
December 2024, it pulls in many outdated dependencies and supports neither
DCR nor CIMD, which we would have to build anyway.

## Decision

Implement a narrow authorization server in `internal/oauth`, strictly along
the standards, with standard-library cryptography only:

- Authorization code flow with PKCE S256 only (no implicit, no password, no plain PKCE).
- DCR (RFC 7591) and CIMD with an SSRF-protected fetcher (https, public IPs, 5 KiB, no redirects).
- Resource indicators (RFC 8707), `iss` response parameter (RFC 9207), metadata (RFC 8414), revocation (RFC 7009).
- Opaque random tokens with prefixes (`gpa_`, `gpr_`, …), stored as SHA-256 hashes.
- Refresh token rotation; reuse of a refresh token or an authorization code revokes the whole grant.
- Grants are bound to workspaces chosen on the consent page.

Login, consent rendering and workspace lists are injected interfaces, so
sessions and templates stay in the application.

## Verified

- End-to-end with the SDK's OAuth client: DCR and CIMD, discovery, PKCE,
  consent, token exchange, tool call; only granted workspaces are visible.
- **Claude Code 2.1** connects and calls tools. It uses CIMD
  (`client_id=https://claude.ai/oauth/claude-code-client-metadata`), sends
  `resource`, `offline_access` and `prompt=consent`.
- Attacks rejected: wrong PKCE verifier, code reuse, redirect URI mismatch,
  unregistered redirect URIs (error page, no redirect), cross-site consent,
  wrong resource, refresh token replay, locked accounts.

## Consequences

- We own the protocol code and its tests; it is limited to what MCP needs.
- ChatGPT and claude.ai connectors must be tested against a publicly reachable
  instance (phase 6).

---

[ADRs](index.md) · [Deutsch](../../de/adr/0002-oauth-authorization-server.md)
