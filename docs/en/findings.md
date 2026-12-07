# Findings

Risks, limits and open items that operators and maintainers should know. Security findings of the
review are fixed and listed in [quality.md](quality.md#security-review).

## Open items

| Item                            | Notes                                                                                                                                                                          |
| ------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Image not published yet         | `ghcr.io/jmatthiesen81/gopensieve` (repository `github.com/jmatthiesen81/GoPensieve`); `1.0.0-rc1` is prepared, Docker Hub (`netinventors`) follows later                      |
| Client checks pending           | MCP Inspector, claude.ai connector, ChatGPT need a public https instance                                                                                                       |
| Scans not run locally yet       | govulncheck (v1.10.0) and Trivy (trivy-action v0.36.0) run in CI before every image                                                                                            |
| Comment in `.env.local.example` | Still says that invitation links are shown without SMTP; since the security fixes this applies to administrators only                                                          |
| Audit log retention             | Not configurable yet: the audit log grows without limit; the former concept asked for a configurable retention. Needs an ADR or an implementation before 1.0                   |
| Secret detection                | Not implemented: the former concept listed detecting secrets in written documents as an additional protection layer against credential leaks. Needs an ADR (implement or drop) |
| Publisher                       | Name and license are decided ([ADR 0013](adr/0013-name-and-license.md)); the publisher of official releases is open ([roadmap.md](roadmap.md#open-topics))                     |

## Limits by design

- **One instance per data directory.** No horizontal scaling; capacity is bounded by the disk
  (`fsync` per commit, about 65 commits per second on the test machine) and the CPU for reading
  ([quality.md](quality.md#capacity)).
- **Names in team histories.** After an account deletion, Git histories of team workspaces keep the
  old display name; the web interface hides it. Removing it needs the operator procedure in
  [operations.md](operations.md#personal-data-in-the-git-history-of-team-workspaces).
- **Backups contain deleted data** until they expire; the deletion journal deletes it again after a
  restore. Retention belongs into the privacy information.
- **No CAPTCHA.** Public registration is limited by verification, rate limits and `INSTANCE_MAX_USERS`.
- **Imported history is not verified.** Author names and trailers of imported commits come from the
  source; the interface marks them "imported".
- **Operator trust.** Administrators with file system access can read and change everything; there
  is no cryptographic isolation from the operator.

## Dependencies

- **go-git** allocates its pack index for the object count in the pack header before reading any
  object; GoPensieve checks the header first (at most 500,000 objects). Worth reporting upstream.
- go-git's own compare-and-swap of refs is not crash-safe; GoPensieve uses its own lock-file update
  ([ADR 0001](adr/0001-go-git-storage.md)).
- fosite has no Dynamic Client Registration or Client ID Metadata Documents, hence the own
  authorization server ([ADR 0002](adr/0002-oauth-authorization-server.md)); it follows the OAuth
  security BCP and is covered by attack tests, but it is code to maintain.

---

[Index](index.md) · [Deutsch](../de/findings.md)
