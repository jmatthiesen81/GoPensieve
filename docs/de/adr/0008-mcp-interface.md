# ADR 0008: Zwölf Tools, Dokumentschemata, schrittweiser Kontext

Status: umgesetzt · 05.12.2026 · aus dem Konzept-Review (Version 1.2)

## Kontext

MCP-Clients wählen aus langen Tool-Listen schlechter aus, und jede Tool-Beschreibung kostet Kontext.
Entscheidungen, offene Fragen und Fortschritt müssen für die Weboberfläche und für andere Agenten
maschinenlesbar sein. Agenten haben oft wenig Kontextbudget.

## Entscheidung

- Zwölf Tools decken jede Operation ab ([mcp.md](../mcp.md#tools)); alle schreibenden Tools nutzen eine
  gemeinsame Changeset-Engine. Keine destruktiven Tools, keine Befehlsausführung.
- Strukturierte Dokumente (Entscheidungen, offene Fragen, Fortschrittsberichte) haben feste, versionierte
  YAML-Frontmatter-Schemata, die bei jedem Schreibvorgang validiert werden; die IDs vergibt der Server.
- Vorschläge und Entscheidungen sind getrennt: Agenten legen `proposed` an; `accepted` und `rejected`
  erfordern eine ausdrückliche Bestätigung durch den Nutzer, festgehalten in `decided_by`. Fortschritt
  unterscheidet `claimed` von `verified`.
- `context_get` lädt Kontext schrittweise (`overview`, `standard`, `full`) mit festem Commit und
  `next`-Hinweisen.

## Konsequenzen

- Beschrieben in [mcp.md](../mcp.md) und [domain.md](../domain.md#strukturierte-dokumente).
- MCP-Ressourcen und -Prompts sind ein späteres Thema ([roadmap.md](../roadmap.md#nach-release-10)).

---

[ADRs](index.md) · [English](../../en/adr/0008-mcp-interface.md)
