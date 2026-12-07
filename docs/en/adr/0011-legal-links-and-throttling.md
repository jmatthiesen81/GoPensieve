# ADR 0011: Mandatory legal links and staged sign-in throttling

Status: implemented · 2026-12-06 · decided by the maintainer

## Context

Operators must provide privacy information, and public instances a legal notice. Sign-in limits per
address must not let an attacker lock out the real user, and behind a reverse proxy every request
would carry the proxy's address.

## Decision

- `PRIVACY_URL` is required: without it the server and the CLI refuse to start. `IMPRINT_URL` is
  required for `REGISTRATION_MODE=public`. Both must be absolute https URLs (http only for
  localhost); documentation placeholders are rejected. The links appear on every page.
- Throttling in stages: per address in memory (30 failures in 15 minutes), per account and address
  in the database (10 failures, blocks only this combination), per account from any address growing
  waiting times from 20 failures and a notice for administrators.
- `TRUSTED_PROXIES` lists the proxies that may set `X-Forwarded-For`.

## Consequences

- Described in [dotenv.md](../dotenv.md) and [security.md](../security.md#sign-in-throttling).
- Later hardening (2026-12-07): IPv6 limits per /64 network, at most four password hashes at a time,
  five self-registrations per address and hour.

---

[ADRs](index.md) · [Deutsch](../../de/adr/0011-legal-links-and-throttling.md)
