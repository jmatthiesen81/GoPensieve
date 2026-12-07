# Development

How the code is organized, how to build and test it, and how changes are decided and released.
Go is not required on the host: every Go command runs in the official Go image.

## Requirements

- Docker with Compose 2.24 or newer (`env_file` with `path`/`required`).
- Optional: ImageMagick 7 for `make icons`; `git` on the host for the operator procedures.

## Commands

| Command                                           | Purpose                                                                                                    |
| ------------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| `make test`                                       | All tests with the race detector, including translation completeness                                       |
| `make vet`                                        | `gofmt` check and `go vet`                                                                                 |
| `make fmt`                                        | Format the code                                                                                            |
| `make fuzz`                                       | Every fuzz target for `FUZZTIME` (default 30 s)                                                            |
| `make vuln`                                       | govulncheck: known vulnerabilities in dependencies                                                         |
| `make scan`                                       | Build the image and scan it with Trivy                                                                     |
| `make build`, `make up`, `make down`, `make logs` | Build and run the instance with Docker Compose                                                             |
| `make pull`                                       | Run the published image instead of building                                                                |
| `make demo`                                       | Demo with sample data on port 8081                                                                         |
| `make icons`                                      | Regenerate web icons from `assets/brand`                                                                   |
| `go run ./tests/load -tenants 20`                 | Load test ([quality.md](quality.md#capacity))                                                              |
| `go run ./tests/mcpcall -url … -calls calls.json` | Call MCP tools of an instance with OAuth                                                                   |
| `go run ./tests/interop`                          | Authorization server and MCP endpoint with a fixed test user, for interoperability tests with real clients |

Without make, the Go commands run like this:

```sh
docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/gocache \
  -v "$PWD":/src -w /src golang:1.27 go test -race ./...
```

## Code organization

The package layout is described in [architecture.md](architecture.md#project-layout). Conventions:

- **Services own the rules.** Every use case and every permission check lives in
  `internal/service`. Web, MCP and CLI only translate requests and errors; they never talk to SQL or
  Git directly.
- **Domain without infrastructure.** `internal/domain` knows no HTTP, MCP or SQL types.
- **Typed errors.** Services return `ErrNotFound`, `ErrForbidden`, `ErrInvalid`, `ErrLimitExceeded`,
  `RevisionConflict` …; adapters map them to HTTP statuses or MCP error codes. User errors carry a
  translation key (`internal/apperr`).
- **Interfaces only at real boundaries** (e.g. `view.Source` for demo and live data, the mail
  notifier); not for every function.
- **Real storage in tests.** Tests use temporary Git repositories and SQLite databases, not mocks of
  the storage layer.
- **No placeholders in production code.** No mocks, stubs, `TODO` implementations or permanently
  disabled features. Features that are not finished stay out of the interface.
- **Texts in catalogs.** Every visible text is a translation key in `en.json` and `de.json`; tests
  fail on missing or unused keys.
- **Migrations are append-only** once released: a new numbered file in
  `internal/storage/sqlitedb/migrations`, never a change to a released one.
- **Comments explain why**; references point to the topic documents in `docs/en/`.

## Tests

The test strategy, isolation matrix, fuzz targets, scans, load test and the acceptance criteria are
described in [quality.md](quality.md). Every change keeps `make vet` and `make test` green; changes
to an access path extend the isolation tests.

## Continuous integration and releases

`.github/workflows/release.yml`:

| Job     | Runs                                                                                                                                                            |
| ------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `test`  | `gofmt`, `go vet`, `go test -race`, govulncheck                                                                                                                 |
| `fuzz`  | Every fuzz target for 30 seconds                                                                                                                                |
| `image` | Build, Trivy scan (HIGH/CRITICAL with fix stops), multi-arch build `linux/amd64` + `linux/arm64`, push to `ghcr.io/<owner>/gopensieve` with SBOM and provenance |

Pull requests run tests and a test build without publishing. Image tags:

| Trigger                 | Tags                          |
| ----------------------- | ----------------------------- |
| Push to `canon`         | `edge`, `sha-<commit>`        |
| Tag `1.2.3`             | `1.2.3`, `1.2`, `1`, `latest` |
| Pre-release `1.1.0-rc1` | only `1.1.0-rc1`              |
| `0.x`                   | no major tag                  |

Release tags have no `v` prefix. The version is embedded with `-ldflags -X` and shown by
`gopensieve version`. Dependabot updates Go modules, GitHub Actions and base images weekly.

### Changelog and releases

[CHANGELOG.md](../../CHANGELOG.md) follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)
and Semantic Versioning. Every user-visible change adds a line under `[Unreleased]` (Added, Changed,
Fixed, Security …).

- **Release candidate:** tag `1.0.0-rc1` and push it. The CI builds and scans the image, publishes
  only the tag `1.0.0-rc1` and creates a GitHub pre-release; its notes are the `[Unreleased]` section
  (or a `[1.0.0-rc1]` / `[1.0.0]` section if present), followed by GitHub's generated notes.
- **Release:** rename `[Unreleased]` to `[1.0.0] - YYYY-MM-DD`, add a new empty `[Unreleased]`, commit,
  tag `1.0.0` and push. A release tag without its own section stops the CI before the builds
  (`scripts/changelog-section.sh`).

```sh
scripts/changelog-section.sh 1.0.0-rc1      # preview the release notes
git tag 1.0.0-rc1 && git push origin 1.0.0-rc1
```

**Docker Hub** (`netinventors/gopensieve`): prepared, not enabled yet. When the repository variable
`DOCKERHUB_ENABLED` is `true`, the release workflow pushes the same tags to Docker Hub, and
`.github/workflows/dockerhub-description.yml` publishes the description from `.github/dockerhub/`
(`README.md` for the full description, `short-description.txt` with at most 100 bytes). Both need the
repository secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`; pushing images needs a token with read
and write access, updating the description one with read, write and delete and a user with admin
rights on the repository. Docker Hub does not resolve relative links, so the description uses
absolute URLs.

## Decisions

Changes to scope, architecture, interfaces, data formats or security rules are proposed, decided and
tracked as architecture decision records in [adr/](adr/index.md). Code and documentation follow an
accepted ADR; an ADR is marked implemented when both are done.

---

[Index](index.md) · [Deutsch](../de/development.md)
