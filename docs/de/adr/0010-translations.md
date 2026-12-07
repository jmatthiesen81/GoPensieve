# ADR 0010: Englisch und Deutsch mit JSON-Katalogen

Status: umgesetzt · 05.12.2026 · Anforderung des Maintainers, technischer Entwurf in Phase 1

## Kontext

Release 1.0 muss vollständig auf Englisch (Standard) und Deutsch vorliegen, einschließlich Mails sowie
Anmelde- und Zustimmungsseiten. Weitere Sprachen sollen ohne Codeänderung möglich sein. Das Konzept
schlug TOML-Kataloge mit go-i18n vor.

## Entscheidung

- Ein JSON-Katalog pro Sprache (`internal/i18n/locales/en.json` als Referenz, `de.json`), eingebettet
  mit `go:embed`, mit Pluralschlüsseln (`.one`, `.other`) und benannten Platzhaltern, umgesetzt in
  `internal/i18n` ohne externe Bibliothek.
- Sprachwahl: Kontoeinstellung, Cookie, `Accept-Language`, `APP_DEFAULT_LOCALE`, Englisch.
- Tests schlagen fehl bei fehlenden oder ungenutzten Schlüsseln, abweichenden Platzhaltern oder
  fehlenden Übersetzungen auf irgendeiner Seite.
- Inhalte, MCP-Tool-Beschreibungen und Fehlercodes werden nicht übersetzt.

## Konsequenzen

- Eine neue Sprache ist eine neue Katalogdatei plus ihr Eintrag in der Liste der unterstützten Locales.
- Beschrieben in [web.md](../web.md#sprachen).

---

[ADRs](index.md) · [English](../../en/adr/0010-translations.md)
