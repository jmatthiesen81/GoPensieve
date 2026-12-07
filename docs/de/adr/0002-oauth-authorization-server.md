# ADR 0002: Integrierter OAuth-Authorization-Server

Status: umgesetzt · 05.12.2026 · angenommen in Phase 0

## Kontext

Der MCP-Endpunkt ist eine OAuth-geschützte Ressource ([security.md](../security.md#mcp-autorisierung)). Das
offizielle MCP Go SDK (v1.9.0, Protokollversionen bis 2026-07-28) liefert die
Resource-Server-Seite (Bearer-Middleware, Protected Resource Metadata) und
einen Client, aber keinen Authorization Server. MCP-Clients registrieren sich
per Client ID Metadata Document (CIMD) oder Dynamic Client Registration (DCR).

Kandidat war ory/fosite. Die letzte Version (v0.49.0) stammt von Dezember
2024, bringt viele veraltete Abhängigkeiten mit und unterstützt weder DCR
noch CIMD, die wir ohnehin selbst bauen müssten.

## Entscheidung

Ein schlanker Authorization Server in `internal/oauth`, streng nach den
Standards und nur mit Kryptografie aus der Standardbibliothek:

- Nur Authorization Code Flow mit PKCE S256 (kein Implicit, kein Passwort, kein plain PKCE).
- DCR (RFC 7591) und CIMD mit SSRF-geschütztem Abruf (https, öffentliche IPs, 5 KiB, keine Weiterleitungen).
- Resource Indicators (RFC 8707), `iss`-Parameter (RFC 9207), Metadaten (RFC 8414), Revocation (RFC 7009).
- Opake Zufallstokens mit Präfix (`gpa_`, `gpr_`, …), gespeichert als SHA-256-Hash.
- Refresh-Token-Rotation; Wiederverwendung eines Refresh-Tokens oder Codes widerruft den ganzen Grant.
- Grants sind an die auf der Zustimmungsseite gewählten Workspaces gebunden.

Login, Zustimmungsseite und Workspace-Listen werden als Schnittstellen
übergeben; Sitzungen und Templates bleiben in der Anwendung.

## Nachgewiesen

- Ende-zu-Ende mit dem OAuth-Client des SDK: DCR und CIMD, Discovery, PKCE,
  Zustimmung, Token-Tausch, Tool-Aufruf; nur freigegebene Workspaces sichtbar.
- **Claude Code 2.1** verbindet sich und ruft Tools auf. Es nutzt CIMD
  (`client_id=https://claude.ai/oauth/claude-code-client-metadata`) und sendet
  `resource`, `offline_access` und `prompt=consent`.
- Abgewehrt: falscher PKCE-Verifier, Code-Wiederverwendung, abweichende
  Redirect-URI, nicht registrierte Redirect-URI (Fehlerseite statt
  Weiterleitung), Cross-Site-Zustimmung, falsche Ressource,
  Refresh-Token-Replay, gesperrte Konten.

## Konsequenzen

- Protokollcode und Tests liegen bei uns; der Umfang beschränkt sich auf das,
  was MCP braucht.
- ChatGPT- und claude.ai-Connectors werden gegen eine öffentlich erreichbare
  Instanz getestet (Phase 6).

---

[ADRs](index.md) · [English](../../en/adr/0002-oauth-authorization-server.md)
