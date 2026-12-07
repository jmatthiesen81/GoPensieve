# Roadmap

Wo GoPensieve steht, was für Release 1.0 noch fehlt und welche Themen danach geplant sind. Neue Arbeit
beginnt mit einem ADR ([adr/](adr/index.md)).

## Release 1.0

Release 1.0 enthält den vollständigen Umfang; es gibt kein Release mit reduziertem Funktionsumfang
([ADR 0004](adr/0004-release-scope.md)). Bisher verwendete Anforderungsstufen:

- **Muss** und **Soll**: Teil von Release 1.0. Eine Abweichung von einem „Soll“ braucht eine
  dokumentierte Begründung in einem ADR, nie stillschweigend.
- **Kann**: nach Release 1.0 (siehe unten).

Keine Anforderung darf unter Verweis auf eine Phase entfallen, durch Platzhalter, Mocks, Stubs oder
`TODO`-Implementierungen ersetzt oder hinter einem dauerhaft abgeschalteten Feature-Flag versteckt
werden. Release 1.0 ist erreicht, wenn die Definition of Done erfüllt ist
([quality.md](quality.md#definition-of-done)); ein Versions-Tag `1.0.0` veröffentlicht das
Image.

## Phasen

Die Phasen legten die Reihenfolge der Umsetzung fest, nicht den Umfang. Ab Phase 1 erzeugte jeder Push
auf den Hauptbranch ein lauffähiges `edge`-Image.

| Phase                                | Inhalt                                                                                  | Stand                               |
| ------------------------------------ | --------------------------------------------------------------------------------------- | ----------------------------------- |
| 0 – Technische Validierung           | OAuth, MCP-Kompatibilität, go-git, SQLite mit FTS5-Trigram                              | erledigt 2026-12-05 (ADR 0001–0003) |
| 1 – Kernfundament                    | Git-Speicher, Mandanten, Konten, Workspaces, Rollen                                     | erledigt                            |
| 2 – Authentifizierung und Sicherheit | Registrierung, OAuth, MFA, Bestätigung der E-Mail-Adresse, Konzeptberechtigungen        | erledigt                            |
| 3 – MCP-Integration                  | Tools, Changesets, Konsolidierungsregeln, strukturierte Dokumente                       | erledigt 2026-12-06                 |
| 4 – Weboberfläche                    | Dashboard, Suche, Markdown, Historie, Diffs, Sprachen, Barrierefreiheit                 | erledigt 2026-12-06                 |
| 5 – Betrieb und Datenverwaltung      | Kontingente, Missbrauchsschutz, Kontolöschung, Import/Export, Backup                    | erledigt 2026-12-06                 |
| 6 – Qualitätssicherung               | Isolations- und Sicherheitstests, Sicherheitsreview, Fuzzing, Scans, Lasttests, Abnahme | erledigt 2026-12-07                 |

GoPensieve dokumentiert seine eigene Entwicklung: Das Konzept wurde als erste Idee importiert, und
Fortschrittsberichte werden darin über MCP festgehalten.

### Offen vor 1.0

- Release Candidate `1.0.0-rc1` zum Testen des veröffentlichten Image
  ([development.md](development.md#changelog-und-releases)), danach das Release `1.0.0`; Docker Hub
  (`netinventors/gopensieve`) später.
- Prüfungen mit MCP Inspector, dem claude.ai-Konnektor und ChatGPT an einer per https erreichbaren
  Instanz ([quality.md](quality.md#mcp-clients)).
- Entscheidungen zu zwei nicht umgesetzten Anforderungen des früheren Konzepts: konfigurierbare
  Aufbewahrung des Audit-Logs und Secret-Erkennung in geschriebenen Dokumenten
  ([findings.md](findings.md#offene-punkte)).

## Nach Release 1.0

Kandidaten; jeder braucht vor der Umsetzung ein angenommenes ADR:

| Thema                                          | Hinweise                                                                                                                                                                                                                                                                                                                                                                              |
| ---------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Synchronisation mit Git-Remotes                | Pro Idee ein privates GitLab-/GitHub-Repository, asynchroner Push nach jedem Commit; der lokale Speicher bleibt maßgeblich; kein automatischer Pull oder Force-Push; Sync-Status, Wiederholung mit Backoff, Alarm bei abweichender Historie; Zugangsdaten mit minimalen Rechten; nur für ausdrücklich aktivierte Ideen; kein Ersatz für Backups (`GIT_REMOTE_ENABLED` ist reserviert) |
| Branches und kontrolliertes Zusammenführen     | Alternative Versionen einer Idee                                                                                                                                                                                                                                                                                                                                                      |
| Übertragen von Ideen zwischen Workspaces       | Heute: Export und Import als Kopie mit neuer UUID                                                                                                                                                                                                                                                                                                                                     |
| OIDC-Anmeldung                                 | Keine automatische Kontoverknüpfung anhand unbestätigter E-Mail-Adressen                                                                                                                                                                                                                                                                                                              |
| Passkeys / WebAuthn                            | Zusätzlich zu TOTP                                                                                                                                                                                                                                                                                                                                                                    |
| Öffentliches Teilen einzelner Ideen            | Heute ist nie ein Inhalt öffentlich                                                                                                                                                                                                                                                                                                                                                   |
| Dienst-Zugangsdaten für automatisierte Agenten | Enge, zeitlich begrenzte Zugangsdaten statt persönlicher Grants; nie ein geteiltes Admin-Token                                                                                                                                                                                                                                                                                        |
| MCP-Ressourcen und -Prompts                    | z. B. Prompts `consolidate_idea`, `resume_project`, `report_progress`                                                                                                                                                                                                                                                                                                                 |
| Webhooks, Slack                                | Benachrichtigungen über Änderungen                                                                                                                                                                                                                                                                                                                                                    |
| Weitere Oberflächensprachen                    | Nur Katalogdateien, keine Codeänderung                                                                                                                                                                                                                                                                                                                                                |
| Semantische Suche                              | Optional, ohne einen externen KI-Dienst vorauszusetzen                                                                                                                                                                                                                                                                                                                                |
| CAPTCHA für die öffentliche Registrierung      | Bräuchte einen externen Dienst; heute `INSTANCE_MAX_USERS` und Rate-Limits                                                                                                                                                                                                                                                                                                            |
| Unveränderliches externes Audit-Log            | Für stärkere Nachweise gegenüber Administratoren mit Dateisystemzugriff                                                                                                                                                                                                                                                                                                               |
| Mermaid-Rendering                              | Nur in einer sicheren, isolierten Konfiguration                                                                                                                                                                                                                                                                                                                                       |

## Offene Themen

| Thema                            | Stand                                                                                         |
| -------------------------------- | --------------------------------------------------------------------------------------------- |
| Produktname                      | Entschieden: GoPensieve ([ADR 0013](adr/0013-name-and-license.md))                            |
| Lizenz                           | Entschieden: MPL-2.0, kommerzielle Nutzung erlaubt ([ADR 0013](adr/0013-name-and-license.md)) |
| Herausgeber offizieller Releases | Offen; keine Monetarisierung und kein SaaS-Angebot vorausgesetzt                              |

---

[Index](index.md) · [English](../en/roadmap.md)
