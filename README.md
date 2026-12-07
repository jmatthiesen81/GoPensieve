<p align="center"><img src="assets/brand/logo-text.png" alt="GoPensieve" width="260"></p>

# GoPensieve

Self-hosted, MCP-native store for ideas and concepts. AI agents (Claude, ChatGPT, IDE agents)
capture, consolidate and update ideas over MCP; every idea is its own Git repository with full
history; people read everything in a read-only web interface in English or German.

> **Status:** feature-complete for release 1.0 and quality-assured ([quality](docs/en/quality.md)).
> Open before 1.0: the first image publication and checks with further MCP clients on a public
> instance ([roadmap](docs/en/roadmap.md)).

## Quick facts

| Topic         | Facts                                                                                               |
| ------------- | --------------------------------------------------------------------------------------------------- |
| Stack         | Go 1.27 (one static binary), SQLite (`modernc.org/sqlite`), Git (go-git), MCP Go SDK                |
| Interfaces    | MCP at `/mcp` (Streamable HTTP, OAuth 2.1), web interface, admin CLI                                |
| Delivery      | Multi-arch container image `ghcr.io/jmatthiesen81/gopensieve` (distroless), Docker Compose          |
| Data          | One directory (`./volumes/gopensieve`): Git repositories, database, key, backups                    |
| Runtime needs | No external services; SMTP optional; a TLS reverse proxy for remote access (Caddy profile included) |

## Quick start

Try the interface with sample data (nothing is stored): `make demo`, then http://localhost:8081.

Run an instance:

```bash
cp .env.local.example .env.local   # server-specific values and secrets
mkdir -p volumes/gopensieve
docker compose up -d               # pulls the image; add --build to build from source
docker compose exec gopensieve /gopensieve admin create --email you@example.org --name "Your Name"
```

Set at least `APP_BASE_URL` and `PRIVACY_URL`; self-registration is disabled by default. Sign in at
`APP_BASE_URL/login`, then connect an MCP client, e.g.
`claude mcp add --transport http gopensieve https://ideas.example.org/mcp` and
`claude mcp login gopensieve`. Everything else: [operations](docs/en/operations.md).

## Project structure

| Path                                             | Content                                                             |
| ------------------------------------------------ | ------------------------------------------------------------------- |
| `cmd/`                                           | The `gopensieve` binary: server, demo and administration commands   |
| `internal/`                                      | Application code: services, storage, OAuth, MCP, web, configuration |
| `web/`                                           | Embedded templates, CSS, JavaScript and icons                       |
| `tests/`                                         | Load test, MCP client tool, interoperability harness                |
| `docs/`                                          | Documentation in English and German, architecture decision records  |
| `assets/`                                        | Logo and brand material                                             |
| `scripts/`                                       | Icon generation                                                     |
| `compose.yaml`, `Dockerfile`, `Makefile`, `.env` | Container setup, build and shared defaults                          |

## Documentation

| Topic              | English                                 | Deutsch                                  |
| ------------------ | --------------------------------------- | ---------------------------------------- |
| Index              | [index](docs/en/index.md)               | [Index](docs/de/index.md)                |
| Overview           | [overview](docs/en/overview.md)         | [Überblick](docs/de/overview.md)         |
| Architecture       | [architecture](docs/en/architecture.md) | [Architektur](docs/de/architecture.md)   |
| Domain model       | [domain](docs/en/domain.md)             | [Fachliches Modell](docs/de/domain.md)   |
| Storage and search | [storage](docs/en/storage.md)           | [Speicherung](docs/de/storage.md)        |
| MCP interface      | [mcp](docs/en/mcp.md)                   | [MCP-Schnittstelle](docs/de/mcp.md)      |
| Security           | [security](docs/en/security.md)         | [Sicherheit](docs/de/security.md)        |
| Web interface      | [web](docs/en/web.md)                   | [Weboberfläche](docs/de/web.md)          |
| Operations         | [operations](docs/en/operations.md)     | [Betrieb](docs/de/operations.md)         |
| Configuration      | [dotenv](docs/en/dotenv.md)             | [Konfiguration](docs/de/dotenv.md)       |
| Development        | [development](docs/en/development.md)   | [Entwicklung](docs/de/development.md)    |
| Quality assurance  | [quality](docs/en/quality.md)           | [Qualitätssicherung](docs/de/quality.md) |
| Roadmap            | [roadmap](docs/en/roadmap.md)           | [Roadmap](docs/de/roadmap.md)            |
| Findings           | [findings](docs/en/findings.md)         | [Befunde](docs/de/findings.md)           |
| Decisions (ADRs)   | [adr](docs/en/adr/index.md)             | [ADRs](docs/de/adr/index.md)             |

Changes to scope, architecture, interfaces or security are proposed and decided as ADRs
([process](docs/en/adr/index.md)).

Changes per version: [CHANGELOG.md](CHANGELOG.md).

## Important notes

- One container per data directory; a second one refuses to start.
- Back up with `gopensieve backup` and keep `keys/secret.key` in every backup; copy backups off the
  machine and encrypt them ([operations](docs/en/operations.md#backup-and-restore)).
- Open items and limits: [findings](docs/en/findings.md).

## License

GoPensieve is licensed under the [Mozilla Public License 2.0](LICENSE) (`MPL-2.0`). The license
covers the code, not the name or the logo ([ADR 0013](docs/en/adr/0013-name-and-license.md)).
Net Inventors GmbH holds the usage rights to the logo ([assets/brand](assets/brand/README.md)).
