# ADR 0006: Workspaces als Mandantengrenze, Rollen und Konzeptberechtigungen

Status: umgesetzt · 05.12.2026 · entschieden vom Maintainer (Umfang), technischer Entwurf aus dem Konzept

## Kontext

Dieselbe Instanz bedient Einzelpersonen, Teams und öffentliche Registrierungen. Niemand darf fremde
Inhalte sehen, auch nicht über Suche, Historie, Beziehungen, Exporte oder Zählungen.

## Entscheidung

- Workspaces sind die Mandantengrenze. Jedes Konto hat genau einen persönlichen Workspace;
  Zusammenarbeit findet in Team-Workspaces statt. Eine Idee gehört ihr ganzes Leben lang zu genau einem
  Workspace.
- Workspace-Rollen owner, admin, member, viewer; Instanzrollen admin und member. Die Instanzrolle gewährt
  keinen Zugriff auf Inhalte.
- Ideen können eingeschränkt werden; members und viewers brauchen dann eine Konzeptberechtigung (owner,
  writer, reader). Konzeptberechtigungen erweitern nie die Workspace-Rolle.
- Jedes Team behält mindestens einen Owner.
- Prüfungen erfolgen zentral in den Diensten, standardmäßig verweigernd, auf jedem Zugriffsweg; fremde
  IDs werden mit `NOT_FOUND` beantwortet. MCP-Zugriff ist zusätzlich auf die Workspaces und Scopes des
  Grants beschränkt; neue Mitgliedschaften erweitern nie einen Grant.
- Keine öffentlichen Inhalte in 1.0.

## Konsequenzen

- Beschrieben in [domain.md](../domain.md#workspaces) und
  [security.md](../security.md#rollen-und-berechtigungen).
- Eine Testmatrix zur Mandantentrennung deckt jeden Zugriffsweg ab ([quality.md](../quality.md)).

---

[ADRs](index.md) · [English](../../en/adr/0006-tenancy-and-permissions.md)
