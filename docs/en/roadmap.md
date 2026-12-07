# Roadmap

Where GoPensieve stands, what is missing for release 1.0, and which topics are planned afterwards.
New work starts with an ADR ([adr/](adr/index.md)).

## Release 1.0

Release 1.0 contains the complete scope; there is no release with reduced functionality
([ADR 0004](adr/0004-release-scope.md)). Requirement levels used so far:

- **Must** and **should**: part of release 1.0. A deviation from a "should" needs a documented
  reason in an ADR, never silently.
- **Can**: after release 1.0 (see below).

No requirement may be dropped with reference to a phase, replaced by placeholders, mocks, stubs or
`TODO` implementations, or hidden behind a permanently disabled feature flag. Release 1.0 is reached
when the Definition of Done is met ([quality.md](quality.md#definition-of-done)); a version tag
`1.0.0` publishes the image.

## Phases

The phases defined the order of implementation, not the scope. From phase 1 on, every push to the
main branch produced a runnable `edge` image.

| Phase                              | Content                                                                               | State                           |
| ---------------------------------- | ------------------------------------------------------------------------------------- | ------------------------------- |
| 0 – Technical validation           | OAuth, MCP compatibility, go-git, SQLite with FTS5 trigram                            | done 2026-12-05 (ADR 0001–0003) |
| 1 – Core foundation                | Git storage, tenants, accounts, workspaces, roles                                     | done                            |
| 2 – Authentication and security    | Registration, OAuth, MFA, email verification, concept permissions                     | done                            |
| 3 – MCP integration                | Tools, changesets, consolidation rules, structured documents                          | done 2026-12-06                 |
| 4 – Web interface                  | Dashboard, search, Markdown, history, diffs, languages, accessibility                 | done 2026-12-06                 |
| 5 – Operations and data management | Quotas, abuse protection, account deletion, import/export, backup                     | done 2026-12-06                 |
| 6 – Quality assurance              | Isolation and security tests, security review, fuzzing, scans, load tests, acceptance | done 2026-12-07                 |

GoPensieve documents its own development: the concept was imported as the first idea, and progress
reports are recorded in it over MCP.

### Open before 1.0

- Release candidate `1.0.0-rc1` to test the published image ([development.md](development.md#changelog-and-releases)), then the
  release `1.0.0`; Docker Hub (`netinventors/gopensieve`) later.
- Checks with MCP Inspector, the claude.ai connector and ChatGPT on an instance reachable over https
  ([quality.md](quality.md#mcp-clients)).
- Decisions on two requirements of the former concept that are not implemented: configurable
  retention of the audit log, and secret detection in written documents ([findings.md](findings.md#open-items)).

## After release 1.0

Candidates; each needs an accepted ADR before implementation:

| Topic                                    | Notes                                                                                                                                                                                                                                                                                                                                                |
| ---------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Git remote synchronization               | Per idea a private GitLab/GitHub repository, asynchronous push after each commit; local storage stays authoritative; no automatic pull or force push; sync status, retry with backoff, alarm on diverging history; credentials with minimal rights; only for explicitly enabled ideas; no replacement for backups (`GIT_REMOTE_ENABLED` is reserved) |
| Branches and controlled merging          | Alternative versions of an idea                                                                                                                                                                                                                                                                                                                      |
| Transfer of ideas between workspaces     | Today: export and import as a copy with a new UUID                                                                                                                                                                                                                                                                                                   |
| OIDC sign-in                             | No automatic account linking based on unverified email addresses                                                                                                                                                                                                                                                                                     |
| Passkeys / WebAuthn                      | In addition to TOTP                                                                                                                                                                                                                                                                                                                                  |
| Public sharing of single ideas           | Today no content is ever public                                                                                                                                                                                                                                                                                                                      |
| Service credentials for automated agents | Narrow, time-limited credentials instead of personal grants; never a shared admin token                                                                                                                                                                                                                                                              |
| MCP resources and prompts                | e.g. prompts `consolidate_idea`, `resume_project`, `report_progress`                                                                                                                                                                                                                                                                                 |
| Webhooks, Slack                          | Notifications about changes                                                                                                                                                                                                                                                                                                                          |
| Further interface languages              | Catalog files only, no code change                                                                                                                                                                                                                                                                                                                   |
| Semantic search                          | Optional, without making an external AI service mandatory                                                                                                                                                                                                                                                                                            |
| CAPTCHA for public registration          | Would need an external service; today `INSTANCE_MAX_USERS` and rate limits                                                                                                                                                                                                                                                                           |
| Immutable external audit trail           | For stronger evidence against administrators with file system access                                                                                                                                                                                                                                                                                 |
| Mermaid rendering                        | Only in a safe, isolated configuration                                                                                                                                                                                                                                                                                                               |

## Open topics

| Topic                          | State                                                                               |
| ------------------------------ | ----------------------------------------------------------------------------------- |
| Product name                   | Decided: GoPensieve ([ADR 0013](adr/0013-name-and-license.md))                      |
| License                        | Decided: MPL-2.0, commercial use allowed ([ADR 0013](adr/0013-name-and-license.md)) |
| Publisher of official releases | Open; no monetization or SaaS offer assumed                                         |

---

[Index](index.md) · [Deutsch](../de/roadmap.md)
