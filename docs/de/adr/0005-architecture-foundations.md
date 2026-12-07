# ADR 0005: MCP-first, ein Git-Repository pro Idee, eine Instanz

Status: umgesetzt · 05.12.2026 · aus den Anforderungen des Maintainers und dem Konzept-Review

## Kontext

Agenten erstellen und verfeinern Ideen in Gesprächen; Menschen lesen und verfolgen sie. Inhalte müssen
eine vollständige Historie behalten, ohne GoPensieve lesbar bleiben und vom Betreiber ohne externe
Dienste gehostet werden können.

## Entscheidung

- **MCP ist der einzige Weg, Inhalte zu schreiben.** Die Weboberfläche ist für Inhalte schreibgeschützt;
  Anmeldung, Administration und der Import ganzer Ideen bleiben interaktiv.
- **Ein Bare-Git-Repository pro Idee**, Branch `main`, lineare Historie; ein Schreibvorgang ist ein
  Commit. Git ist der maßgebliche Speicher für Inhalte; es gibt keinen separaten Diff- oder
  Snapshot-Speicher.
- **Typisierte Metadaten** in `idea.yaml`, Inhalte als Markdown, stabile UUIDs.
- **SQLite** enthält Konten, Berechtigungen, technischen Zustand und den Suchindex; die Zuordnung von
  Ideen zu Mandanten liegt nur dort.
- **Gemeinsame Anwendungsdienste** enthalten alle Regeln; Adapter (MCP, Web, CLI) enthalten keine.
- **Eine Instanz pro Datenverzeichnis**, erzwungen durch eine Dateisperre; kein Clustering.
- **Ein statisches Go-Binary** mit eingebetteter Weboberfläche, ausgeliefert als Container-Image; zur
  Laufzeit kein externer Dienst.

## Alternativen

- Inhalte in einer Datenbank mit eigener Versionierung: abgelehnt, Git liefert Historie, Diffs und
  Portabilität.
- Ein Repository pro Workspace: abgelehnt, Historien und Exporte unabhängiger Ideen würden sich
  vermischen.
- Mehrere Schreiber auf gemeinsamem Speicher: für 1.0 abgelehnt; die Kapazität einer Instanz reicht aus
  ([quality.md](../quality.md#kapazität)).

## Konsequenzen

- Beschrieben in [architecture.md](../architecture.md) und [storage.md](../storage.md).
- Eine Skalierung über eine Instanz hinaus bräuchte einen neuen ADR (z. B. PostgreSQL, verteilter
  Speicher), und zwar erst, wenn gemessener Bedarf es erfordert.

---

[ADRs](index.md) · [English](../../en/adr/0005-architecture-foundations.md)
