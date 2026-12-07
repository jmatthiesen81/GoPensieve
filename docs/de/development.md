# Entwicklung

Wie der Code organisiert ist, wie du ihn baust und testest und wie Änderungen entschieden und
veröffentlicht werden. Go muss auf dem Host nicht installiert sein: Jeder Go-Befehl läuft im
offiziellen Go-Image.

## Voraussetzungen

- Docker mit Compose 2.24 oder neuer (`env_file` mit `path`/`required`).
- Optional: ImageMagick 7 für `make icons`; `git` auf dem Host für die Verfahren des Betreibers.

## Befehle

| Befehl                                            | Zweck                                                                                                         |
| ------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| `make test`                                       | Alle Tests mit Race Detector, einschließlich Vollständigkeit der Übersetzungen                                |
| `make vet`                                        | `gofmt`-Prüfung und `go vet`                                                                                  |
| `make fmt`                                        | Code formatieren                                                                                              |
| `make fuzz`                                       | Jedes Fuzz-Ziel für `FUZZTIME` (Standard 30 s)                                                                |
| `make vuln`                                       | govulncheck: bekannte Schwachstellen in Abhängigkeiten                                                        |
| `make scan`                                       | Image bauen und mit Trivy scannen                                                                             |
| `make build`, `make up`, `make down`, `make logs` | Instanz mit Docker Compose bauen und betreiben                                                                |
| `make pull`                                       | Veröffentlichtes Image nutzen, statt zu bauen                                                                 |
| `make demo`                                       | Demo mit Beispieldaten auf Port 8081                                                                          |
| `make icons`                                      | Web-Icons aus `assets/brand` neu erzeugen                                                                     |
| `go run ./tests/load -tenants 20`                 | Lasttest ([quality.md](quality.md#kapazität))                                                                 |
| `go run ./tests/mcpcall -url … -calls calls.json` | MCP-Tools einer Instanz mit OAuth aufrufen                                                                    |
| `go run ./tests/interop`                          | Autorisierungsserver und MCP-Endpunkt mit festem Testbenutzer, für Interoperabilitätstests mit echten Clients |

Ohne make laufen die Go-Befehle so:

```sh
docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/gocache \
  -v "$PWD":/src -w /src golang:1.27 go test -race ./...
```

## Code-Organisation

Die Paketstruktur ist in [architecture.md](architecture.md#projektstruktur) beschrieben. Konventionen:

- **Die Services besitzen die Regeln.** Jeder Anwendungsfall und jede Berechtigungsprüfung liegt in
  `internal/service`. Web, MCP und CLI übersetzen nur Anfragen und Fehler; sie sprechen nie direkt mit
  SQL oder Git.
- **Domäne ohne Infrastruktur.** `internal/domain` kennt keine HTTP-, MCP- oder SQL-Typen.
- **Typisierte Fehler.** Services liefern `ErrNotFound`, `ErrForbidden`, `ErrInvalid`,
  `ErrLimitExceeded`, `RevisionConflict` …; Adapter bilden sie auf HTTP-Status oder MCP-Fehlercodes
  ab. Benutzerfehler tragen einen Übersetzungsschlüssel (`internal/apperr`).
- **Interfaces nur an echten Grenzen** (z. B. `view.Source` für Demo- und Live-Daten, der
  Mail-Notifier); nicht für jede Funktion.
- **Echter Speicher in Tests.** Tests nutzen temporäre Git-Repositories und SQLite-Datenbanken, keine
  Mocks der Speicherschicht.
- **Keine Platzhalter im Produktionscode.** Keine Mocks, Stubs, `TODO`-Implementierungen oder dauerhaft
  abgeschalteten Funktionen. Nicht fertige Funktionen bleiben aus der Oberfläche heraus.
- **Texte in Katalogen.** Jeder sichtbare Text ist ein Übersetzungsschlüssel in `en.json` und
  `de.json`; Tests schlagen bei fehlenden oder ungenutzten Schlüsseln fehl.
- **Migrationen werden nur ergänzt**, sobald sie veröffentlicht sind: eine neue nummerierte Datei in
  `internal/storage/sqlitedb/migrations`, nie eine Änderung an einer veröffentlichten.
- **Kommentare erklären das Warum**; Verweise zeigen auf die Themendokumente in `docs/en/`.

## Tests

Teststrategie, Isolationsmatrix, Fuzz-Ziele, Scans, Lasttest und die Akzeptanzkriterien beschreibt
[quality.md](quality.md). Jede Änderung hält `make vet` und `make test` grün; Änderungen an einem
Zugriffsweg erweitern die Isolationstests.

## Continuous Integration und Releases

`.github/workflows/release.yml`:

| Job     | Führt aus                                                                                                                                                                       |
| ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `test`  | `gofmt`, `go vet`, `go test -race`, govulncheck                                                                                                                                 |
| `fuzz`  | Jedes Fuzz-Ziel für 30 Sekunden                                                                                                                                                 |
| `image` | Build, Trivy-Scan (HIGH/CRITICAL mit verfügbarem Fix bricht ab), Multi-Arch-Build `linux/amd64` + `linux/arm64`, Push nach `ghcr.io/<owner>/gopensieve` mit SBOM und Provenance |

Pull Requests führen die Tests und einen Test-Build ohne Veröffentlichung aus. Image-Tags:

| Auslöser                | Tags                          |
| ----------------------- | ----------------------------- |
| Push auf `canon`        | `edge`, `sha-<commit>`        |
| Tag `1.2.3`             | `1.2.3`, `1.2`, `1`, `latest` |
| Pre-Release `1.1.0-rc1` | nur `1.1.0-rc1`               |
| `0.x`                   | kein Major-Tag                |

Release-Tags haben kein `v`-Präfix. Die Version wird mit `-ldflags -X` eingebettet und von
`gopensieve version` angezeigt. Dependabot aktualisiert Go-Module, GitHub Actions und Basis-Images
wöchentlich.

### Changelog und Releases

[CHANGELOG.md](../../CHANGELOG.md) folgt [Keep a Changelog](https://keepachangelog.com/de/1.1.0/) und
Semantic Versioning. Jede für Benutzer sichtbare Änderung bekommt eine Zeile unter `[Unreleased]`
(Added, Changed, Fixed, Security …).

- **Release Candidate:** Tag `1.0.0-rc1` setzen und pushen. Die CI baut und scannt das Image,
  veröffentlicht nur den Tag `1.0.0-rc1` und legt ein GitHub-Pre-Release an; dessen Notizen sind der
  Abschnitt `[Unreleased]` (oder ein Abschnitt `[1.0.0-rc1]` bzw. `[1.0.0]`, falls vorhanden), gefolgt
  von GitHubs generierten Notizen.
- **Release:** `[Unreleased]` in `[1.0.0] - JJJJ-MM-TT` umbenennen, ein neues leeres `[Unreleased]`
  anlegen, committen, Tag `1.0.0` setzen und pushen. Ein Release-Tag ohne eigenen Abschnitt stoppt die
  CI vor den Builds (`scripts/changelog-section.sh`).

```sh
scripts/changelog-section.sh 1.0.0-rc1      # Release-Notizen vorab ansehen
git tag 1.0.0-rc1 && git push origin 1.0.0-rc1
```

**Docker Hub** (`netinventors/gopensieve`): vorbereitet, noch nicht freigeschaltet. Steht die
Repository-Variable `DOCKERHUB_ENABLED` auf `true`, pusht der Release-Workflow dieselben Tags zu Docker
Hub, und `.github/workflows/dockerhub-description.yml` veröffentlicht die Beschreibung aus
`.github/dockerhub/` (`README.md` für die ausführliche Beschreibung, `short-description.txt` mit höchstens
100 Bytes). Beides braucht die Repository-Secrets `DOCKERHUB_USERNAME` und `DOCKERHUB_TOKEN`; das Pushen
der Images braucht ein Token mit Lese- und Schreibrecht, das Aktualisieren der Beschreibung eines mit
Lesen, Schreiben und Löschen und einen Benutzer mit Admin-Rechten auf dem Repository. Docker Hub löst
keine relativen Links auf, deshalb verwendet die Beschreibung absolute URLs.

## Entscheidungen

Änderungen an Umfang, Architektur, Schnittstellen, Datenformaten oder Sicherheitsregeln werden als
Architecture Decision Records in [adr/](adr/index.md) vorgeschlagen, entschieden und nachverfolgt. Code
und Dokumentation folgen einem angenommenen ADR; ein ADR gilt als umgesetzt, wenn beides erledigt ist.

---

[Index](index.md) · [English](../en/development.md)
