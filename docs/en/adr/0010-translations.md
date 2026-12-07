# ADR 0010: English and German with JSON catalogs

Status: implemented · 2026-12-05 · requirement of the maintainer, technical design in phase 1

## Context

Release 1.0 must be complete in English (default) and German, including mails and the sign-in and
consent pages. Further languages should need no code change. The concept proposed TOML catalogs with
go-i18n.

## Decision

- One JSON catalog per language (`internal/i18n/locales/en.json` as reference, `de.json`), embedded
  with `go:embed`, with plural keys (`.one`, `.other`) and named placeholders, implemented in
  `internal/i18n` without an external library.
- Language choice: account setting, cookie, `Accept-Language`, `APP_DEFAULT_LOCALE`, English.
- Tests fail on missing or unused keys, differing placeholders, or missing translations on any page.
- Content, MCP tool descriptions and error codes are not translated.

## Consequences

- A new language is a new catalog file plus its entry in the list of supported locales.
- Described in [web.md](../web.md#languages).

---

[ADRs](index.md) · [Deutsch](../../de/adr/0010-translations.md)
