# Security

How GoPensieve authenticates people and MCP clients, which rules decide access, and which threats
the design addresses. Operational security (TLS, proxies, public instances, deletion procedures) is
in [operations.md](operations.md).

## Accounts and sessions

The web interface and MCP authorization share one account system, but a browser sign-in is never
an MCP authorization: the user grants each client access explicitly. Browser sessions and MCP tokens
have separate lifecycles and are never accepted in place of each other.

- The first administrator is created once with `gopensieve admin create`; there are no default
  credentials.
- Passwords: Argon2id (64 MiB, 3 passes) with a random salt per password, at least 12 characters.
  At most 4 hashes are computed at the same time, so sign-in floods cannot exhaust the memory.
- Sessions: a random token in a `HttpOnly`, `SameSite=Lax` cookie (`Secure` with https), stored as a
  hash, revocable; a new session at every sign-in. Every state-changing form carries a CSRF token and
  is checked for same origin.
- Generic error messages; no account enumeration through sign-in, registration or password reset.
- A password reset ends all sessions and MCP authorizations; a locked account loses access at once.
  Users revoke single sessions and authorizations under Account.

### Registration

| Mode                 | Behavior                                                                                                            |
| -------------------- | ------------------------------------------------------------------------------------------------------------------- |
| `disabled` (default) | No self-registration; only instance administrators invite new people ([ADR 0007](adr/0007-registration-default.md)) |
| `invite`             | Registration only through an invitation, bound to the invited address; team owners and admins invite too            |
| `public`             | Open registration with mandatory email verification                                                                 |

- Email addresses are normalized; accounts are unique. No privileges come from request parameters.
- Before verification there is no workspace, no MCP grant and no regular session; activation creates
  the personal workspace atomically and never twice.
- Invitation, verification and reset links are random one-time tokens, stored as hashes, with an
  expiry. An invitation is valid only for the invited address and only for a role the inviter may
  assign. Without mail delivery, only instance administrators get a link to pass on personally; team
  invitations of new addresses need mail, because registering through the link activates the account
  without a separate verification.
- `public` requires working SMTP, an `IMPRINT_URL` and `MFA_REQUIRED` of at least `admins`, and
  limits self-registrations to 5 per address (IPv6: per /64) and hour. The configuration is validated
  at start.
- Mail is sent with TLS and with cooldowns per recipient and an hourly limit per instance. During a
  cooldown, a link already sent stays valid.

### Two-factor authentication

- TOTP (RFC 6238) with confirmation by code at setup; each time step is accepted once.
- Ten recovery codes, stored as hashes, each valid once.
- Secrets are encrypted (AES-256-GCM) with the key in `keys/secret.key`, which belongs into every
  backup.
- Disabling needs the password. `MFA_REQUIRED` (`none`, `admins`, `all`) forces the setup before any
  other action, including authorizing an MCP client.
- Instance administrators can reset the MFA of another account after checking the identity outside
  the system (audited; sessions and authorizations end).

### Sign-in throttling

- Per address (IPv6: per /64): 30 failures in 15 minutes block the address (in memory).
- Per account and address: 10 failures in 15 minutes block only this combination (stored), so nobody
  can lock out the real user.
- Per account from any address: from 20 failures, waiting times grow (1 s, 2 s, 4 s … up to a minute)
  and administrators see the account as suspicious.
- `TRUSTED_PROXIES` decides who may set `X-Forwarded-For`.

## MCP authorization

`/mcp` is an OAuth protected resource; GoPensieve contains its own authorization server
([ADR 0002](adr/0002-oauth-authorization-server.md)).

1. The client discovers the protected resource metadata and the authorization server metadata
   (RFC 9728, RFC 8414).
2. It registers by Dynamic Client Registration (RFC 7591) or uses a Client ID Metadata Document (an
   HTTPS URL as `client_id`).
3. Authorization code flow with PKCE (S256 only); the user signs in (including MFA) and approves on
   the consent page.
4. Access tokens are bound to the MCP resource (RFC 8707) and the granted scopes; every request
   checks token, expiry, resource and permissions. The authorization response carries `iss`
   (RFC 9207).
5. Refresh tokens rotate; reusing one revokes the grant. Revoking a grant ends all further access.

Details:

- Redirect URIs must match exactly; for loopback addresses only the port may vary. Codes live one
  minute and are single-use; reuse revokes the grant.
- Tokens are opaque random values, stored only as hashes.
- Client metadata documents are fetched with timeouts, a size limit, without redirects and only from
  public addresses (special-purpose ranges such as private, loopback, NAT64 and 6to4 are refused).
- Registration, authorization and token endpoints are limited per address; clients without a grant
  are removed after 24 hours.
- The consent page shows the client, its redirect target, and lets the user choose the workspaces and
  the scopes separately for reading and writing. New memberships never extend an existing grant;
  removing a member also removes the workspace from that member's grants.
- No token passthrough to other services; secrets and tokens never appear in commits, logs or tool
  output.

Scopes: `workspaces:read`, `ideas:read`, `ideas:write`, `documents:read`, `documents:write`,
`history:read`, `progress:write`.

## Roles and permissions

Instance roles: `admin`, `member`. The instance role alone gives no workspace membership and no access
to content.

| Workspace role | Content                                                    | Management                                                            |
| -------------- | ---------------------------------------------------------- | --------------------------------------------------------------------- |
| Owner          | Read and write all ideas                                   | Members, roles, ownership transfer, export, deletion of the workspace |
| Admin          | Read and write all ideas                                   | Members and concept permissions; no ownership transfer or deletion    |
| Member         | Read and write ideas that are not restricted; create ideas | No management                                                         |
| Viewer         | Read ideas that are not restricted                         | No management                                                         |

- Ideas in a team are accessible to its members according to their role. **Restricted** ideas need an
  additional concept permission (`owner`, `writer`, `reader`) for members and viewers.
- Concept permissions never extend the workspace role: a viewer stays read-only with `writer`.
  Changing permissions is reserved for workspace owners and admins.
- A personal workspace is only accessible to its owner.

Enforcement:

- Every check happens centrally in the application services, deny by default, on every access path:
  search, history, diff, export, relations and context included.
- The authenticated user is determined by the server; UUIDs are no security boundary. Foreign or
  unknown IDs answer with a neutral `NOT_FOUND`.
- Revoked memberships and grants stop further access at once; a write re-checks the permission right
  before it publishes.
- Browser sessions read, but never write content; the import of whole ideas is the only write in the
  web interface.

The rules are verified by an isolation test matrix on every access path ([quality.md](quality.md)).

## Threats and countermeasures

| Threat                               | Countermeasure                                                                                               |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------ |
| Access across tenants, IDOR          | Central workspace policy, foreign keys, permission filters before ranking and counting, tests for every path |
| Abuse of public registration         | Verification, one-time tokens, rate limits, quotas, account limit, locking                                   |
| Unauthorized access                  | Authentication, scopes, grant workspaces and permissions on every path                                       |
| Prompt injection from stored content | Content is marked as untrusted data; the server performs no automatic actions                                |
| Credential leaks                     | Hashed secrets, no secrets in logs, rotation and incident process                                            |
| Path traversal, Git abuse            | Strict path rules, no shell, hooks or remotes, validated imports                                             |
| XSS through Markdown or diffs        | Escaping, sanitizing, no raw HTML, external images as links, strict CSP                                      |
| Lost updates                         | `base_commit`, compare-and-swap, repository locks, idempotency                                               |
| Token theft                          | HTTPS, short lifetimes, hashed storage, rotation, revocation                                                 |
| Data loss, index errors              | Git as authoritative store, reconciliation, tested backups                                                   |
| Denial of service, oversized input   | Size limits, quotas, rate limits, bounded hashing and Git writes, bounded imports                            |
| Unintended publication               | Private repositories, no external images or remotes                                                          |

## Audit and logging

The audit log records time, user, client, operation, target, result and commit where applicable.
Normal logs contain no prompts, tokens, passwords or document contents. Business history (Git) and
security log are separate.

External MCP clients process transferred content under their own terms; self-hosting alone does not
guarantee confidentiality towards the AI provider.

---

[Index](index.md) · [Deutsch](../de/security.md)
