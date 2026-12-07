<!--
  Docker Hub description of netinventors/gopensieve.

  Published by .github/workflows/dockerhub-description.yml on every push to
  canon that changes this directory, once the repository variable
  DOCKERHUB_ENABLED is true. Docker Hub does not resolve relative links, so
  use absolute URLs (GitHub links point to the canon branch).
  Limit: 25,000 bytes. The short description lives in short-description.txt
  (max. 100 bytes). Source of the content: README.md and docs/en/.
-->

# GoPensieve

A self-hosted, MCP-native store for ideas and concepts.

- **AI agents write:** Claude, ChatGPT and IDE agents capture, consolidate and update ideas over the Model Context Protocol (Streamable HTTP with OAuth 2.1). Twelve tools cover search, context, documents, decisions, open questions, progress reports, history, diffs and restore.
- **Git keeps everything:** every idea is its own Git repository; every change is a commit with full history, readable without GoPensieve.
- **People read:** a fast, read-only web interface in English and German shows ideas, documents, history and side-by-side diffs.
- **Multi-user:** personal and team workspaces with roles, restricted ideas, invitations, two-factor authentication, quotas, export and import, account deletion with a deletion journal, backup and restore.

Go · SQLite · Git · one container · no external services at runtime.

**Source code and full documentation:** [github.com/jmatthiesen81/GoPensieve](https://github.com/jmatthiesen81/GoPensieve)

## Tags

| Tag            | Content                                                                      |
| -------------- | ---------------------------------------------------------------------------- |
| `1`            | Recommended. Latest 1.x release: fixes and new features, no breaking changes |
| `1.0`          | Latest patch release of a minor version                                      |
| `1.0.0`        | A fixed release                                                              |
| `1.0.0-rc1`    | A release candidate, for testing only                                        |
| `latest`       | Latest release                                                               |
| `edge`         | Latest untested state of the main branch, for test servers only              |
| `sha-<commit>` | A specific commit of the main branch                                         |

All images are multi-arch (`linux/amd64`, `linux/arm64`), include an SBOM and build provenance, and are scanned for vulnerabilities before they are published. The same images are published as `ghcr.io/jmatthiesen81/gopensieve`.

## Quick start with Docker Compose

1. **Get the configuration files** from the repository: [`compose.yaml`](https://github.com/jmatthiesen81/GoPensieve/blob/canon/compose.yaml), [`.env`](https://github.com/jmatthiesen81/GoPensieve/blob/canon/.env) (shared defaults) and [`.env.local.example`](https://github.com/jmatthiesen81/GoPensieve/blob/canon/.env.local.example). Copy the latter to `.env.local` and set at least `APP_BASE_URL` and `PRIVACY_URL`. To use this image instead of ghcr.io, set `image: netinventors/gopensieve:1` in `compose.yaml`.
2. **Start:**

   ```bash
   mkdir -p volumes/gopensieve
   docker compose up -d
   ```

3. **Create the first administrator** (the password is prompted):

   ```bash
   docker compose exec gopensieve /gopensieve admin create --email you@example.org --name "Your Name"
   ```

4. **Sign in** at `APP_BASE_URL/login` and set up two-factor authentication. Then connect an MCP client, for example Claude Code:

   ```bash
   claude mcp add --transport http gopensieve https://ideas.example.org/mcp
   claude mcp login gopensieve
   ```

For access from other machines, put a TLS reverse proxy in front; the compose file contains an optional Caddy profile with automatic certificates. Details: [Operations](https://github.com/jmatthiesen81/GoPensieve/blob/canon/docs/en/operations.md).

## Plain `docker run`

```bash
mkdir -p data
docker run -d --name gopensieve --restart unless-stopped \
  --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp \
  --cap-drop ALL --security-opt no-new-privileges:true \
  -v "$PWD/data:/data" -p 127.0.0.1:8080:8080 \
  -e APP_BASE_URL=http://localhost:8080 \
  -e PRIVACY_URL=https://www.your-company.example/privacy \
  netinventors/gopensieve:1
```

To look at the interface with sample data, without login and storage: `docker run --rm -p 127.0.0.1:8081:8080 netinventors/gopensieve:1 demo`, then open http://localhost:8081.

## Configuration

All settings are environment variables, validated at startup. The most important ones:

| Variable                              | Default                 | Meaning                                                                         |
| ------------------------------------- | ----------------------- | ------------------------------------------------------------------------------- |
| `APP_BASE_URL`                        | `http://localhost:8080` | Public URL (https except for localhost); basis of links, OAuth and `/mcp`       |
| `PRIVACY_URL`                         | –                       | Link to the privacy information of the instance (required)                      |
| `IMPRINT_URL`                         | –                       | Legal notice (required for public registration)                                 |
| `REGISTRATION_MODE`                   | `disabled`              | `disabled`, `invite` or `public` (public needs SMTP and email verification)     |
| `MFA_REQUIRED`                        | `admins`                | Who must use two-factor authentication: `none`, `admins`, `all`                 |
| `APP_DEFAULT_LOCALE`                  | `en`                    | Interface language when neither account, cookie nor browser decide (`en`, `de`) |
| `TRUSTED_PROXIES`                     | –                       | Reverse proxies that may set `X-Forwarded-For`                                  |
| `SMTP_HOST`, `SMTP_FROM` …            | –                       | Mail delivery for invitations, verification and password reset                  |
| `WORKSPACE_DEFAULT_MAX_STORAGE_BYTES` | `536870912`             | Storage per workspace, including the Git history                                |

All options with their defaults: [Configuration](https://github.com/jmatthiesen81/GoPensieve/blob/canon/docs/en/dotenv.md).

## Data and container

- All data is in `/data`: Git repositories, SQLite database (WAL), the key for the two-factor secrets and backups. Mount a host directory there; the image declares no `VOLUME`.
- Runtime image `distroless/static-debian13:nonroot` (about 25 MB). It runs as any non-root user and works with a read-only root file system.
- Only one container may use a data directory; a second one refuses to start.
- Built-in health check (`gopensieve healthcheck`), endpoints `/healthz` and `/readyz`. `SIGTERM` shuts down gracefully.

## Common commands

```bash
docker exec gopensieve /gopensieve status                 # state of the instance
docker exec gopensieve /gopensieve backup nightly         # complete backup to /data/backups
docker exec gopensieve /gopensieve reindex                # rebuild the search index
docker exec gopensieve /gopensieve quota <workspace id>   # show or change a workspace quota
docker exec gopensieve /gopensieve version
```

Restore a backup with the server stopped: `docker run --rm … netinventors/gopensieve:1 restore <file>`. Details: [Backup and restore](https://github.com/jmatthiesen81/GoPensieve/blob/canon/docs/en/operations.md#backup-and-restore).

## Documentation

[Overview](https://github.com/jmatthiesen81/GoPensieve/blob/canon/docs/en/overview.md) ·
[Operations](https://github.com/jmatthiesen81/GoPensieve/blob/canon/docs/en/operations.md) ·
[MCP interface](https://github.com/jmatthiesen81/GoPensieve/blob/canon/docs/en/mcp.md) ·
[Security](https://github.com/jmatthiesen81/GoPensieve/blob/canon/docs/en/security.md) ·
[Changelog](https://github.com/jmatthiesen81/GoPensieve/blob/canon/CHANGELOG.md) ·
also in German: [Dokumentation](https://github.com/jmatthiesen81/GoPensieve/blob/canon/docs/de/index.md)

## License

[MPL-2.0](https://github.com/jmatthiesen81/GoPensieve/blob/canon/LICENSE). The license covers the code, not the name or the logo; Net Inventors GmbH holds the usage rights to the logo.
