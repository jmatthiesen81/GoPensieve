# Architecture decision records

Every change to the scope, architecture, interfaces, data formats, security rules or operation of
GoPensieve is proposed, decided and tracked as an architecture decision record (ADR). The ADRs and the
topic documents replace the former concept document: the topic documents describe the current state,
the ADRs explain how it was decided.

## Process

```mermaid
flowchart LR
    P[proposed] -->|maintainer agrees| A[accepted]
    P -->|maintainer declines| R[rejected]
    A -->|code, tests and docs done| I[implemented]
    A -.->|replaced by a newer ADR| S[superseded]
    I -.->|replaced by a newer ADR| S
```

1. **Propose.** Copy [template.md](template.md) to `NNNN-<short-english-slug>.md` with the next free
   number, in `docs/en/adr/` and `docs/de/adr/` (same file name). Status `proposed`. Agents may
   propose ADRs; they never set any other status on their own.
2. **Decide.** The maintainer accepts or rejects it. The status line records the decision with date
   and who decided. A rejected ADR stays in the list with its reason, so the question is not raised
   again without new arguments.
3. **Implement.** Code, tests and the affected topic documents follow the accepted ADR. When all are
   done, the status becomes `implemented`.
4. **Replace, never rewrite.** An accepted or implemented ADR is not changed in substance; a new ADR
   supersedes it, and the old one gets `superseded by NNNN`. Corrections of typos and links are fine.

The topic documents in `docs/` always describe the implemented state. A proposed or accepted ADR
that is not implemented yet does not change them.

## Status line

```text
Status: <proposed | accepted | rejected | implemented | superseded by NNNN> · <date> · <who decided or origin>
```

## Records

| ADR                                          | Title                                                        | Status      |
| -------------------------------------------- | ------------------------------------------------------------ | ----------- |
| [0001](0001-go-git-storage.md)               | go-git for repository storage                                | implemented |
| [0002](0002-oauth-authorization-server.md)   | Own OAuth authorization server                               | implemented |
| [0003](0003-sqlite-search-and-migrations.md) | SQLite driver, search, migrations and backup                 | implemented |
| [0004](0004-release-scope.md)                | Complete release 1.0 scope, phases only as order             | implemented |
| [0005](0005-architecture-foundations.md)     | MCP-first, one Git repository per idea, single instance      | implemented |
| [0006](0006-tenancy-and-permissions.md)      | Workspaces as tenant boundary, roles and concept permissions | implemented |
| [0007](0007-registration-default.md)         | Self-registration disabled by default                        | implemented |
| [0008](0008-mcp-interface.md)                | Twelve tools, document schemas, progressive context          | implemented |
| [0009](0009-web-stack.md)                    | Server-rendered web interface without frontend framework     | implemented |
| [0010](0010-translations.md)                 | English and German with JSON catalogs                        | implemented |
| [0011](0011-legal-links-and-throttling.md)   | Mandatory legal links and staged sign-in throttling          | implemented |
| [0012](0012-data-lifecycle.md)               | Deletion, export, import and the deletion journal            | implemented |
| [0013](0013-name-and-license.md)             | Product name GoPensieve, license MPL-2.0                     | implemented |

---

[Index](../index.md) · [Deutsch](../../de/adr/index.md)
