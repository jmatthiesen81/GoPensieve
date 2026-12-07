# Architecture

GoPensieve is one Go process with three adapters (MCP, web, CLI) on top of shared application
services. Content lives in one bare Git repository per idea, everything else in SQLite.

## Components

```mermaid
flowchart TD
    C[MCP clients: Claude, ChatGPT, IDE agents] -->|HTTPS, Streamable HTTP, OAuth 2.1| M[MCP adapter /mcp]
    H[People in the browser] -->|HTTPS, session cookie| W[Web interface and administration]
    O[Operator] -->|admin socket| L[CLI: status, backup, restore …]
    M --> S[Application services]
    W --> S
    L --> S
    S --> P[Policy: workspaces, roles, grants, quotas]
    S --> G[Git storage: one repository per idea]
    S --> D[SQLite: identities, permissions, index, journal]
    G --> I[Indexer and reconciliation]
    I --> D
```

| Component            | Package                                       | Responsibility                                                                       |
| -------------------- | --------------------------------------------- | ------------------------------------------------------------------------------------ |
| MCP adapter          | `internal/mcpserver`                          | Twelve tools with strict JSON schemas, rate limit per user ([mcp.md](mcp.md))        |
| OAuth server         | `internal/oauth`                              | Authorization server for MCP clients: discovery, registration, PKCE, tokens          |
| Web interface        | `internal/web`, `web/`                        | Read-only views, account and workspace management, import, export ([web.md](web.md)) |
| CLI and admin socket | `cmd/gopensieve`, `internal/adminsock`        | Server start, administration commands through the running server                     |
| Application services | `internal/service`                            | All use cases and every permission check; adapters contain no business logic         |
| Git storage          | `internal/storage/gitrepo`                    | Atomic commits, compare-and-swap of `main`, history, diffs, bundles                  |
| SQL store            | `internal/store`, `internal/storage/sqlitedb` | Accounts, workspaces, registry, index, operations, migrations                        |
| Wiring               | `internal/app`                                | Configuration, startup recovery, background jobs, backup and restore                 |

Business logic, permission checks, Git access and indexing live in the services, never in HTTP
handlers. Web and MCP use the same rules. Only MCP clients write content; administrative web actions
may revoke tokens or manage members, but never edit documents.

## Request paths

- **MCP:** the bearer token is verified (resource, scopes, expiry), the per-user rate limit applies,
  the tool handler builds a principal (user, client, grant workspaces, scopes) and calls a service.
- **Web:** the session cookie identifies the user; every form carries a CSRF token and is checked for
  same origin. Browser sessions are principals without a grant: they may read, never write content.
- **CLI:** commands go through the admin unix socket of the running server; without a server, the CLI
  opens the data directory itself (protected by the instance lock).

A write runs through one changeset engine regardless of the tool: permission and quota checks,
repository lock, compare-and-swap on `main`, index update. The details are in
[storage.md](storage.md#atomic-writes).

## Single instance

Exactly one process uses a data directory; there is no multi-writer clustering. This is enforced:

- At start, the process takes an exclusive `flock` on `<data>/.instance.lock` before migrations or
  recovery run. A second process stops with a clear message. The operating system releases the lock
  after a crash.
- The lock file names host, PID, start time and version; `/readyz` is ready only while the lock is held.
- Network file systems (NFS, SMB), on which `flock` and SQLite WAL are unreliable, are refused.
- Because one process writes, quota reservations and the serialization of permission changes with
  ref updates use in-process locks.
- Updates are stop-and-start, never two containers on the same directory.

## Technology

| Area         | Choice                                                                                                                       |
| ------------ | ---------------------------------------------------------------------------------------------------------------------------- |
| Language     | Go 1.27, standard library `net/http` (no web framework)                                                                      |
| MCP          | Official SDK `github.com/modelcontextprotocol/go-sdk` v1.9, Streamable HTTP                                                  |
| Git          | go-git v5 with own lock-file ref update and bundle codec ([ADR 0001](adr/0001-go-git-storage.md))                            |
| Database     | `modernc.org/sqlite` (pure Go), WAL, foreign keys, own migrator, FTS5 ([ADR 0003](adr/0003-sqlite-search-and-migrations.md)) |
| OAuth        | Own authorization server ([ADR 0002](adr/0002-oauth-authorization-server.md))                                                |
| Web          | `html/template`, plain CSS and a small script, strict Content Security Policy ([ADR 0009](adr/0009-web-stack.md))            |
| Markdown     | Goldmark with GFM, sanitized with bluemonday                                                                                 |
| Passwords    | Argon2id (`golang.org/x/crypto`)                                                                                             |
| Translations | JSON catalogs embedded with `go:embed` ([ADR 0010](adr/0010-translations.md))                                                |
| Logging      | `log/slog`, JSON                                                                                                             |
| Delivery     | Multi-arch OCI image on `distroless/static-debian13:nonroot`, static binary (`CGO_ENABLED=0`)                                |

No CDN or other external service is needed at runtime. Optional outbound connections: SMTP for mail,
and fetching client metadata documents when an MCP client registers by URL.

## Project layout

| Path                                          | Content                                                        |
| --------------------------------------------- | -------------------------------------------------------------- |
| `cmd/gopensieve`                              | Binary: server, demo and administration commands               |
| `internal/app`                                | Wiring, background jobs, backup and restore                    |
| `internal/service`                            | Use cases: policy, changesets, quotas, export/import, deletion |
| `internal/domain`                             | Idea, documents, schemas, validation (no HTTP or SQL)          |
| `internal/store`                              | SQL access                                                     |
| `internal/storage`                            | Git repositories, path rules, SQLite and migrations            |
| `internal/oauth`                              | OAuth 2.1 authorization server                                 |
| `internal/mcpserver`                          | MCP endpoint and tools                                         |
| `internal/web`, `internal/view`               | HTTP handlers, read models, rendering                          |
| `internal/auth`                               | Passwords, TOTP, secret box                                    |
| `internal/i18n`                               | Translation catalogs and their tests                           |
| `internal/markdown`, `internal/textdiff`      | Safe Markdown rendering, line diffs                            |
| `internal/config`                             | Typed configuration, validated at start                        |
| `internal/instancelock`, `internal/adminsock` | Single-instance lock, admin socket                             |
| `internal/demo`                               | Sample data for `gopensieve demo`                              |
| `web/`                                        | Embedded templates, CSS, JavaScript and icons                  |
| `tests/`                                      | Load test, MCP client tool, interoperability harness           |

Domain and services know no HTTP or MCP request types. Errors are typed in the services and
translated at the adapter boundary. See [development.md](development.md) for conventions.

## References

- MCP specification: https://modelcontextprotocol.io/specification/
- Go SDK: https://github.com/modelcontextprotocol/go-sdk
- Git objects: https://git-scm.com/book/en/v2/Git-Internals-Git-Objects
- go-git: https://github.com/go-git/go-git
- SQLite FTS5, WAL, backup: https://www.sqlite.org/fts5.html, https://www.sqlite.org/wal.html, https://www.sqlite.org/backup.html
- OAuth 2.0 Security Best Current Practice: https://www.rfc-editor.org/rfc/rfc9700
- OWASP ASVS: https://owasp.org/www-project-application-security-verification-standard/
- Goldmark: https://github.com/yuin/goldmark

---

[Index](index.md) · [Deutsch](../de/architecture.md)
