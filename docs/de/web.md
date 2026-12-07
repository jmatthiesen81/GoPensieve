# Weboberfläche

Eine schnelle, responsive, nur lesende Oberfläche in den Farben des Logos. Hier liest du Ideen,
Dokumente, Historie und Diffs, verwaltest Konten und Workspaces und importierst oder exportierst Ideen.
Inhalte werden nie im Browser bearbeitet.

## Ansichten

| Ansicht                             | Inhalt                                                                                                                  |
| ----------------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| Anmeldung, Registrierung, MFA       | Anmeldung, Registrierung je nach Modus, Bestätigung, Zurücksetzen des Passworts, Einladungen, Sprachwahl                |
| Workspaces                          | Persönliche und Team-Workspaces mit Rolle und Anzahlen; ein Team anlegen                                                |
| Dashboard                           | Ideen nach Status, zuletzt geänderte Ideen, Aktivität, offene Fragen, Anleitung zum Verbinden von MCP-Clients           |
| Ideen                               | Suche, Filter nach Status und Tag, Sortierung, Seitenaufteilung; Hinweis, solange der Index aufholt                     |
| Idee                                | Titel, Zusammenfassung, Status, Tags, Beziehungen, Dokumentbaum, Entscheidungen, Fragen, Fortschritt, Download          |
| Dokument                            | Gerendertes Markdown mit Inhaltsverzeichnis, Frontmatter, Quelltextansicht, historische Versionen                       |
| Historie                            | Commits mit Zeit, Autor, Client, Modell, Nachricht und Statistik, 30 pro Seite; importierte Commits sind gekennzeichnet |
| Changeset                           | Unified- oder Side-by-side-Diff; große Diffs werden gekürzt, mit Link zum vollständigen Diff der Datei                  |
| Entscheidungen, Fragen, Fortschritt | Übersichten, abgeleitet aus den strukturierten Dokumenten                                                               |
| Team und Einstellungen              | Mitglieder, Rollen, Einladungen, eingeschränkte Ideen, Kontingente, Import, Export, Ownership, Löschung                 |
| Zugriff                             | Einschränkung und Konzeptberechtigungen einer Idee                                                                      |
| Import                              | Hochladen von Bundles und ZIP-Dateien, Ergebnis mit allen Hinweisen                                                     |
| Konto                               | Autorisierte MCP-Clients, Sitzungen, MFA, Passwort, Sprache, Datenexport, Kontolöschung                                 |
| Meine Exporte                       | Laufende und fertige Exporte, Download                                                                                  |
| Administration                      | Konten, Einladungen, auffällige Anmeldungen, ausstehende Löschungen, Systemzustand, Reindex                             |

`gopensieve demo` zeigt jede Ansicht mit Beispieldaten und ohne Speicher (`make demo`).

## Gestaltungsregeln

- Markenfarben Cyan `#10f3f9`, Lavendel `#c9a7f5`, Pink `#fc60bc`, Navy `#041733`; helles, dunkles
  und System-Farbschema ([assets/brand](../../assets/brand/README.md)).
- Bedienung per Tastatur, sichtbarer Fokus, Skip-Link, ausreichender Kontrast in beiden Schemata;
  Diffs sind ohne Farbe verständlich (Zeichen und Beschriftungen für Screenreader). Jede Seite erreicht
  100 im Lighthouse-Audit zur Barrierefreiheit.
- Mobile Navigation; fixierter Header.
- Strikte Content Security Policy ohne Inline-Skripte oder -Styles; keine externen Ressourcen zur
  Laufzeit.
- Markdown ohne rohes HTML, bereinigt; externe Bilder werden zu Links; keine Skripte oder Frames.
  Relative Links führen zu Dokumenten des Repository; Links in einer historischen Ansicht bleiben in
  diesem Commit.
- Ausstehende Exporte aktualisieren nur ihre Liste (kein Neuladen der Seite), damit Fokus und
  Screenreader nicht gestört werden.
- Alle Seiten sind als `noindex` markiert.

## Sprachen

Englisch (Standard) und Deutsch sind vollständig; weitere Sprachen brauchen keine Codeänderung.

- Alles Sichtbare ist übersetzt: Seiten, Fehler und Formularprüfung, Anmelde- und Consent-Seiten,
  Mails, Status, Datums-, Zahlen- und Größenformate, relative Zeitangaben.
- Sprachwahl: Kontoeinstellung → Cookie (Umschalter auf jeder Seite) → `Accept-Language` →
  `APP_DEFAULT_LOCALE` → Englisch. Mails nutzen die Sprache des Empfängers; Einladungen an Personen
  ohne Konto nutzen die Sprache der einladenden Person.
- Kataloge: `internal/i18n/locales/en.json` (Referenz) und `de.json`, eingebettet in das Binary, mit
  Pluralformen (`.one`, `.other`) und benannten Platzhaltern ([ADR 0010](adr/0010-translations.md)).
- Tests schlagen fehl, wenn ein Schlüssel in einer Sprache fehlt, ein Schlüssel ungenutzt ist,
  Platzhalter abweichen oder eine Seite eine fehlende Übersetzung rendert.
- Nicht übersetzt: Inhalte (Ideen bleiben in der Sprache, in der sie geschrieben wurden),
  MCP-Tool-Namen, -Beschreibungen und Fehlercodes, weil sie sich an Modelle und Programme richten.

---

[Index](index.md) · [English](../en/web.md)
