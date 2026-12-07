# ADR 0004: Vollständiger Umfang für Release 1.0, Phasen nur als Reihenfolge

Status: umgesetzt · 05.12.2026 · entschieden vom Maintainer

## Kontext

Ein früherer Plan sah ein erstes Release mit reduziertem Funktionsumfang vor (ein Nutzer, keine MFA,
kein Import/Export). GoPensieve soll ab dem ersten Release als Ganzes nutzbar und verteilbar sein: Eine
Instanz, die später für ein Team oder die Öffentlichkeit geöffnet wird, darf keine Migration ihres
Sicherheitsmodells benötigen.

## Entscheidung

- Release 1.0 enthält den vollständigen Umfang: mehrere Nutzer, persönliche und Team-Workspaces,
  Konzeptberechtigungen, konfigurierbare Selbstregistrierung, MFA, Mandantentrennung, Kontingente,
  Import und Export, Englisch und Deutsch, Auslieferung als Multi-Arch-Container-Image.
- Entwicklungsphasen legen nur die Reihenfolge der Umsetzung fest, nie den Umfang.
- Keine Anforderung wird unter Verweis auf eine Phase gestrichen, durch Platzhalter, Mocks, Stubs oder
  `TODO`-Implementierungen ersetzt oder hinter einem dauerhaft deaktivierten Feature-Flag versteckt.
- Release 1.0 ist erreicht, wenn die Definition of Done erfüllt ist
  ([quality.md](../quality.md#definition-of-done)).

## Alternativen

- Ein minimales erstes Release und Funktionen später: abgelehnt, weil sich Sicherheit, Mandantenmodell
  und Datenformate ändern würden, nachdem Betreiber es bereits nutzen.

## Konsequenzen

- Jede Phase endete mit vollständiger, getesteter Funktionalität; unfertige Funktionen blieben aus der
  Oberfläche heraus.
- Der Begriff „MVP“ wird nicht verwendet.

---

[ADRs](index.md) · [English](../../en/adr/0004-release-scope.md)
