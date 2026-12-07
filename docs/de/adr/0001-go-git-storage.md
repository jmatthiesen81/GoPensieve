# ADR 0001: go-git für die Repository-Speicherung

Status: umgesetzt · 05.12.2026 · angenommen in Phase 0

## Kontext

Jede Idee ist ein Bare-Git-Repository ([storage.md](../storage.md)). Benötigt werden
atomare Multi-Datei-Commits ohne Working Tree, ein Compare-and-Swap auf
`main`, Historie, Diffs sowie Git-Bundles für Export und Import. Die Wahl
bestimmt auch das Runtime-Image: Eine reine Go-Bibliothek erlaubt distroless.

## Entscheidung

go-git v5 (`github.com/go-git/go-git/v5`) für Objekte, Trees, Commits und
Historie, mit drei eigenen Ergänzungen in `internal/storage/gitrepo`:

1. **Ref-Update nach Gits Lockfile-Verfahren.** go-gits eigenes
   Compare-and-Swap kürzt die Ref-Datei und schreibt sie neu; ein Absturz
   dazwischen hinterließe ein leeres Ref. Wir schreiben exklusiv
   `refs/heads/main.lock`, prüfen den alten Wert, synchronisieren und
   benennen um, wie Git selbst.
2. **`syncfs` vor jedem Ref-Update**, damit ein veröffentlichter Commit nie auf
   Objekte zeigt, die bei einem Stromausfall verloren gingen.
3. **Bundle-Codec.** go-git kann keine Bundles. Wir schreiben v2-Bundles mit
   go-gits Packfile-Encoder und lesen v2/v3-Bundles in ein temporäres
   Repository, in dem jede Revision vor der Veröffentlichung geprüft wird.

## Nachgewiesen

- 16 parallele Schreiber mit gleicher Basis: genau ein Commit, 15 Konflikte.
- `git fsck --strict` ist sauber; Bundles lassen sich mit `git clone` klonen,
  mit `git bundle create` erzeugte Bundles lassen sich importieren.
- Symlinks, Submodule, ausführbare Dateien oder ungültige Pfade irgendwo in
  einer importierten Historie werden abgelehnt, ohne Reste zu hinterlassen.

## Konsequenzen

- Das Runtime-Image bleibt `distroless/static` (kein Git-Binary, keine Shell).
- Packed Refs oder `git gc` von außen sind nicht vorgesehen; Lesen
  unterstützt Packed Refs, Schreiben erzeugt immer lose Refs.

---

[ADRs](index.md) · [English](../../en/adr/0001-go-git-storage.md)
