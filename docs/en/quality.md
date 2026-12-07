# Quality assurance

🇩🇪 [Deutsche Fassung](../de/quality.md)

How GoPensieve is tested, what was measured, and how each acceptance criterion of release 1.0 is
verified. State: 2026-12-07.

## Test suite

`make test` runs every test with the race detector inside the official Go image; CI runs the same
on every push and pull request. The tests use real temporary Git repositories and SQLite databases,
no mocks of the storage layer.

| Area             | Tests                                                                                                                                                                   |
| ---------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Git storage      | Standard repositories, multi-file commits, compare-and-swap under concurrency, stale locks, unknown IDs, bundle round trips, unsafe histories, unreachable pack objects |
| Changeset engine | Validation, idempotency across restarts, crash after commit before SQL, quotas under parallel load, rate limits                                                         |
| Tenant isolation | Matrix over every read and write path (see below), end to end over MCP with real OAuth tokens and over every web route                                                  |
| OAuth            | Dynamic registration, Client ID Metadata Documents, PKCE and code attacks, refresh rotation and reuse detection, revocation, special-purpose address blocking           |
| Accounts         | Registration modes, invitations, verification, password reset, MFA (TOTP, recovery codes, replay), throttling, deletion and purge                                       |
| Data management  | Export and import round trip into another instance, rejected imports leave nothing behind, backup and restore with deletion journal                                     |
| Web              | Every page in English and German, security headers, open redirects, escaping, CSRF on every form, complete and unused translation keys                                  |

## Tenant isolation and authorization

`internal/service/isolation_test.go` builds a world with two tenants, a team workspace with owner,
member and viewer, a restricted idea and an instance administrator without memberships, and checks
every content path (idea, documents current and historical, history, changeset, diff, entries,
context, access management, export, import, all five write tools):

- another tenant gets `NOT_FOUND` everywhere, also with commit IDs of foreign ideas against its own
  idea; results never contain foreign titles, contents or snippets;
- an MCP grant for workspace A does not reach workspace B, although the user owns B;
- viewers read but every write is `FORBIDDEN`, also with a `writer` concept permission;
- members and viewers without permission do not see restricted ideas in lists, search, dashboard,
  relations, context or counts;
- the instance administrator sees no content;
- removed members and locked accounts lose access at once; a re-invited member gets neither old
  concept permissions nor the old token's workspace back; ready exports are no longer handed out.

The same rules are checked end to end: `internal/mcpserver/isolation_test.go` calls every MCP tool with
real OAuth tokens against foreign workspaces, and `internal/app/isolation_test.go` requests every web
page and posts every form of a foreign workspace as another tenant and as administrator.

## Security review

An independent review of the code (isolation, OAuth, web, file handling, authentication, denial of
service, logging) found no critical or high issues. All findings were fixed and are covered by tests:

| Finding                                                                                                         | Fix                                                                                                       |
| --------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| Oversized objects in a bundle that the history does not reach stay readable (memory)                            | Import keeps only reachable objects; every blob read is bounded                                           |
| Team invitation links without mail replace the email verification                                               | Without mail, new people can only be invited by mail or by an administrator                               |
| Parallel password hashing could exhaust memory                                                                  | At most 4 Argon2id computations at a time; IPv6 limits per /64; 5 self-registrations per address and hour |
| Unlimited unauthenticated client registration                                                                   | Per-address limits on registration, authorization and token endpoints; unused clients removed after 24 h  |
| Export download without the current permission check                                                            | Permission checked again at download                                                                      |
| Concept permissions and grant workspaces survived the removal of a member                                       | Removed together with the membership                                                                      |
| Answers of `entry_record` depended on content before the permission check; `since_commit` without history scope | Permission first; `since_commit` requires `history:read`                                                  |
| `append` could grow a file beyond `MAX_FILE_BYTES`                                                              | Final file sizes are checked                                                                              |
| Repeated reset requests invalidated the link already sent                                                       | During the mail cooldown the sent link stays valid                                                        |
| Imported commits showed foreign author and client data as verified                                              | Commits not written by this instance are marked "imported"; their trailers are ignored                    |
| The metadata fetch address filter missed special-purpose ranges (NAT64, 6to4 …)                                 | Complete list of special-purpose ranges, embedded IPv4 addresses checked                                  |

## Fuzzing

`make fuzz` runs every fuzz target (default 30 s each); CI runs them before every image build.

| Target             | Checks                                                                                                       |
| ------------------ | ------------------------------------------------------------------------------------------------------------ |
| `FuzzClean`        | Accepted paths are relative, normalized, without `.git` or hidden segments, `.md` or `idea.yaml`, idempotent |
| `FuzzParseIdea`    | No panic; valid `idea.yaml` survives a marshal/parse round trip                                              |
| `FuzzStructured`   | Frontmatter, entries and schemas of decisions, questions and progress reports never panic                    |
| `FuzzRender`       | No Markdown produces active content (tags, event handlers, `javascript:`/`data:` links)                      |
| `FuzzParseQuery`   | Only plain word tokens reach the full-text search, at most 8                                                 |
| `FuzzDiff`         | Diffs never panic, counts match the lines                                                                    |
| `FuzzReadZip`      | No unsafe paths, size and file limits hold (zip bombs, zip-slip)                                             |
| `FuzzImportBundle` | No panic, rejected imports leave nothing, accepted imports contain only safe trees                           |

Fuzzing found two defects, both fixed and kept as regression inputs in `testdata/fuzz`:

- A pack header of a few bytes made the Git library allocate memory for billions of objects before
  reading any of them. The pack header is now checked first (at most 500,000 objects per idea).
- One search word such as `a!b!c…` could split into any number of search terms. The limit of 8 terms
  now applies per term.

## Dependency and image scans

| Check       | Where                       | Rule                                                                                       |
| ----------- | --------------------------- | ------------------------------------------------------------------------------------------ |
| govulncheck | `make vuln`, CI job `test`  | Known vulnerabilities in reachable code fail the build                                     |
| Trivy       | `make scan`, CI job `image` | HIGH and CRITICAL vulnerabilities with a fix stop the release before anything is published |
| Dependabot  | `.github/dependabot.yml`    | Weekly updates of Go modules, GitHub Actions and the base images                           |

The runtime image is `distroless/static` with one static binary, no shell and no package manager.

## Capacity

`go run ./tests/load` runs the complete application in-process on a temporary data directory: account
creation, parallel commits of several tenants, contended commits on one shared idea, search and web
page views over HTTP. The numbers include Git, SQLite, Argon2id, the search index and HTML rendering,
not the network or TLS. Measured on 16 CPUs, 30 GiB RAM, local SSD, with `fsync` on every commit,
20 seconds per phase:

| Phase                    | 20 tenants (40 writers) | 50 tenants (100 writers) |
| ------------------------ | ----------------------- | ------------------------ |
| Account creation         | 11 /s, p95 3.6 s        | 11 /s, p95 3.4 s         |
| Commits, own ideas       | 66 /s, p95 1.1 s        | 65 /s, p95 2.5 s         |
| Commits, one shared idea | 17 /s, p95 78 ms        | 13 /s, p95 100 ms        |
| Search                   | 1,026 /s, p95 62 ms     | 1,235 /s, p95 151 ms     |
| Web page views           | 929 /s, p95 131 ms      | 997 /s, p95 294 ms       |
| Memory of the process    | 226 MiB                 | 286 MiB                  |

Reading:

- **Commits** are limited by the durable write (`fsync`) and by `MAX_PARALLEL_WRITES` (8). Beyond
  that, writers wait; latency grows, throughput stays. Agents usually write a few times per minute,
  so even 1 commit per second of all users together is far below this limit.
- **Contended commits** on one idea show the optimistic concurrency at work: every write with an
  outdated `base_commit` gets a revision conflict, none is lost (AC-04). Agents read again and merge.
- **Account creation** is deliberately slow (Argon2id, 64 MiB) and limited to 4 at a time, so
  sign-in floods cannot exhaust the memory.
- **Search and pages** scale with the CPUs; SQLite with WAL serves many readers in parallel.

A single instance comfortably serves teams and small public instances with hundreds of active users.
The limits are the disk (`fsync` rate) for writes and the CPU for reading. Distributed storage or
PostgreSQL are only worth evaluating when these numbers are reached in practice ([ADR 0005](adr/0005-architecture-foundations.md)).

## MCP clients

| Client                       | Status                                                                                                                                                                                             |
| ---------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Claude Code                  | Verified on 2026-12-06 against a running instance: OAuth with Client ID Metadata Document, all tools; the concept was imported as the first idea with decisions, a question and a progress report. |
| Official MCP Go SDK client   | Verified automatically in every CI run: Dynamic Client Registration, Client ID Metadata Document, PKCE, refresh, all twelve tools.                                                                 |
| MCP Inspector                | To verify: Transport "Streamable HTTP", URL `<APP_BASE_URL>/mcp`, sign in with OAuth.                                                                                                              |
| claude.ai (custom connector) | To verify on an instance reachable over https from the internet: Settings → Connectors → add the MCP URL.                                                                                          |
| ChatGPT                      | To verify in the account actually used: availability of custom MCP connectors depends on plan and workspace settings.                                                                              |

`go run ./tests/mcpcall -url <APP_BASE_URL>/mcp -calls calls.json` is a small client for checks of an
instance: it registers itself, opens the consent in the browser and runs the tool calls of a JSON file.
It recorded the progress report of phases 3 to 6 in the GoPensieve idea on 2026-12-07.

Known restrictions: none in the protocol implementation. Cloud clients (claude.ai, ChatGPT) need a
public https address; a `localhost` instance can only be used by local clients.

## Acceptance criteria

Status: ✅ verified by automated tests · 🔶 verified manually · ⏳ requires a check by the operator.

| ID    | Criterion                                                                                                                                                                                                                  | Status | Evidence                                                                                                                                                                             |
| ----- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| AC-01 | An authorized MCP client creates an idea; a standalone, readable Git repository with an initial commit is created.                                                                                                         | ✅     | `TestCreateProducesStandardRepository`, `TestAllToolsEndToEnd`                                                                                                                       |
| AC-02 | A second authorized client finds the idea through full-text search and receives the same current context.                                                                                                                  | ✅     | `TestSecondClientFindsIdeaAndContext` (two registered clients), `TestCreateChangeReadSearch`                                                                                         |
| AC-03 | Two files are updated in exactly one commit; history and diff show both changes.                                                                                                                                           | ✅     | `TestMultiFileCommitHistoryAndDiff`                                                                                                                                                  |
| AC-04 | Two concurrent writes with the same base_commit lead to at most one new head; the other gets a conflict.                                                                                                                   | ✅     | `TestConcurrentWritersSameBase`; load test, phase "one shared idea"                                                                                                                  |
| AC-05 | A repeated request with the same idempotency key creates no further commit, also after a restart.                                                                                                                          | ✅     | `TestIdempotency` (including restart)                                                                                                                                                |
| AC-06 | A simulated crash after the Git commit and before the SQL update loses no content; the index is restored.                                                                                                                  | ✅     | `TestCrashRecovery`                                                                                                                                                                  |
| AC-07 | A historical state is readable; restoring creates a new commit and keeps the history.                                                                                                                                      | ✅     | `TestAllToolsEndToEnd` (`revision_restore` creates a new commit)                                                                                                                     |
| AC-08 | A read-only client can change neither files nor metadata; foreign ideas are not visible, also not through search and diff.                                                                                                 | ✅     | `TestIsolationMatrix`, `TestEveryToolRespectsIsolation`                                                                                                                              |
| AC-09 | Revoking an MCP grant stops further access; browser session and token are separate.                                                                                                                                        | ✅     | `TestRevocationAndLockedAccount`                                                                                                                                                     |
| AC-10 | The web interface shows concept, history and diff but has no write endpoint for content except the import of whole ideas; single documents cannot be edited in the web.                                                    | ✅     | `TestIsolationMatrix` (browser sessions cannot write content); import is the only web write (`TestExportImportAndDeletionThroughWeb`)                                                |
| AC-11 | Path traversal, symlinks, .git paths and oversized input are rejected. Markdown XSS is not executed.                                                                                                                       | ✅     | `TestCleanRejects`, `FuzzClean`, `TestImportBundlesFromGit`, `TestImportRejectsAndReports`, `TestRenderSanitizesHTMLAndScripts`, `FuzzRender`, write limits in `TestWriteValidation` |
| AC-12 | A container restart keeps the data; backup and restore keep history, users and permissions.                                                                                                                                | ✅     | `TestBackupAndRestore`; restarts in `TestIdempotency`, `TestCrashRecovery`                                                                                                           |
| AC-13 | A reindex leaves authorization unchanged; unknown repositories stay locked.                                                                                                                                                | ✅     | `TestReindexAndQuarantine`                                                                                                                                                           |
| AC-14 | Progress reports and architecture decisions are versioned and available to another agent through context_get.                                                                                                              | ✅     | `TestAllToolsEndToEnd` (decisions and progress through `context_get`)                                                                                                                |
| AC-15 | Exported repositories stay readable without GoPensieve with standard Git tools and Markdown editors.                                                                                                                       | ✅     | `TestCreateProducesStandardRepository`, `TestExportImportRoundTrip` (`git bundle list-heads`)                                                                                        |
| AC-16 | Without external AI services, Git remotes or internet access, the local core keeps working.                                                                                                                                | ✅     | The complete test suite passes in a container without network (`docker run --network none`)                                                                                          |
| AC-17 | All three registration modes work; in public mode an unverified account has no workspace access and no MCP grants. Repeated activation creates no second personal workspace.                                               | ✅     | `TestPublicRegistration`, `TestBootstrapAndActivation`                                                                                                                               |
| AC-18 | Two users create ideas with the same title in separate workspaces; UUIDs, commit IDs, search, hit counts, snippets, exports and relations reveal nothing about the other.                                                  | ✅     | `TestIsolationMatrix`, `TestWebIsolation`, `TestTenantIsolation`                                                                                                                     |
| AC-19 | A team invitation is single-use, time-limited and bound to the verified recipient; a viewer cannot write, also not with manipulated permission parameters.                                                                 | ✅     | `TestInvitations`, `TestIsolationMatrix` (viewer with writer permission)                                                                                                             |
| AC-20 | An MCP grant for workspace A gives no access to workspace B, even with a membership there. New memberships do not extend the grant.                                                                                        | ✅     | `TestEveryToolRespectsIsolation`, `TestGrantLosesWorkspaceOnRemoval`, `TestSDKClientWithDynamicRegistration`                                                                         |
| AC-21 | Removing a membership or locking an account stops further access with a previously valid token; a commit prepared in parallel and not yet published is refused if the removal took effect first.                           | ✅     | `TestRevocationStopsAccess`, `TestRevocationAndLockedAccount`; permission re-check before publishing in every write                                                                  |
| AC-22 | Concurrent creations of repositories and changesets respect workspace quotas and global limits; exceeding them publishes no commit.                                                                                        | ✅     | `TestIdeaQuotaUnderParallelLoad`, `TestStorageQuotaUnderParallelLoad`                                                                                                                |
| AC-23 | A workspace owner can transfer ownership; the last owner membership cannot be removed by accident. Team content survives the account deletion of a former member.                                                          | ✅     | `TestTeamRolesAndLastOwner`, `TestAccountDeletionAndRestore`                                                                                                                         |
| AC-24 | Export and deletion cover only authorized data; the deletion job survives a restart and restore respects the deletion journal.                                                                                             | ✅     | `TestAccountDeletionAndRestore`, `TestBackupAndRestore`, `TestExportPermissionsAndLimits`                                                                                            |
| AC-25 | Reindex and restore keep the authoritative workspace assignments and permissions; unknown repositories stay locked.                                                                                                        | ✅     | `TestReindexAndQuarantine`, `TestBackupAndRestore`                                                                                                                                   |
| AC-26 | An instance administrator without workspace membership receives no content through the regular web and MCP interfaces.                                                                                                     | ✅     | `TestIsolationMatrix`, `TestWebIsolation`                                                                                                                                            |
| AC-27 | Public mode without a valid mail configuration is refused; reset and invitation tokens are single-use and expire; rate limits apply.                                                                                       | ✅     | `TestPublicModeRequiresMailAndMFA`, `TestInvitations`, `TestPasswordResetRevokesEverything`, throttling tests                                                                        |
| AC-28 | The same image supports the Personal, Team and Public profiles; isolation and load tests across tenants are documented.                                                                                                    | ✅     | One image for all profiles (configuration tests per mode); isolation and load tests documented above                                                                                 |
| AC-29 | Web interface, sign-in and consent pages and all mails are completely available in English and German; the language follows account, cookie or Accept-Language; the CI test reports no missing or unused translation keys. | ✅     | `TestAllPagesRenderInAllLanguages`, `TestNoUnusedTranslationKeys`, i18n completeness tests                                                                                           |
| AC-30 | Searching "Zugriff" finds a document with "Zugriffsverwaltung", "Strasse" finds "Straße"; English word and prefix search work equally.                                                                                     | ✅     | `TestCreateChangeReadSearch`                                                                                                                                                         |
| AC-31 | An account with MFA can neither sign in to the web nor grant an MCP authorization without a valid TOTP or recovery code; every recovery code works once; MFA_REQUIRED=admins forces the setup before any admin action.     | ✅     | `TestMFA`, `TestMFAEnforcedForAdminsThroughWeb`                                                                                                                                      |
| AC-32 | An exported idea imports into another instance with complete history and gets a new UUID there; an import with a symlink, submodule, .git path or exceeded quota in any revision is refused without leaving data.          | ✅     | `TestExportImportRoundTrip`, `TestImportRejectsAndReports`, `TestImportBundlesFromGit`, `FuzzImportBundle`                                                                           |
| AC-33 | A second process on the same data directory does not start and changes no data; after a crash the instance starts without removing the lock by hand.                                                                       | ✅     | `TestSecondAcquireFails`, `TestCLIWithoutRunningServer`                                                                                                                              |
| AC-34 | An agent cannot create a decision as accepted without decided_by through entry_record; invalid frontmatter of structured documents is refused with INVALID_INPUT.                                                          | ✅     | `TestAllToolsEndToEnd`, `TestValidateStructured`                                                                                                                                     |
| AC-35 | context_get with depth=overview stays within the budget, returns next hints and a fixed commit; parts loaded later refer to the same state.                                                                                | ✅     | `TestAllToolsEndToEnd` (`depth=overview`, `next`, fixed `commit`)                                                                                                                    |
| AC-36 | A concept permission limits members and viewers to released concepts and never extends the workspace role; search, history, diff, export and context respect it.                                                           | ✅     | `TestIsolationMatrix`, `TestRolesAndRestrictedIdeas`                                                                                                                                 |

## Definition of Done

| Item                                                                       | State                                                                                 |
| -------------------------------------------------------------------------- | ------------------------------------------------------------------------------------- |
| Profiles Personal, Team and Public implemented                             | ✅ configuration and tests per mode                                                   |
| All MCP tools working                                                      | ✅ twelve tools, end-to-end tests                                                     |
| Permissions enforced on the server                                         | ✅ central policy, isolation matrix                                                   |
| Tenant isolation proven by automated security tests                        | ✅ service, MCP and web level                                                         |
| No placeholders, mocks or TODOs in production code                         | ✅                                                                                    |
| Web interface, mails and documentation in English and German               | ✅ completeness tests for translations; docs in `docs/en` and `docs/de`               |
| Docker image on ghcr.io for amd64 and arm64, start without source          | ✅ release workflow; ⏳ first publication by the maintainer (push of a version tag)   |
| Installation, configuration, MCP connection, backup and restore documented | ✅ [operations.md](operations.md), [dotenv.md](dotenv.md)                             |
| All acceptance criteria met                                                | ✅ see above                                                                          |
| Compatibility with at least three MCP clients                              | 🔶 Claude Code, MCP Go SDK; ⏳ MCP Inspector, claude.ai, ChatGPT on a public instance |

---

[Index](index.md) · [Deutsch](../de/quality.md)
