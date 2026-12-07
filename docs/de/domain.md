# Domänenmodell

Workspaces trennen Mandanten; eine Idee gehört zu genau einem Workspace und ist eine versionierte Menge von
Markdown-Dokumenten mit typisierten Metadaten. Entscheidungen, offene Fragen und Fortschrittsberichte sind
strukturierte Dokumente mit festen Schemas.

## Workspaces

Ein Workspace ist die fachliche und sicherheitstechnische Grenze zwischen Mandanten.

- Konten sind pro Instanz eindeutig; ein Konto kann Mitglied mehrerer Workspaces sein.
- Jedes Konto erhält bei seiner Aktivierung genau einen **persönlichen Workspace** mit genau einem
  Mitglied. Zusammenarbeit findet in **Team-Workspaces** statt, die berechtigte Benutzer anlegen und in die
  sie Mitglieder einladen.
- Keine Sichtbarkeit zwischen Workspaces und keine öffentlichen Konzepte. Die öffentliche Registrierung
  betrifft nur Konten.
- Ein Workspace hat eine UUID, einen Typ (`personal` oder `team`), einen Namen, einen Status (`active` oder
  `deleting`), ein Erstellungsdatum, Kontingente und Mitgliedschaften.
- Jedes Team behält mindestens einen Owner. Der letzte Owner kann nicht entfernt werden, bevor die
  Eigentümerschaft übertragen oder der Workspace gelöscht wurde.
- Instanzadministratoren verwalten Konten, Betrieb und Kontingente; sie erhalten keinen Lesezugriff auf
  Inhalte. Administratoren mit Dateisystemzugriff auf den Server bleiben technisch vertrauenswürdig; es
  gibt keine kryptografische Abschottung gegenüber dem Betreiber.
- Workspaces und Berechtigungen sind maßgebliche SQLite-Daten; keine Dokumentänderung über MCP kann sie
  verändern.
- Der Workspace wird immer explizit gewählt, in MCP und in der Weboberfläche.

Rollen und Berechtigungen beschreibt [security.md](security.md#rollen-und-berechtigungen).

## Ideen

Eine Idee ist ein eigenständiges, versioniertes Aggregat: stabile UUID, Titel, Slug, Zusammenfassung,
Status, Tags, Relationen und beliebig viele Dokumente. „Idee“ umfasst auch ausgereifte Konzepte und
umgesetzte Projekte. Die ID ändert sich nie; der Slug dient nur der Anzeige.

| Status           | Bedeutung                                       |
| ---------------- | ----------------------------------------------- |
| `idea`           | Rohe Idee                                       |
| `concept`        | Ausgearbeitetes Konzept                         |
| `ready`          | Bereit zur Umsetzung                            |
| `in_development` | Wird umgesetzt                                  |
| `implemented`    | Umgesetzt                                       |
| `on_hold`        | Pausiert                                        |
| `archived`       | Archiviert; in aktiven Übersichten ausgeblendet |
| `discarded`      | Verworfen; in aktiven Übersichten ausgeblendet  |

Statuswechsel sind bewusste Schritte: Ein Agent ändert den Status nur, wenn der Benutzer zustimmt.
Archivieren ist kein Löschen; archivierte und verworfene Ideen bleiben auffindbar.

Eine Idee gehört ihr ganzes Leben lang zu einem Workspace. Verschieben bedeutet Export und Import als Kopie
mit neuer UUID ([operations.md](operations.md#export-und-import)).

### idea.yaml

Jedes Repository enthält `idea.yaml`, die der Server bei jedem Schreibvorgang validiert:

```yaml
schema_version: 1
id: 019a8b2c-0000-7000-8000-000000000001
title: SSH Access Gateway
slug: ssh-access-gateway
summary: Central SSH access to customer servers
status: concept
created_at: 2026-12-05T10:00:00Z
tags: [ssh, security, infrastructure]
relations: []
imported_from: 019a…   # nur nach einem Import: ID in der Quellinstanz
```

- `id`, `created_at` und `imported_from` sind unveränderlich.
- Unbekannte Felder werden abgelehnt.
- Der Workspace ist nie Teil von `idea.yaml`: Er stammt nur aus der SQL-Registry. Berechtigungen werden nie
  in Dokumenten gespeichert, die MCP-Clients ändern können.
- Letzte Änderung und aktueller Commit stammen aus Git.
- MCP-Clients ändern `idea.yaml` nur über typisierte Metadaten (`idea_update` oder `meta` eines
  Changesets), nie durch Schreiben der Datei.

### Relationen

Typen: `related`, `depends_on`, `extends`, `supersedes`, `integrates_with`. Relationen nutzen UUIDs und
zeigen auf Ideen im selben Workspace; Selbstreferenzen und Duplikate werden abgelehnt. Rückverweise kommen
aus dem Index. Eine Relation gewährt nie Zugriff: Ziele, die der Leser nicht lesen darf, werden nicht
angezeigt.

## Dokumente

Markdown ist das primäre Format, und die Menge der Dokumente ist offen. `README.md` ist der Einstiegspunkt
und Pflicht; weitere Dateien entstehen nach Bedarf. Erlaubt sind nur reguläre `.md`-Dateien und
`idea.yaml` ([storage.md](storage.md#pfadregeln)).

Ein typisches Repository:

```text
idea.yaml
README.md
requirements.md
architecture.md
decisions/0001-storage.md
questions/0001-auth.md
progress/2026-12-05-initial.md
```

Entscheidungen, offene Fragen und Fortschrittsberichte liegen wie alle anderen Dokumente in Git; es gibt
keinen zweiten Speicher für sie in SQL. Ihr Format ist fest, damit die Weboberfläche und `context_get` sie
zuverlässig auswerten können.

### Vorschläge und Entscheidungen

Vorschläge und Entscheidungen sind strikt getrennt:

- Ein Agent legt Entscheidungen nur als `proposed` an.
- Ein Agent setzt `accepted` oder `rejected` nur, wenn der Benutzer es im Gespräch ausdrücklich bestätigt
  hat; `decided_by` hält fest, wer, wann und wo.
- Eine angenommene Entscheidung wird nie bearbeitet; eine neue Entscheidung mit `supersedes` ersetzt sie,
  und die alte wird `superseded`.
- Fortschrittsberichte trennen Behauptungen des Agenten (`claimed`) von Ergebnissen, die durch Tests,
  CI-Läufe oder externe Referenzen belegt sind (`verified`).

### Strukturierte Dokumente

Strukturierte Dokumente bestehen aus YAML-Frontmatter und einem Markdown-Body. Der Server validiert das
Frontmatter bei jedem Schreibvorgang (unbekannte Felder, ungültige Status, IDs oder Datumsangaben führen zu
`INVALID_INPUT`) und vergibt fortlaufende IDs selbst. Jedes Schema trägt `schema_version`; eine
Schemaänderung braucht eine dokumentierte Migration.

| Typ                      | Pfad                            | Felder                                                                                                                                                     | Status                                           |
| ------------------------ | ------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------ |
| Entscheidung             | `decisions/NNNN-<slug>.md`      | `id` (`D-0001`), `title`, `status`, `date`, `decided_by`; optional `supersedes`, `superseded_by`, `sources`                                                | `proposed`, `accepted`, `rejected`, `superseded` |
| Offene Frage             | `questions/NNNN-<slug>.md`      | `id` (`Q-0001`), `title`, `status`, `raised_at`; optional `resolved_at`, `resolution`, `related_decisions`                                                 | `open`, `answered`, `obsolete`                   |
| Fortschrittsbericht      | `progress/YYYY-MM-DD-<slug>.md` | `id` (`P-…`), `date`, `summary`, `evidence` (Liste aus `type`: `claimed`/`verified`, `ref`); optional `repository`, `commits`, `requirements`, `remaining` | –                                                |
| Anforderungen (optional) | `requirements.md`               | Abschnitte mit Anker-IDs `R-0001` …, damit Fortschrittsberichte darauf verweisen können                                                                    | –                                                |

Übergangsregeln: `accepted` und `rejected` brauchen `decided_by`; `superseded` braucht `superseded_by`;
`answered` braucht `resolution`; angenommene Entscheidungen sind endgültig. Freie Dokumente (`README.md`,
`architecture.md` …) haben kein Pflicht-Frontmatter.

```markdown
---
schema_version: 1
id: D-0003
title: go-git instead of the Git binary
status: proposed
date: 2026-12-05
decided_by: null       # accepted/rejected: wer, wann, Quelle der Bestätigung
supersedes: null
sources:
  - https://github.com/go-git/go-git
---

## Context
…
## Decision
…
## Consequences
…
```

---

[Index](index.md) · [English](../en/domain.md)
