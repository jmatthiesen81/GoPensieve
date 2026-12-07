# ADR 0003: SQLite-Treiber, Suche, Migrationen und Backup

Status: umgesetzt · 05.12.2026 · angenommen in Phase 0

## Entscheidung

- **Treiber:** `modernc.org/sqlite` (reines Go, kein cgo, statisches Binary).
- **Verbindungen:** eine Schreibverbindung mit `BEGIN IMMEDIATE`, ein
  getrennter Lese-Pool im Nur-Lese-Modus; WAL, Fremdschlüssel, Busy Timeout
  10 s, `trusted_schema=0`.
- **Suche:** zwei FTS5-Indizes über dieselben Dokumente: `unicode61
  remove_diacritics 2` mit Präfix-Indizes für Wörter und Ranking sowie
  `trigram` für Wortteile (deutsche Komposita). Synchron gehalten durch
  Trigger. Die Gleichsetzung von `ß` und `ss` übernimmt der Indexer, SQLite
  kann das nicht.
- **Migrationen:** nummerierte SQL-Dateien im Binary, jede in einer eigenen
  Transaktion; eine Datenbank, die neuer als das Binary ist, verhindert den
  Start. Keine externe Migrationsbibliothek.
- **Backup:** `VACUUM INTO` erzeugt einen konsistenten Schnappschuss im
  laufenden Betrieb; die Kopie wird mit `PRAGMA integrity_check` geprüft.

## Nachgewiesen

„Zugriff“ findet „Zugriffsverwaltung“, „zugange“ findet „Zugänge“, englische
Präfixsuche funktioniert, Treffer sind nach Workspace getrennt, Änderungen und
Löschungen halten beide Indizes synchron, paralleles Lesen und Schreiben
gelingt, ein Backup lässt sich mit funktionierender Suche wiederherstellen.

---

[ADRs](index.md) · [English](../../en/adr/0003-sqlite-search-and-migrations.md)
