# Speicherung

Git ist der maßgebliche Speicher aller Inhalte: ein Bare-Repository pro Idee. SQLite hält Konten,
Berechtigungen, technischen Zustand und den Suchindex. Dieses Dokument beschreibt beide und wie ein
Schreibvorgang sie konsistent hält.

## Datenverzeichnis

Alles Persistente liegt unter `DATA_DIR` (`/data` im Container, als Bind-Mount von
`./volumes/gopensieve`):

```text
/data/
  .instance.lock            Einzelinstanz-Sperre (Host, PID, Start, Version)
  admin.sock                Admin-Socket des laufenden Servers (0600)
  database.sqlite (+ -wal, -shm)
  deletion-journal.jsonl    Journal der Löschungen (nur Anhängen), bleibt bei Wiederherstellungen erhalten
  keys/secret.key           verschlüsselt die TOTP-Geheimnisse; muss gesichert werden
  workspaces/<workspace-uuid>/repositories/<idea-uuid>.git/
  tmp/                      Staging neuer Repositories, Importe, Bereinigungen, Uploads
  exports/                  kurzlebige Exportdateien
  backups/                  Archive von `gopensieve backup`
```

`tmp/` liegt auf demselben Dateisystem wie `workspaces/`, daher wird ein vorbereitetes Repository mit einem
atomaren `rename` veröffentlicht. Reste in `tmp/` werden beim Start entfernt.

## Git-Repositories

- Bare-Repositories ohne Arbeitsverzeichnis; Branch `main` mit linearer Historie.
- Ein Schreibvorgang ist ein Commit, auch über mehrere Dateien. Keine leeren Commits bei unverändertem
  Inhalt.
- Git speichert Snapshots und verwendet unveränderte Objekte wieder; Diffs werden bei Bedarf zwischen
  Commits berechnet. Es gibt keine eigene Diff- oder Snapshot-Tabelle.
- Der Server setzt Author, Committer und reservierte Trailer; Clients können keine Identität vorgeben. Der
  Author ist der Anzeigename des Kontos mit einer pseudonymen Adresse
  (`<user id>@users.gopensieve.invalid`); echte E-Mail-Adressen gelangen nie in die Historie.
- Trailer: `Operation-Id`, `User-Id`, `Client-Id`, optional `Model` (vom Client gemeldet, als
  „unverified“ markiert).
- Historische Dokumente werden direkt aus dem Tree des Commits gelesen.
- Wiederherstellen erzeugt einen neuen Commit mit dem alten Inhalt. Kein Reset, Rebase oder Force-Push
  über MCP.
- Git ist kein manipulationssicheres Audit-System gegenüber Administratoren mit Dateisystemzugriff;
  unveränderliche externe Backups liefern bei Bedarf stärkere Nachweise.

Commits, die mit einem Import hereinkamen, behalten die Author-Daten ihrer Herkunft. Die Weboberfläche
markiert sie als „importiert“ und ignoriert ihre Trailer: Ein Commit gilt nur dann als von dieser Instanz
geschrieben, wenn seine `Operation-Id` zu einer Operation dieser Instanz an dieser Idee gehört.

## Atomare Schreibvorgänge

Jedes schreibende Tool und der Import laufen durch dieselbe Changeset-Engine
(`internal/service/ideas.go`, `internal/storage/gitrepo`):

1. Authentifizierung, Workspace-Mitgliedschaft, Ideenberechtigung, Scope, Rate-Limit,
   Speicherreservierung, Schema-, Pfad- und Größenprüfung.
2. Exklusive Sperre pro Repository; verschiedene Ideen werden parallel geschrieben (höchstens
   `MAX_PARALLEL_WRITES` gleichzeitig).
3. `base_commit` mit dem aktuellen `main` vergleichen; bei einer Abweichung ändert sich nichts, und der
   Client erhält `REVISION_CONFLICT` mit dem aktuellen Head.
4. Den vollständigen neuen Tree bauen und alle entstehenden Metadaten und Dateien validieren.
5. Berechtigung und Kontingent direkt vor dem Veröffentlichen erneut prüfen. Berechtigungsänderungen und
   Ref-Updates werden durch eine Sperre serialisiert, sodass ein entferntes Mitglied keinen vorbereiteten
   Schreibvorgang veröffentlichen kann. Den Commit schreiben und `main` per Compare-and-Swap mit Gits
   Lock-File-Protokoll und `fsync` aktualisieren. Erst dieses Ref-Update veröffentlicht die Änderung.
6. Den SQLite-Index in einer Transaktion aktualisieren.
7. Commit-ID, Statistik und Indexzustand zurückgeben.

Ein Fehler vor Schritt 5 hinterlässt nie eine teilweise sichtbare Änderung; nicht referenzierte Objekte
lassen sich später aufräumen. Schlägt die Indexaktualisierung nach Schritt 5 fehl, ist der Commit gültig:
Die Antwort meldet `committed: true, index_pending: true`, und der Abgleich repariert den Index.

### Idempotenz und Recovery

- Ein Idempotenzschlüssel wird pro Workspace, Benutzer, Client und Operation gespeichert, zusammen mit
  einem Hash der Nutzdaten und dem Ergebnis. Derselbe Schlüssel mit anderen Nutzdaten wird abgelehnt; eine
  Wiederholung liefert das gespeicherte Ergebnis und braucht aktuelle Berechtigungen.
- Nach einem Absturz zwischen Ref-Update und SQL-Update findet die Recovery beim Start den Commit über
  seinen `Operation-Id`-Trailer und schließt die Operation ab.
- Neue Ideen reservieren zuerst ihre UUID, initialisieren das Repository in `tmp/` und veröffentlichen es
  atomar; unterbrochene Reservierungen werden beim Start aufgelöst.

## Pfadregeln

Erlaubt sind nur relative, normalisierte UTF-8-Pfade regulärer Markdown-Dateien (`.md`) und `idea.yaml`
(`internal/storage/repopath`). Abgelehnt werden: absolute Pfade, `..`, `.git` (auch ohne Beachtung der
Groß- und Kleinschreibung und als Präfix), versteckte Segmente, NUL- und Steuerzeichen, Backslashes, nicht
portable Zeichen, Pfade, die sich nur in der Groß- und Kleinschreibung unterscheiden, symbolische Links,
Submodule und ausführbare Dateien. Pfad- und ID-Parameter erreichen Git nie ungeprüft; Hooks, Filter,
externe Diff-Programme oder Remotes werden nicht genutzt.

Secrets gehören nicht in Repositories: Eine Datei aus dem aktuellen Tree zu löschen, entfernt sie nicht aus
der Historie. Daten aus einer Historie zu entfernen, ist ein Verfahren für den Betreiber außerhalb der
normalen Tools
([operations.md](operations.md#personenbezogene-daten-in-der-git-historie-von-team-workspaces)).

## Limits und Kontingente

| Limit                                            | Standard                              |
| ------------------------------------------------ | ------------------------------------- |
| Dateigröße (auch jede Revision eines Imports)    | 1 MiB                                 |
| Changeset-Größe / Dateien                        | 5 MiB / 100 Dateien                   |
| Dateien pro Idee                                 | 1000                                  |
| Ideen pro Workspace                              | 100                                   |
| Speicher pro Workspace (einschließlich Historie) | 512 MiB                               |
| Speicher der Instanz, Konten                     | unbegrenzt, sofern nicht konfiguriert |
| Suchergebnisse pro Seite                         | höchstens 100                         |
| Kontextbudget                                    | 100 KiB (höchstens 400 KiB)           |

Ein Schreibvorgang reserviert vor dem Start ein vorsichtig bemessenes Speicherbudget und wird danach erneut
gemessen, sodass parallele Schreibvorgänge zusammen kein Kontingent überschreiten können. Über dem Limit
schlagen Schreibvorgänge mit `LIMIT_EXCEEDED` fehl; Lesen, Exportieren und das Löschen von Dateien bleiben
möglich. Alle Werte sind konfigurierbar ([dotenv.md](dotenv.md#limits-und-missbrauchsschutz)).

## SQLite

`modernc.org/sqlite` mit WAL, Busy-Timeout und Fremdschlüsseln; eine Schreibverbindung, mehrere Leser.
Migrationen sind nummerierte SQL-Dateien in `internal/storage/sqlitedb/migrations`, erfasst in
`schema_migrations` ([ADR 0003](adr/0003-sqlite-search-and-migrations.md)).

| Tabellen                                                                                                        | Zweck                                                                    |
| --------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------ |
| `users`, `sessions`, `user_tokens`, `user_mfa`, `mfa_recovery_codes`                                            | Konten, Browsersitzungen, Bestätigungs- und Reset-Tokens (gehasht), TOTP |
| `workspaces`, `workspace_members`, `invitations`                                                                | Mandanten, Rollen, Einladungen (gehashte Einmal-Tokens)                  |
| `idea_registry`, `idea_access`                                                                                  | Maßgebliche Zuordnung von Ideen zu Workspaces; Konzeptberechtigungen     |
| `oauth_clients`, `oauth_consent_requests`, `oauth_grants`, `oauth_grant_targets`, `oauth_codes`, `oauth_tokens` | OAuth-Clients, Grants mit ihren Workspaces, Codes und Tokens (gehasht)   |
| `ideas_index`, `documents_index`, `relations_index`, `documents_fts`, `documents_fts_trigram`                   | Aus Git abgeleiteter Suchindex                                           |
| `operations`                                                                                                    | Idempotenz, Recovery, geprüfte Commit-Herkunft                           |
| `audit_log`                                                                                                     | Sicherheitsrelevante Ereignisse                                          |
| `quarantine`                                                                                                    | Repositories auf der Platte ohne Registry-Eintrag                        |
| `auth_failures`, `mail_events`                                                                                  | Drosselung von Anmeldeversuchen, Mail-Sperrfristen                       |
| `deletion_journal`, `export_jobs`                                                                               | Löschungen, Exportjobs                                                   |

Die Datenbank ist **nicht neu aufbaubar**: Konten, Berechtigungen, Tokens und das
Audit-Log sind eigenständige Daten und müssen gesichert werden
([operations.md](operations.md#backup-und-wiederherstellung)). Ein Reindex baut nur die Indextabellen neu
auf und ändert nie die Zuordnung zu Mandanten; deshalb ist `idea_registry` von `ideas_index` getrennt.

## Index und Suche

- Git ist die Quelle aller indexierten Daten. Beim Start und alle fünf Minuten wird `indexed_commit` mit
  dem Head des Repositorys verglichen; veraltete Einträge werden neu aufgebaut. Direkte Lesezugriffe nutzen
  immer Git.
- Die Suche kann vorübergehend als veraltet markiert sein; die Ideenliste zeigt dann einen Hinweis.
- Repository-Verzeichnisse ohne Registry-Eintrag kommen in **Quarantäne** und werden nie automatisch
  importiert.
- Die Suche verknüpft Treffer mit den lesbaren Ideen des Aufrufers, bevor sie rankt, Snippets bildet, zählt
  und paginiert. Keine globalen Trefferzahlen, keine Vorschläge über Mandanten hinweg.
  Berechtigungsänderungen wirken sofort, unabhängig vom Index.

Die Volltextsuche deckt Englisch und Deutsch ab:

- `documents_fts` (`unicode61 remove_diacritics 2`, Präfixindizes) für Wörter und BM25-Ranking;
- `documents_fts_trigram` für Wortteile ab drei Zeichen, sodass „Zugriff“ auch „Zugriffsverwaltung“
  findet;
- Worttreffer ranken vor Wortteiltreffern; Text wird für die Suche normalisiert (`ä`/`ae`, `ß`/`ss`),
  sodass beide Schreibweisen passen;
- Anfragen werden in höchstens 8 einfache Wortterme zerlegt; `-word` schließt aus. Rohe FTS5-Syntax
  erreicht SQLite nie.

---

[Index](index.md) · [English](../en/storage.md)
