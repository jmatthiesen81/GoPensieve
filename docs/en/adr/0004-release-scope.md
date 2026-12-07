# ADR 0004: Complete release 1.0 scope, phases only as order

Status: implemented · 2026-12-05 · decided by the maintainer

## Context

An earlier plan considered a first release with reduced functionality (single user, no MFA, no
import/export). GoPensieve is meant to be usable and distributable as a whole from the first release:
an instance that is opened to a team or the public later must not need a migration of its security
model.

## Decision

- Release 1.0 contains the complete scope: multiple users, personal and team workspaces, concept
  permissions, configurable self-registration, MFA, tenant isolation, quotas, import and export,
  English and German, delivery as a multi-arch container image.
- Development phases define only the order of implementation, never the scope.
- No requirement is dropped with reference to a phase, replaced by placeholders, mocks, stubs or
  `TODO` implementations, or hidden behind a permanently disabled feature flag.
- Release 1.0 is reached when the Definition of Done is met ([quality.md](../quality.md#definition-of-done)).

## Alternatives

- A minimal first release and features later: rejected, because security, tenancy and data
  formats would change after operators started using it.

## Consequences

- Every phase ended with complete, tested functionality; unfinished features stayed out of the
  interface.
- The term "MVP" is not used.

---

[ADRs](index.md) · [Deutsch](../../de/adr/0004-release-scope.md)
