# Architekturentscheidungen

Jede Änderung an Umfang, Architektur, Schnittstellen, Datenformaten, Sicherheitsregeln oder Betrieb von
GoPensieve wird als Architecture Decision Record (ADR) vorgeschlagen, entschieden und nachverfolgt. Die ADRs
und die Themendokumente ersetzen das frühere Konzeptdokument: Die Themendokumente beschreiben den aktuellen
Stand, die ADRs erklären, wie er entschieden wurde.

## Ablauf

```mermaid
flowchart LR
    P[vorgeschlagen] -->|Maintainer stimmt zu| A[angenommen]
    P -->|Maintainer lehnt ab| R[abgelehnt]
    A -->|Code, Tests und Doku fertig| I[umgesetzt]
    A -.->|durch neueren ADR ersetzt| S[abgelöst]
    I -.->|durch neueren ADR ersetzt| S
```

1. **Vorschlagen.** [template.md](template.md) mit der nächsten freien Nummer nach
   `NNNN-<kurzer-englischer-slug>.md` kopieren, in `docs/en/adr/` und `docs/de/adr/` (gleicher Dateiname).
   Status `vorgeschlagen`. Agenten dürfen ADRs vorschlagen; einen anderen Status setzen sie nie selbst.
2. **Entscheiden.** Der Maintainer nimmt den ADR an oder lehnt ihn ab. Die Statuszeile hält die
   Entscheidung mit Datum und Entscheider fest. Ein abgelehnter ADR bleibt mit seiner Begründung in der
   Liste, damit die Frage nicht ohne neue Argumente erneut aufkommt.
3. **Umsetzen.** Code, Tests und die betroffenen Themendokumente folgen dem angenommenen ADR. Sind alle
   fertig, wird der Status `umgesetzt`.
4. **Ersetzen, nie umschreiben.** Ein angenommener oder umgesetzter ADR wird inhaltlich nicht geändert;
   ein neuer ADR löst ihn ab, und der alte erhält `abgelöst durch NNNN`. Korrekturen von Tippfehlern und
   Links sind erlaubt.

Die Themendokumente in `docs/` beschreiben immer den umgesetzten Stand. Ein vorgeschlagener oder
angenommener ADR, der noch nicht umgesetzt ist, ändert sie nicht.

## Statuszeile

```text
Status: <vorgeschlagen | angenommen | abgelehnt | umgesetzt | abgelöst durch NNNN> · <Datum> · <wer entschieden hat oder Herkunft>
```

## Einträge

| ADR                                          | Titel                                                            | Status    |
| -------------------------------------------- | ---------------------------------------------------------------- | --------- |
| [0001](0001-go-git-storage.md)               | go-git für die Repository-Speicherung                            | umgesetzt |
| [0002](0002-oauth-authorization-server.md)   | Integrierter OAuth-Authorization-Server                          | umgesetzt |
| [0003](0003-sqlite-search-and-migrations.md) | SQLite-Treiber, Suche, Migrationen und Backup                    | umgesetzt |
| [0004](0004-release-scope.md)                | Vollständiger Umfang für Release 1.0, Phasen nur als Reihenfolge | umgesetzt |
| [0005](0005-architecture-foundations.md)     | MCP-first, ein Git-Repository pro Idee, eine Instanz             | umgesetzt |
| [0006](0006-tenancy-and-permissions.md)      | Workspaces als Mandantengrenze, Rollen und Konzeptberechtigungen | umgesetzt |
| [0007](0007-registration-default.md)         | Selbstregistrierung standardmäßig deaktiviert                    | umgesetzt |
| [0008](0008-mcp-interface.md)                | Zwölf Tools, Dokumentschemata, schrittweiser Kontext             | umgesetzt |
| [0009](0009-web-stack.md)                    | Serverseitig gerenderte Weboberfläche ohne Frontend-Framework    | umgesetzt |
| [0010](0010-translations.md)                 | Englisch und Deutsch mit JSON-Katalogen                          | umgesetzt |
| [0011](0011-legal-links-and-throttling.md)   | Pflicht-Rechtslinks und gestufte Drosselung von Anmeldeversuchen | umgesetzt |
| [0012](0012-data-lifecycle.md)               | Löschung, Export, Import und das Löschjournal                    | umgesetzt |
| [0013](0013-name-and-license.md)             | Produktname GoPensieve, Lizenz MPL-2.0                           | umgesetzt |

---

[Index](../index.md) · [English](../../en/adr/index.md)
