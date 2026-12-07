# ADR 0012: Löschung, Export, Import und das Löschjournal

Status: umgesetzt · 06.12.2026 · Phase 5, Sicherheitskorrekturen 07.12.2026

## Kontext

Nutzer müssen ihre Daten exportieren und ihr Konto löschen können; Owner löschen Team-Workspaces. Eine
Löschung muss sofort sperren, zuverlässig bereinigen, Abstürze überstehen und darf nicht durch das
Wiederherstellen eines älteren Backups rückgängig gemacht werden. Importe dürfen keine unsicheren oder
übergroßen Daten in eine Instanz bringen.

## Entscheidung

- **Löschung:** erneute Authentifizierung mit Passwort und zweitem Faktor; allein besessene
  Team-Workspaces werden übertragen oder gelöscht. Der Zugriff endet sofort; nach
  `DELETION_GRACE_DAYS` bereinigt ein idempotenter Job Repositories, Index und personenbezogene Daten.
  Das Konto bleibt als anonymer Datensatz erhalten, weil Team-Historien darauf verweisen; die Oberfläche
  blendet den Namen aus. Git-Historien von Teams werden nicht automatisch umgeschrieben; die Entfernung
  ist ein Verfahren für Betreiber.
- **Löschjournal:** Jede Löschung und ihr Abschluss werden in die Datenbank und in die nur
  fortschreibbare Datei `deletion-journal.jsonl` geschrieben. Eine Wiederherstellung behält das Journal
  und führt es zusammen; journalisierte Löschungen werden beim Start erneut angewendet.
- **Export:** Hintergrundjobs mit Limits; Idee als Git-Bundle oder ZIP, Workspace-Archiv (Owner),
  Kontodaten mit allen lesbaren Ideen; kurzlebig; nur die anfragende Person lädt sie herunter, mit
  Berechtigungsprüfung beim Download.
- **Import:** nur über das Web, in Workspaces mit Schreibberechtigung; jede Revision wird validiert; nur
  aus der Historie erreichbare Objekte werden behalten; der Pack-Header wird vor dem Parsen geprüft;
  importierte Ideen erhalten eine neue UUID und `imported_from`; importierte Commits werden markiert und
  ihre Trailer ignoriert.
- **Backup und Wiederherstellung:** ein Archiv mit Datenbank, Repositories, Schlüssel und Journal;
  Schreibvorgänge pausieren kurz für die Konsistenz; die Wiederherstellung läuft offline und behält die
  ersetzten Daten.

## Konsequenzen

- Beschrieben in [operations.md](../operations.md) und [storage.md](../storage.md).

---

[ADRs](index.md) · [English](../../en/adr/0012-data-lifecycle.md)
