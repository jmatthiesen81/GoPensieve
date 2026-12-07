# ADR 0007: Selbstregistrierung standardmäßig deaktiviert

Status: umgesetzt · 07.12.2026 · entschieden vom Maintainer

## Kontext

Das Konzept schlug den Einladungsmodus als Standard vor. Eine frische Instanz soll keine neuen Konten
annehmen, solange der Betreiber das nicht entscheidet.

## Entscheidung

- `REGISTRATION_MODE` ist standardmäßig `disabled`: Nur Instanzadministratoren laden neue Personen ein.
  `invite` (auch Team-Owner und -Admins laden ein) und `public` (offene Registrierung mit Verifizierung)
  werden ausdrücklich konfiguriert.
- Bei deaktivierter Registrierung können Team-Owner und -Admins nur bestehende Konten hinzufügen; die
  Einladung einer unbekannten Adresse wird mit einer klaren Meldung abgelehnt, weil sich die eingeladene
  Person nicht registrieren könnte.

## Konsequenzen

- Betreiber, die Team-Einladungen neuer Personen wollen, setzen `REGISTRATION_MODE=invite`.
- Beschrieben in [security.md](../security.md#registrierung) und [dotenv.md](../dotenv.md).

---

[ADRs](index.md) · [English](../../en/adr/0007-registration-default.md)
