# ADR 0011: Pflicht-Rechtslinks und gestufte Drosselung von Anmeldeversuchen

Status: umgesetzt · 06.12.2026 · entschieden vom Maintainer

## Kontext

Betreiber müssen Datenschutzinformationen bereitstellen, öffentliche Instanzen zusätzlich ein Impressum.
Anmeldelimits pro Adresse dürfen es einem Angreifer nicht ermöglichen, den echten Nutzer auszusperren,
und hinter einem Reverse Proxy trüge jede Anfrage die Adresse des Proxys.

## Entscheidung

- `PRIVACY_URL` ist Pflicht: Ohne sie verweigern Server und CLI den Start. `IMPRINT_URL` ist Pflicht
  für `REGISTRATION_MODE=public`. Beide müssen absolute https-URLs sein (http nur für localhost);
  Platzhalter aus der Dokumentation werden abgelehnt. Die Links erscheinen auf jeder Seite.
- Drosselung in Stufen: pro Adresse im Speicher (30 Fehlversuche in 15 Minuten), pro Konto und Adresse
  in der Datenbank (10 Fehlversuche, sperrt nur diese Kombination), pro Konto von beliebigen Adressen
  wachsende Wartezeiten ab 20 Fehlversuchen und ein Hinweis an die Administratoren.
- `TRUSTED_PROXIES` listet die Proxys, die `X-Forwarded-For` setzen dürfen.

## Konsequenzen

- Beschrieben in [dotenv.md](../dotenv.md) und
  [security.md](../security.md#drosselung-von-anmeldeversuchen).
- Spätere Härtung (07.12.2026): IPv6-Limits pro /64-Netz, höchstens vier Passwort-Hashes gleichzeitig,
  fünf Selbstregistrierungen pro Adresse und Stunde.

---

[ADRs](index.md) · [English](../../en/adr/0011-legal-links-and-throttling.md)
