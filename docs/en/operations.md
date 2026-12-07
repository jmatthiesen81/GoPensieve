# Operations

🇩🇪 [Deutsche Fassung](../de/operations.md)

This guide covers installing, running, backing up and maintaining a GoPensieve instance. All settings
with their defaults are in [dotenv.md](dotenv.md).

GoPensieve is one container with one data directory. It needs no external services at runtime; mail
(SMTP) is optional except for public registration and password reset.

## Profiles

The same image serves three profiles; only the configuration differs.

| Profile  | Settings                                                                                                                                                                    |
| -------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Personal | `REGISTRATION_MODE=disabled` (default), one account (the administrator).                                                                                                    |
| Team     | `REGISTRATION_MODE=disabled` (administrators invite everybody) or `invite` (team owners and admins invite new people too), SMTP recommended.                                |
| Public   | `REGISTRATION_MODE=public`, SMTP, `IMPRINT_URL`, `MFA_REQUIRED=admins` or `all`, `INSTANCE_MAX_USERS`, rate limits on (default). See [Public instances](#public-instances). |

A publicly reachable instance never makes documents public: every page and every MCP call needs an
account with access to the workspace.

## Installation

```bash
git clone <repository> gopensieve && cd gopensieve     # or copy compose.yaml, .env and .env.local.example
cp .env.local.example .env.local                         # server-specific values and secrets
mkdir -p volumes/gopensieve
docker compose up -d
```

Set at least `APP_BASE_URL` and `PRIVACY_URL` (the container does not start without a privacy link).
The container runs as `GOPENSIEVE_UID:GOPENSIEVE_GID` (default 1000:1000); the directory
`volumes/gopensieve` must belong to this user.

Create the first administrator (the password is prompted):

```bash
docker compose exec gopensieve /gopensieve admin create --email you@example.org --name "Your Name"
```

Sign in at `APP_BASE_URL/login`. With `MFA_REQUIRED=admins` (default), the administrator sets up
two-factor authentication at the first sign-in.

### Connecting MCP clients

The MCP endpoint is `APP_BASE_URL/mcp` (Streamable HTTP with OAuth 2.1). Clients register themselves
(Dynamic Client Registration or Client ID Metadata Documents); the user confirms the access in the
browser and chooses the workspaces and permissions.

| Client        | Setup                                                                                                                         |
| ------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| Claude Code   | `claude mcp add --transport http gopensieve https://ideas.example.org/mcp`, then `claude mcp login gopensieve`                |
| claude.ai     | Settings → Connectors → add a custom connector with the MCP URL; the instance must be reachable from the internet over https. |
| MCP Inspector | Transport "Streamable HTTP", URL `https://ideas.example.org/mcp`, sign in with OAuth.                                         |
| Other clients | Any client supporting MCP Streamable HTTP with OAuth 2.1 and PKCE.                                                            |

Users see and revoke their authorizations under Account → Authorized MCP clients.

## TLS and reverse proxy

The container publishes port 8080 on `127.0.0.1` only. For access from other machines put a TLS reverse
proxy in front.

**Bundled Caddy** (automatic Let's Encrypt certificates): set `GOPENSIEVE_DOMAIN` (and optionally
`ACME_EMAIL`) in `.env`, set `TRUSTED_PROXIES=172.16.0.0/12` and start

```bash
docker compose --profile proxy up -d
```

**Own proxy**: forward everything to `127.0.0.1:8080`, do not buffer responses of `/mcp` (Server-Sent
Events), pass `X-Forwarded-For`, and list the proxy addresses in `TRUSTED_PROXIES`. Without
`TRUSTED_PROXIES`, all requests appear to come from the proxy and the per-address sign-in limits would
hit every user at once.

## Health and monitoring

| Check                                               | Purpose                                                                                                              |
| --------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------- |
| `GET /healthz`                                      | Process is alive.                                                                                                    |
| `GET /readyz`                                       | Instance lock held, database schema current, data directory writable. Used by the container health check.            |
| `docker compose exec gopensieve /gopensieve status` | Version, accounts, ideas, stale index entries, quarantined directories, pending deletions, storage, readiness.       |
| Administration page (`/admin`)                      | Accounts, suspicious sign-in activity, pending deletions, disk usage, last backup. It never shows workspace content. |
| Logs (`docker compose logs gopensieve`)             | JSON on stdout. They contain no passwords, tokens or document contents.                                              |

Watch the free disk space: below `MIN_FREE_DISK_BYTES` writes and exports stop (reading continues).

## Backup and restore

### Creating a backup

```bash
docker compose exec gopensieve /gopensieve backup nightly-2026-12-06
```

The backup is one file `volumes/gopensieve/backups/<name>.tar.gz` with:

- the database as a consistent online copy (checked with `PRAGMA integrity_check`),
- all Git repositories with their complete history,
- `keys/secret.key` (encrypts the two-factor secrets; without it every account must set up MFA again),
- the deletion journal (see [Deletion and data protection](#deletion-and-data-protection)),
- a manifest with version, schema and time.

Writes pause while the backup is taken (usually well under a second, longer for large instances), so
the database and the repositories match. Reading continues. Exports, temporary files and older backups
are not part of a backup.

**Copy backups off the machine and encrypt them.** They contain all content and the account data. For
example with [age](https://age-encryption.org):

```bash
age -r age1… -o nightly.tar.gz.age volumes/gopensieve/backups/nightly-2026-12-06.tar.gz
rclone copy nightly.tar.gz.age remote:gopensieve-backups/
rm volumes/gopensieve/backups/nightly-2026-12-06.tar.gz
```

A cron job on the host, e.g. daily at 03:00:

```cron
0 3 * * * cd /srv/gopensieve && docker compose exec -T gopensieve /gopensieve backup "nightly-$(date +\%F)" >> backup.log 2>&1
```

Keep backups only as long as needed: deleted accounts are restored by a backup until it expires (the
deletion journal deletes them again after a restore, see below), and the retention belongs into the
privacy information of the instance.

### Restoring

The server must be stopped; the restore takes the instance lock itself.

```bash
docker compose stop gopensieve
cp nightly-2026-12-06.tar.gz volumes/gopensieve/backups/      # decrypted
docker compose run --rm gopensieve restore nightly-2026-12-06.tar.gz
docker compose start gopensieve
```

The restore

1. checks the archive (only expected paths, manifest, database integrity, schema not newer than the
   binary),
2. moves the current database, repositories and key to `volumes/gopensieve/pre-restore-<time>/`,
3. puts the backup in place,
4. merges the deletion journals, so accounts and workspaces deleted after the backup stay deleted,
5. opens the instance once: migrations, recovery, new search index, due deletions.

Check the instance and delete `pre-restore-<time>/` afterwards. A backup of an older version can be
restored into a newer version (migrations run automatically); the reverse is refused.

**Test restores regularly** on a separate machine or directory: unpack a backup into an empty
`volumes/gopensieve`, start the container with the same `.env`, sign in and open a few ideas.

## Updates

```bash
docker compose exec gopensieve /gopensieve backup before-update
docker compose pull && docker compose up -d
```

Database migrations run at start. A failed start leaves the data unchanged; go back to the previous
image tag in `compose.override.yaml` and restore the backup if needed. Downgrades to an older version
with an older schema are not supported.

### Testing a release candidate

Release candidates (e.g. `1.0.0-rc1`) are published only under their exact tag, never as `1` or
`latest`. Test one on a separate data directory, or after a backup, with a git-ignored
`compose.override.yaml`:

```yaml
services:
  gopensieve:
    image: ghcr.io/jmatthiesen81/gopensieve:1.0.0-rc1
```

```bash
docker compose up -d && docker compose exec gopensieve /gopensieve version
```

Remove the override to return to the major tag.

## Quotas and limits

Default limits are set in `.env` (see [dotenv.md](dotenv.md#limits-and-abuse-protection)). Storage is
measured from the real repository size including the Git history. Show or change the quota of a single
workspace:

```bash
docker compose exec gopensieve /gopensieve quota <workspace id>
docker compose exec gopensieve /gopensieve quota <workspace id> --max-storage-bytes 2147483648 --max-ideas 300
docker compose exec gopensieve /gopensieve quota <workspace id> --max-storage-bytes default
```

The workspace ID is part of every workspace URL (`/w/<id>/`).

## Export and import

Users export from the web interface: an idea as Git bundle (complete history) or as ZIP (current files),
a whole workspace (owners only) as an archive of bundles with a manifest, or their account data with all
ideas they may read. Exports run in the background, are kept for `EXPORT_RETENTION_HOURS` and can only
be downloaded by the requesting user. They contain no tokens, passwords or data of other members.

Bundles are standard Git: `git clone idea.bundle idea` gives a normal repository with Markdown files.

Import (Ideas → Import) accepts GoPensieve bundles and archives, any linear Git bundle, and ZIP files
with Markdown. Every revision is checked; symbolic links, submodules, executable files, `.git` paths
and files above the size limit reject the import, which then leaves nothing behind. On request an
invalid history is imported as a single commit of the newest revision. Imported ideas always get a new
ID; `idea.yaml` records the original ID in `imported_from`.

## Deletion and data protection

### Accounts

Users delete their account under Account → Delete account after entering their password (and a
second-factor code if MFA is active). For every team workspace they own alone they choose a new owner or
delete the workspace with it. The last instance administrator cannot delete the own account.

At the deletion request, at once:

- the account is locked, all browser sessions and MCP authorizations end,
- the user leaves all team workspaces (team content stays),
- the personal workspace and the chosen team workspaces become inaccessible.

After `DELETION_GRACE_DAYS` the deletion job removes for good:

- the repositories of the personal workspace and of the deleted team workspaces, with their history,
- their search index, permissions, invitations and operation records,
- all personal data of the account: email, name, password hash, MFA secret, recovery codes, sessions,
  authorizations, open invitations, exports, failed sign-in records.

What remains is an anonymous record with the account ID, because team ideas and their history refer to
it. The web interface shows "Deleted account" instead of the name. The email address can be registered
again.

### Workspaces

Owners delete a team workspace in its settings (with password and, if active, a second-factor code).
Members lose access at once; the purge follows after the grace period.

### Deletion journal and backups

Every deletion and its completion is written to the database and to the append-only file
`volumes/gopensieve/deletion-journal.jsonl`. A restore keeps the current journal and merges it with the
one in the backup. At the next start every journalled deletion is applied again, so restoring a backup
from before a deletion never reactivates the account or its data. The deletion job is idempotent and
safe to interrupt; administrators see pending deletions on `/admin` and can purge them early.

### Personal data in the Git history of team workspaces

Commits carry the display name of the author at the time of the change and a pseudonymous address
(`<user id>@users.gopensieve.invalid`); real email addresses never enter the history. After an account
deletion, team histories keep the old display name because rewriting them would change the history of
other people's work. If a name or content must be removed from a history (for example on a justified
erasure request), the operator does it deliberately outside the normal tools:

1. Create a backup. Stop the server: `docker compose stop gopensieve`.
2. Rewrite the repository on the host with [git filter-repo](https://github.com/newren/git-filter-repo):
   ```bash
   repo=volumes/gopensieve/workspaces/<workspace id>/repositories/<idea id>.git
   git clone --mirror "$repo" /tmp/rewrite.git
   cd /tmp/rewrite.git
   git filter-repo --name-callback 'return b"Former member" if name == b"Old Name" else name'
   # or remove a file from every revision: git filter-repo --invert-paths --path notes/private.md
   cd - && rm -rf "$repo" && git clone --bare /tmp/rewrite.git "$repo"
   git -C "$repo" symbolic-ref HEAD refs/heads/main
   chown -R "$(id -u):$(id -g)" "$repo"
   ```
3. Start the server and rebuild the index: `docker compose start gopensieve`, then
   `docker compose exec gopensieve /gopensieve reindex`.

Commit IDs change; clients that hold an old `base_commit` receive a revision conflict and read the idea
again. Old backups still contain the original data until they expire. Document the procedure and any
legal retention duties in the privacy information of the instance.

## Public instances

Before opening registration:

- [ ] `APP_BASE_URL` with https, reverse proxy with `TRUSTED_PROXIES`
- [ ] working SMTP with TLS (`SMTP_*`), sender domain with SPF/DKIM
- [ ] `PRIVACY_URL` and `IMPRINT_URL` with retention periods, deletion procedure, contact for abuse reports
- [ ] `MFA_REQUIRED=admins` or `all`
- [ ] `INSTANCE_MAX_USERS`, `INSTANCE_MAX_STORAGE_BYTES` and workspace quotas matching the server
- [ ] rate limits on (defaults), monitoring of `/readyz` and disk space
- [ ] daily encrypted off-site backups and a tested restore
- [ ] a plan for security updates of the image

Unverified accounts have no workspace and no MCP access and are removed after `PENDING_ACCOUNT_DAYS`.
Administrators lock abusive accounts on `/admin`; locked accounts lose all sessions and authorizations
at once. GoPensieve has no built-in CAPTCHA (it would require an external service); limit registration
with `INSTANCE_MAX_USERS` or switch to `invite` if abuse occurs.

## Troubleshooting

| Symptom                                                                        | Cause and remedy                                                                                                               |
| ------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------ |
| Container exits with "data directory is in use by another GoPensieve instance" | Another container uses the same directory. Stop it; after a crash the lock is released automatically.                          |
| Container exits with a configuration error                                     | The message names the variable, e.g. a missing `PRIVACY_URL`.                                                                  |
| Search misses recent changes, ideas list shows a hint                          | Index is catching up; `docker compose exec gopensieve /gopensieve reindex` rebuilds it.                                        |
| `status` reports quarantined directories                                       | Repositories on disk without a registry entry, e.g. copied in by hand. They stay locked; remove or restore them from a backup. |
| Writes fail with `LIMIT_EXCEEDED`                                              | A quota or rate limit is reached; see `quota` and [dotenv.md](dotenv.md#limits-and-abuse-protection).                          |
| Writes fail with `STORAGE_UNAVAILABLE` "out of disk space"                     | Free disk space is below `MIN_FREE_DISK_BYTES`. Free space; old backups in `volumes/gopensieve/backups` are a common cause.    |
| `restore` says the server is running                                           | `docker compose stop gopensieve` first, then `docker compose run --rm gopensieve restore …`.                                   |

---

[Index](index.md) · [Deutsch](../de/operations.md)
