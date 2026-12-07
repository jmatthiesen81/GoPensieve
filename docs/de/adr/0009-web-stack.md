# ADR 0009: Serverseitig gerenderte Weboberfläche ohne Frontend-Framework

Status: umgesetzt · 05.12.2026 · technische Entscheidung in Phase 1, Oberfläche vom Maintainer freigegeben

## Kontext

Das Konzept schlug Go-Templates mit HTMX und Tailwind CSS vor. Die Oberfläche ist schreibgeschützt, muss
mit einer strikten Content Security Policy funktionieren und darf nichts aus externen Quellen laden.

## Entscheidung

- Seiten werden auf dem Server mit `html/template` gerendert; reines CSS mit Custom Properties für die
  Markenfarben und helle/dunkle Farbschemata; ein kleines Skript für Theme, Menü und das Polling
  ausstehender Exporte.
- Kein HTMX, kein Tailwind, kein Build-Schritt für Assets; Asset-URLs tragen zum Caching einen
  Inhalts-Hash.
- Content Security Policy ohne Inline-Skripte oder -Styles; keine externen Ressourcen.

## Alternativen

- HTMX und Tailwind: für eine schreibgeschützte Oberfläche nicht nötig; Tailwind brächte eine
  Build-Stufe mit.
- Eine Single-Page-Application: mehr Code, eine zusätzlich abzusichernde API, kein Nutzen fürs Lesen.

## Konsequenzen

- Das Design ist freigegeben und wird erweitert, nicht neu gestaltet ([web.md](../web.md)).

---

[ADRs](index.md) · [English](../../en/adr/0009-web-stack.md)
