# Befunde

Risiken, Grenzen und offene Punkte, die Betreiber und Maintainer kennen sollten. Die Sicherheitsbefunde
des Reviews sind behoben und in [quality.md](quality.md#sicherheitsreview) aufgeführt.

## Offene Punkte

| Punkt                             | Hinweise                                                                                                                                                                                         |
| --------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Image noch nicht veröffentlicht   | `ghcr.io/jmatthiesen81/gopensieve` (Repository `github.com/jmatthiesen81/GoPensieve`); `1.0.0-rc1` ist vorbereitet, Docker Hub (`netinventors`) folgt später                                     |
| Client-Prüfungen ausstehend       | MCP Inspector, claude.ai-Konnektor und ChatGPT brauchen eine öffentliche https-Instanz                                                                                                           |
| Scans noch nicht lokal ausgeführt | govulncheck (v1.10.0) und Trivy (trivy-action v0.36.0) laufen in der CI vor jedem Image                                                                                                          |
| Kommentar in `.env.local.example` | Sagt noch, dass Einladungslinks ohne SMTP angezeigt werden; seit den Sicherheitskorrekturen gilt das nur für Administratoren                                                                     |
| Aufbewahrung des Audit-Logs       | Noch nicht konfigurierbar: Das Audit-Log wächst unbegrenzt; das frühere Konzept verlangte eine konfigurierbare Aufbewahrung. Braucht vor 1.0 ein ADR oder eine Umsetzung                         |
| Secret-Erkennung                  | Nicht umgesetzt: Das frühere Konzept nannte das Erkennen von Secrets in geschriebenen Dokumenten als zusätzliche Schutzschicht gegen Credential-Leaks. Braucht ein ADR (umsetzen oder streichen) |
| Herausgeber                       | Name und Lizenz sind entschieden ([ADR 0013](adr/0013-name-and-license.md)); der Herausgeber offizieller Releases ist offen ([roadmap.md](roadmap.md#offene-themen))                             |

## Grenzen durch das Design

- **Eine Instanz pro Datenverzeichnis.** Keine horizontale Skalierung; die Kapazität ist durch den
  Datenträger (`fsync` pro Commit, etwa 65 Commits pro Sekunde auf der Testmaschine) und die CPU beim
  Lesen begrenzt ([quality.md](quality.md#kapazität)).
- **Namen in Team-Historien.** Nach einer Kontolöschung behalten die Git-Historien von
  Team-Workspaces den alten Anzeigenamen; die Weboberfläche blendet ihn aus. Zum Entfernen braucht es
  das Verfahren des Betreibers in
  [operations.md](operations.md#personenbezogene-daten-in-der-git-historie-von-team-workspaces).
- **Backups enthalten gelöschte Daten**, bis sie ablaufen; das Löschjournal löscht sie nach einer
  Wiederherstellung erneut. Die Aufbewahrungsdauer gehört in die Datenschutzinformationen.
- **Kein CAPTCHA.** Die öffentliche Registrierung wird durch Bestätigung, Rate-Limits und
  `INSTANCE_MAX_USERS` begrenzt.
- **Importierte Historie ist nicht geprüft.** Autorennamen und Trailer importierter Commits stammen aus
  der Quelle; die Oberfläche kennzeichnet sie als „importiert“.
- **Vertrauen in den Betreiber.** Administratoren mit Dateisystemzugriff können alles lesen und ändern;
  es gibt keine kryptografische Abschottung gegenüber dem Betreiber.

## Abhängigkeiten

- **go-git** reserviert seinen Pack-Index für die Objektanzahl im Pack-Header, bevor es ein Objekt
  liest; GoPensieve prüft zuerst den Header (höchstens 500.000 Objekte). Eine Meldung an das
  Upstream-Projekt lohnt sich.
- Das eigene Compare-and-Swap von go-git für Refs ist nicht absturzsicher; GoPensieve nutzt ein eigenes
  Update über Lock-Dateien ([ADR 0001](adr/0001-go-git-storage.md)).
- fosite hat weder Dynamic Client Registration noch Client ID Metadata Documents, daher der eigene
  Autorisierungsserver ([ADR 0002](adr/0002-oauth-authorization-server.md)); er folgt der OAuth
  Security BCP und ist durch Angriffstests abgedeckt, ist aber Code, der gepflegt werden muss.

---

[Index](index.md) · [English](../en/findings.md)
