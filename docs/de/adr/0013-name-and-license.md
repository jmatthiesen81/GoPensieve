# ADR 0013: Produktname GoPensieve, Lizenz MPL-2.0

Status: umgesetzt · 07.12.2026 · entschieden vom Maintainer

## Kontext

„GoPensieve“ war ein Arbeitstitel; Lizenz, Herausgeber und kommerzielle Nutzung waren offen.
Releases auf ghcr.io und der Quellcode brauchen einen festen Namen und eine Lizenz.

## Entscheidung

- Der Produktname ist **GoPensieve**.
- GoPensieve steht unter der **Mozilla Public License 2.0** (SPDX `MPL-2.0`); der vollständige Text
  liegt in [LICENSE](../../../LICENSE).

## Alternativen

- Freizügige Lizenzen (MIT, Apache-2.0): erlauben geschlossene Änderungen an GoPensieve selbst.
- Starkes Copyleft (GPL-3.0, AGPL-3.0): würde auch Software binden, die GoPensieve nur einbindet oder
  mit ausliefert.

MPL-2.0 ist ein Copyleft auf Dateiebene: Änderungen an den Dateien von GoPensieve bleiben offen,
während sich GoPensieve mit Code unter anderen Lizenzen kombinieren lässt. Kommerzielle Nutzung,
auch das Hosting, ist erlaubt.

## Konsequenzen

- `LICENSE` im Projekt-Root enthält die Lizenz und dient zugleich als Lizenzhinweis für jede
  Quelldatei (MPL-2.0, Exhibit A). Hinweise in jeder einzelnen Datei sind optional.
- Beiträge werden unter MPL-2.0 angenommen.
- Das Container-Image trägt das Label `org.opencontainers.image.licenses=MPL-2.0`.
- Die Lizenz gewährt keine Rechte am Namen oder am Logo (MPL-2.0, Abschnitt 2.3); siehe
  [assets/brand](../../../assets/brand/README.md).
- Alle 42 in das Binary gelinkten Module stehen unter freizügigen, mit MPL-2.0 verträglichen Lizenzen
  (BSD 25, MIT 10, Apache-2.0 7; geprüft am 07.12.2026).
- Weiter offen: der Herausgeber offizieller Releases ([roadmap.md](../roadmap.md#offene-themen)).

---

[ADRs](index.md) · [English](../../en/adr/0013-name-and-license.md)
