# ADR 0013: Product name GoPensieve, license MPL-2.0

Status: implemented · 2026-12-07 · decided by the maintainer

## Context

"GoPensieve" was a working title, and the license, publisher and commercial use were open. Releases
on ghcr.io and the source code need a definite name and license.

## Decision

- The product name is **GoPensieve**.
- GoPensieve is licensed under the **Mozilla Public License 2.0** (SPDX `MPL-2.0`); the full text is
  in [LICENSE](../../../LICENSE).

## Alternatives

- Permissive licenses (MIT, Apache-2.0): allow closed modifications of GoPensieve itself.
- Strong copyleft (GPL-3.0, AGPL-3.0): would also bind software that only links or bundles it.

MPL-2.0 is a file-level copyleft: changes to GoPensieve's files stay open, while GoPensieve can be
combined with code under other licenses. Commercial use, including hosting, is allowed.

## Consequences

- `LICENSE` in the repository root contains the license; it also serves as the license notice for
  every source file (MPL-2.0, Exhibit A). Per-file headers are optional.
- Contributions are accepted under MPL-2.0.
- The container image carries the label `org.opencontainers.image.licenses=MPL-2.0`.
- The license grants no rights to the name or the logo (MPL-2.0, section 2.3); see
  [assets/brand](../../../assets/brand/README.md).
- All 42 modules linked into the binary are under permissive licenses compatible with MPL-2.0
  (BSD 25, MIT 10, Apache-2.0 7; checked 2026-12-07).
- Still open: the publisher of official releases ([roadmap.md](../roadmap.md#open-topics)).

---

[ADRs](index.md) · [Deutsch](../../de/adr/0013-name-and-license.md)
