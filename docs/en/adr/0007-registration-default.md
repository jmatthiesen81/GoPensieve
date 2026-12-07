# ADR 0007: Self-registration disabled by default

Status: implemented · 2026-12-07 · decided by the maintainer

## Context

The concept proposed invitation mode as default. A fresh instance should not accept new accounts
unless the operator decides so.

## Decision

- `REGISTRATION_MODE` defaults to `disabled`: only instance administrators invite new people.
  `invite` (team owners and admins invite too) and `public` (open registration with verification)
  are configured explicitly.
- With registration disabled, team owners and admins can add existing accounts only; inviting an
  unknown address is refused with a clear message, because the invited person could not register.

## Consequences

- Operators who want team invitations of new people set `REGISTRATION_MODE=invite`.
- Described in [security.md](../security.md#registration) and [dotenv.md](../dotenv.md).

---

[ADRs](index.md) · [Deutsch](../../de/adr/0007-registration-default.md)
