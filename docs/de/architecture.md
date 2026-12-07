# Architektur

GoPensieve ist ein Go-Prozess mit drei Adaptern (MCP, Web, CLI) über gemeinsamen Anwendungsdiensten. Die
Inhalte liegen in einem Bare-Git-Repository pro Idee, alles andere in SQLite.

## Komponenten

```mermaid
flowchart TD
    C[MCP-Clients: Claude, ChatGPT, IDE-Agenten] -->|HTTPS, Streamable HTTP, OAuth 2.1| M[MCP-Adapter /mcp]
    H[Menschen im Browser] -->|HTTPS, Sitzungscookie| W[Weboberfläche und Administration]
    O[Betreiber] -->|Admin-Socket| L[CLI: status, backup, restore …]
    M --> S[Anwendungsdienste]
    W --> S
    L --> S
    S --> P[Policy: Workspaces, Rollen, Grants, Kontingente]
    S --> G[Git-Speicher: ein Repository pro Idee]
    S --> D[SQLite: Identitäten, Berechtigungen, Index, Journal]
    G --> I[Indexer und Abgleich]
    I --> D
```

| Komponente           | Paket                                         | Aufgabe                                                                                         |
| -------------------- | --------------------------------------------- | ----------------------------------------------------------------------------------------------- |
| MCP-Adapter          | `internal/mcpserver`                          | Zwölf Tools mit strikten JSON-Schemas, Rate-Limit pro Benutzer ([mcp.md](mcp.md))               |
| OAuth-Server         | `internal/oauth`                              | Autorisierungsserver für MCP-Clients: Discovery, Registrierung, PKCE, Tokens                    |
| Weboberfläche        | `internal/web`, `web/`                        | Schreibgeschützte Ansichten, Konto- und Workspace-Verwaltung, Import, Export ([web.md](web.md)) |
| CLI und Admin-Socket | `cmd/gopensieve`, `internal/adminsock`        | Serverstart, Administrationsbefehle über den laufenden Server                                   |
| Anwendungsdienste    | `internal/service`                            | Alle Anwendungsfälle und jede Berechtigungsprüfung; Adapter enthalten keine Geschäftslogik      |
| Git-Speicher         | `internal/storage/gitrepo`                    | Atomare Commits, Compare-and-Swap von `main`, Historie, Diffs, Bundles                          |
| SQL-Speicher         | `internal/store`, `internal/storage/sqlitedb` | Konten, Workspaces, Registry, Index, Operationen, Migrationen                                   |
| Verdrahtung          | `internal/app`                                | Konfiguration, Recovery beim Start, Hintergrundjobs, Backup und Wiederherstellung               |

Geschäftslogik, Berechtigungsprüfungen, Git-Zugriff und Indexierung liegen in den Diensten, nie in
HTTP-Handlern. Web und MCP nutzen dieselben Regeln. Nur MCP-Clients schreiben Inhalte; administrative
Web-Aktionen dürfen Tokens widerrufen oder Mitglieder verwalten, aber nie Dokumente bearbeiten.

## Anfragewege

- **MCP:** Das Bearer-Token wird geprüft (Ressource, Scopes, Ablauf), das Rate-Limit pro Benutzer greift,
  der Tool-Handler baut einen Principal (Benutzer, Client, Grant-Workspaces, Scopes) und ruft einen Dienst
  auf.
- **Web:** Das Sitzungscookie identifiziert den Benutzer; jedes Formular trägt ein CSRF-Token und wird auf
  gleiche Herkunft geprüft. Browsersitzungen sind Principals ohne Grant: Sie dürfen Inhalte lesen, nie
  schreiben.
- **CLI:** Befehle laufen über den Admin-Unix-Socket des laufenden Servers; ohne Server öffnet die CLI das
  Datenverzeichnis selbst (geschützt durch die Instanzsperre).

Ein Schreibvorgang läuft unabhängig vom Tool durch eine einzige Changeset-Engine: Berechtigungs- und
Kontingentprüfung, Repository-Sperre, Compare-and-Swap auf `main`, Indexaktualisierung. Die Details stehen
in [storage.md](storage.md#atomare-schreibvorgänge).

## Einzelinstanz

Genau ein Prozess nutzt ein Datenverzeichnis; es gibt kein Clustering mit mehreren Schreibern. Das wird
erzwungen:

- Beim Start nimmt der Prozess ein exklusives `flock` auf `<data>/.instance.lock`, bevor Migrationen oder
  Recovery laufen. Ein zweiter Prozess bricht mit einer klaren Meldung ab. Nach einem Absturz gibt das
  Betriebssystem die Sperre frei.
- Die Sperrdatei nennt Host, PID, Startzeit und Version; `/readyz` meldet nur bereit, solange die Sperre
  gehalten wird.
- Netzwerkdateisysteme (NFS, SMB), auf denen `flock` und SQLite-WAL unzuverlässig sind, werden abgelehnt.
- Weil nur ein Prozess schreibt, nutzen Kontingentreservierungen und die Serialisierung von
  Berechtigungsänderungen mit Ref-Updates Sperren im Prozess.
- Updates sind Stoppen und Starten, nie zwei Container auf demselben Verzeichnis.

## Technologie

| Bereich       | Wahl                                                                                                                                 |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| Sprache       | Go 1.27, Standardbibliothek `net/http` (kein Web-Framework)                                                                          |
| MCP           | Offizielles SDK `github.com/modelcontextprotocol/go-sdk` v1.9, Streamable HTTP                                                       |
| Git           | go-git v5 mit eigenem Lock-File-Ref-Update und Bundle-Codec ([ADR 0001](adr/0001-go-git-storage.md))                                 |
| Datenbank     | `modernc.org/sqlite` (reines Go), WAL, Fremdschlüssel, eigener Migrator, FTS5 ([ADR 0003](adr/0003-sqlite-search-and-migrations.md)) |
| OAuth         | Eigener Autorisierungsserver ([ADR 0002](adr/0002-oauth-authorization-server.md))                                                    |
| Web           | `html/template`, schlichtes CSS und ein kleines Skript, strikte Content Security Policy ([ADR 0009](adr/0009-web-stack.md))          |
| Markdown      | Goldmark mit GFM, bereinigt mit bluemonday                                                                                           |
| Passwörter    | Argon2id (`golang.org/x/crypto`)                                                                                                     |
| Übersetzungen | JSON-Kataloge, eingebettet mit `go:embed` ([ADR 0010](adr/0010-translations.md))                                                     |
| Logging       | `log/slog`, JSON                                                                                                                     |
| Auslieferung  | Multi-Arch-OCI-Image auf `distroless/static-debian13:nonroot`, statisches Binary (`CGO_ENABLED=0`)                                   |

Zur Laufzeit ist kein CDN oder anderer externer Dienst nötig. Optionale ausgehende Verbindungen: SMTP für
Mail und das Abrufen von Client-Metadatendokumenten, wenn sich ein MCP-Client per URL registriert.

## Projektstruktur

| Pfad                                          | Inhalt                                                                    |
| --------------------------------------------- | ------------------------------------------------------------------------- |
| `cmd/gopensieve`                              | Binary: Server, Demo und Administrationsbefehle                           |
| `internal/app`                                | Verdrahtung, Hintergrundjobs, Backup und Wiederherstellung                |
| `internal/service`                            | Anwendungsfälle: Policy, Changesets, Kontingente, Export/Import, Löschung |
| `internal/domain`                             | Idee, Dokumente, Schemas, Validierung (kein HTTP oder SQL)                |
| `internal/store`                              | SQL-Zugriff                                                               |
| `internal/storage`                            | Git-Repositories, Pfadregeln, SQLite und Migrationen                      |
| `internal/oauth`                              | OAuth-2.1-Autorisierungsserver                                            |
| `internal/mcpserver`                          | MCP-Endpunkt und Tools                                                    |
| `internal/web`, `internal/view`               | HTTP-Handler, Lesemodelle, Rendering                                      |
| `internal/auth`                               | Passwörter, TOTP, Secret Box                                              |
| `internal/i18n`                               | Übersetzungskataloge und ihre Tests                                       |
| `internal/markdown`, `internal/textdiff`      | Sicheres Markdown-Rendering, Zeilendiffs                                  |
| `internal/config`                             | Typisierte Konfiguration, beim Start validiert                            |
| `internal/instancelock`, `internal/adminsock` | Einzelinstanz-Sperre, Admin-Socket                                        |
| `internal/demo`                               | Beispieldaten für `gopensieve demo`                                       |
| `web/`                                        | Eingebettete Templates, CSS, JavaScript und Icons                         |
| `tests/`                                      | Lasttest, MCP-Client-Werkzeug, Interoperabilitäts-Harness                 |

Domäne und Dienste kennen keine HTTP- oder MCP-Anfragetypen. Fehler sind in den Diensten typisiert und
werden an der Adaptergrenze übersetzt. Konventionen stehen in [development.md](development.md).

## Referenzen

- MCP-Spezifikation: https://modelcontextprotocol.io/specification/
- Go SDK: https://github.com/modelcontextprotocol/go-sdk
- Git-Objekte: https://git-scm.com/book/en/v2/Git-Internals-Git-Objects
- go-git: https://github.com/go-git/go-git
- SQLite FTS5, WAL, Backup: https://www.sqlite.org/fts5.html, https://www.sqlite.org/wal.html, https://www.sqlite.org/backup.html
- OAuth 2.0 Security Best Current Practice: https://www.rfc-editor.org/rfc/rfc9700
- OWASP ASVS: https://owasp.org/www-project-application-security-verification-standard/
- Goldmark: https://github.com/yuin/goldmark

---

[Index](index.md) · [English](../en/architecture.md)
