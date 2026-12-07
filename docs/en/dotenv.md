# Templates for `.env` and `.env.local.example`

The complete target state of both files, ready to copy into the real files. It is updated whenever the environment variables change. All variables are explained in the [reference](#reference) below. 🇩🇪 Deutsch: [../de/dotenv.md](../de/dotenv.md)

## `.env`

Shared, non-secret defaults. This file is committed, so never put secrets into it.

```dotenv
# Shared, non-secret defaults for the Docker Compose setup (committed).
# Server-specific values and secrets belong in .env.local (not committed),
# which is loaded after this file and overrides any value set here.
# Template: .env.local.example

# --- Instance ------------------------------------------------------------
# Public URL of this instance (https except for localhost). Used for links in
# mails, OAuth and the MCP endpoint (<APP_BASE_URL>/mcp).
APP_BASE_URL=http://localhost:8080
APP_LISTEN_ADDR=0.0.0.0:8080
# UI language when neither account, cookie nor browser decide: en or de
APP_DEFAULT_LOCALE=en
# debug, info, warn or error
LOG_LEVEL=info

# --- Data ----------------------------------------------------------------
# Everything persistent lives below DATA_DIR (bind mount ./volumes/gopensieve).
DATA_DIR=/data
# Optional, derived from DATA_DIR when empty:
# DB_PATH=/data/database.sqlite
# GIT_STORAGE_PATH=/data/workspaces
# SECRET_KEY_FILE=/data/keys/secret.key

# --- Legal ---------------------------------------------------------------
# REQUIRED: link to the privacy information of this instance. The server does
# not start without it. https only (http only for localhost); placeholders
# such as example.org are rejected.
PRIVACY_URL=
# Legal notice (Impressum); required for REGISTRATION_MODE=public.
IMPRINT_URL=

# --- Reverse proxy -------------------------------------------------------
# Addresses or CIDR ranges of reverse proxies that may set X-Forwarded-For.
# Empty = the connection address is the client address. With the bundled
# Caddy (profile "proxy") use the Docker networks: 172.16.0.0/12
TRUSTED_PROXIES=

# --- Accounts ------------------------------------------------------------
# Self-registration:
# disabled = no self-registration; only administrators invite new users (default)
# invite   = registration only with an invitation, also from team owners and admins
# public   = open registration with email verification (requires SMTP and
#            MFA_REQUIRED=admins or all)
REGISTRATION_MODE=disabled
# Who must use two-factor authentication: none, admins or all
MFA_REQUIRED=admins

# --- Workspaces and quotas -----------------------------------------------
WORKSPACE_CREATION_ENABLED=true
WORKSPACE_DEFAULT_MAX_IDEAS=100
# 512 MiB, including the complete Git history
WORKSPACE_DEFAULT_MAX_STORAGE_BYTES=536870912
# Team workspaces a user may own
USER_MAX_TEAM_WORKSPACES=5

# --- Mail ----------------------------------------------------------------
# Host, sender and credentials go into .env.local.
SMTP_PORT=587
# starttls (port 587), tls (port 465) or none (only for a mail server on localhost)
SMTP_TLS=starttls

# --- Docker Compose ------------------------------------------------------
# UID/GID the container runs as (= owner of ./volumes/gopensieve); see `id -u` / `id -g`.
# Compose substitutes ${...} in compose.yaml only from this file, so change
# the values of this section here (or export them in your shell), not in .env.local.
GOPENSIEVE_UID=1000
GOPENSIEVE_GID=1000
# Published on 127.0.0.1 only; put a TLS reverse proxy in front.
GOPENSIEVE_PORT=8080
# Demo with sample data (profile "demo")
GOPENSIEVE_DEMO_PORT=8081
# Reverse proxy with automatic TLS (profile "proxy":
# docker compose --profile proxy up -d). Host name of the instance:
GOPENSIEVE_DOMAIN=
# Optional contact address for the Let's Encrypt account
ACME_EMAIL=
PROXY_HTTP_PORT=80
PROXY_HTTPS_PORT=443
```

## `.env.local.example`

Template for the local `.env.local`, which is not committed (`cp .env.local.example .env.local`). Values here override `.env`.

```dotenv
# Local, server-specific settings and secrets.
# Copy to .env.local (ignored by git) and fill in. Values here override .env.
#   cp .env.local.example .env.local

# --- Instance ------------------------------------------------------------
# APP_BASE_URL=https://ideas.example.org

# --- Mail ----------------------------------------------------------------
# Required for REGISTRATION_MODE=public and password reset. Without SMTP,
# only administrators can invite new people; their invitation links are shown
# in the web interface to be passed on personally.
# SMTP_HOST=mail.example.org
# SMTP_PORT=587
# SMTP_TLS=starttls
# SMTP_FROM=GoPensieve <noreply@example.org>
# SMTP_USERNAME=gopensieve
# Mounted secret file instead of a plain password:
# SMTP_PASSWORD_FILE=/run/secrets/smtp_password

# --- Local overrides of .env (optional) ----------------------------------
# REGISTRATION_MODE=public
# MFA_REQUIRED=all
# APP_DEFAULT_LOCALE=de
# LOG_LEVEL=debug
```

## Reference

The configuration is checked at startup; invalid values or contradicting combinations stop the server with an error message.

### Instance and data

| Variable             | Default                      | Meaning                                                                                                                                                                                  |
| -------------------- | ---------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `APP_BASE_URL`       | `http://localhost:8080`      | Public URL. Must be `https`; plain `http` is only allowed for `localhost`, `127.0.0.1` and `::1`. Basis of all links in mails, of OAuth and of the MCP endpoint `/mcp`.                  |
| `APP_LISTEN_ADDR`    | `0.0.0.0:8080`               | Listen address inside the container.                                                                                                                                                     |
| `APP_DEFAULT_LOCALE` | `en`                         | Interface language if neither account setting, language cookie nor browser decide. `en` or `de`.                                                                                         |
| `LOG_LEVEL`          | `info`                       | `debug`, `info`, `warn` or `error`. Logs are JSON on stdout.                                                                                                                             |
| `DATA_DIR`           | `/data`                      | Data directory. Only one instance may use it (instance lock).                                                                                                                            |
| `DB_PATH`            | `<DATA_DIR>/database.sqlite` | SQLite database.                                                                                                                                                                         |
| `GIT_STORAGE_PATH`   | `<DATA_DIR>/workspaces`      | Git repositories of all ideas.                                                                                                                                                           |
| `SECRET_KEY_FILE`    | `<DATA_DIR>/keys/secret.key` | Key that encrypts the TOTP secrets. Created on first start with mode 0600. Back it up together with the database; without it, every account must set up two-factor authentication again. |

### Legal links

The links appear in the footer of every page, on the sign-in, registration and consent pages; the privacy link is also attached to the confirmation checkbox of the registration.

| Variable      | Default | Meaning                                                                                                                                                                                                          |
| ------------- | ------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `PRIVACY_URL` | –       | **Required.** Privacy information of this instance. Without it, the server and the admin CLI refuse to start. Absolute `https` URL (`http` only for localhost); placeholders such as `example.org` are rejected. |
| `IMPRINT_URL` | –       | Legal notice. Required for `REGISTRATION_MODE=public`, otherwise optional. Same rules as `PRIVACY_URL`.                                                                                                          |

### Reverse proxy

| Variable          | Default | Meaning                                                                                                                                                                                                                                                                                                                                                                            |
| ----------------- | ------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `TRUSTED_PROXIES` | –       | Comma-separated addresses or CIDR ranges of reverse proxies. Only requests from these addresses may set `X-Forwarded-For`; the client is the rightmost address that is not a trusted proxy. Without this setting, every request behind a proxy would carry the proxy's address and the per-IP sign-in limits would hit all users at once. With the bundled Caddy: `172.16.0.0/12`. |

### Accounts and security

Failed sign-ins and second-factor attempts are limited in three stages: 30 failures per IP address in 15 minutes block that address (in memory); 10 failures for one account from one address in 15 minutes block only this combination (stored, survives restarts), so nobody can lock the real user out; from 20 failures for one account from any addresses, further attempts are slowed down (1 s, 2 s, 4 s … up to one minute) and the account is listed for administrators.

| Variable            | Default    | Meaning                                                                                                                                                                                                                                                                                                                                                                                             |
| ------------------- | ---------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `REGISTRATION_MODE` | `disabled` | Self-registration. `disabled`: no self-registration; only instance admins invite new people, team owners and admins can add existing accounts only. `invite`: registration only via an invitation (from admins or from team owners and admins), bound to the invited address. `public`: open registration with mandatory email verification; requires SMTP and `MFA_REQUIRED` of at least `admins`. |
| `MFA_REQUIRED`      | `admins`   | `none`, `admins` (instance administrators) or `all`. Affected accounts must set up TOTP before they can do anything else, including authorizing an MCP client.                                                                                                                                                                                                                                      |

### Workspaces and quotas

| Variable                              | Default     | Meaning                                                                |
| ------------------------------------- | ----------- | ---------------------------------------------------------------------- |
| `WORKSPACE_CREATION_ENABLED`          | `true`      | Whether users may create team workspaces.                              |
| `WORKSPACE_DEFAULT_MAX_IDEAS`         | `100`       | Ideas per workspace. Reading stays possible when the limit is reached. |
| `WORKSPACE_DEFAULT_MAX_STORAGE_BYTES` | `536870912` | Storage per workspace in bytes (512 MiB), including the Git history.   |
| `USER_MAX_TEAM_WORKSPACES`            | `5`         | Team workspaces a user may own; `0` = unlimited.                       |

### Limits and abuse protection

Every write reserves a conservative storage budget before it starts and is measured again afterwards, so parallel writes cannot exceed a quota together. When a limit is reached, the write fails with `LIMIT_EXCEEDED`; reading, exporting and deleting files stay possible. Per-workspace overrides: `gopensieve quota <workspace id> --max-ideas N --max-storage-bytes N` (`default` resets).

| Variable                         | Default     | Meaning                                                                                                         |
| -------------------------------- | ----------- | --------------------------------------------------------------------------------------------------------------- |
| `MAX_FILE_BYTES`                 | `1048576`   | Size of one file (1 MiB), also for every revision of an import.                                                 |
| `MAX_CHANGESET_BYTES`            | `5242880`   | Size of all contents of one changeset (5 MiB).                                                                  |
| `MAX_CHANGESET_FILES`            | `100`       | Files per changeset.                                                                                            |
| `IDEA_MAX_FILES`                 | `1000`      | Files in one idea.                                                                                              |
| `INSTANCE_MAX_STORAGE_BYTES`     | `0`         | Storage of all repositories together; `0` = only the disk limits it.                                            |
| `INSTANCE_MAX_USERS`             | `0`         | Accounts on the instance (pending and active); `0` = unlimited. Recommended for `REGISTRATION_MODE=public`.     |
| `MIN_FREE_DISK_BYTES`            | `536870912` | Writes and exports stop when less disk space (512 MiB) is free.                                                 |
| `RATE_LIMIT_REQUESTS_PER_MINUTE` | `300`       | MCP requests per user and minute; above it HTTP 429 with `Retry-After`. `0` = off (not allowed in public mode). |
| `RATE_LIMIT_WRITES_PER_MINUTE`   | `60`        | Writes per user and minute. `0` = off (not allowed in public mode).                                             |
| `MAX_PARALLEL_WRITES`            | `8`         | Git writes running at the same time; further writes wait.                                                       |
| `PENDING_ACCOUNT_DAYS`           | `7`         | Unverified accounts are removed after this many days.                                                           |

### Export, import and deletion

| Variable                   | Default      | Meaning                                                                                                                |
| -------------------------- | ------------ | ---------------------------------------------------------------------------------------------------------------------- |
| `IMPORT_MAX_BYTES`         | `52428800`   | Size of an uploaded file (50 MiB) and of every bundle in an archive.                                                   |
| `EXPORT_MAX_BYTES`         | `1073741824` | Size of one export file (1 GiB).                                                                                       |
| `EXPORT_MAX_JOBS_PER_USER` | `3`          | Exports of one user that may wait or run at the same time.                                                             |
| `EXPORT_RETENTION_HOURS`   | `24`         | Exports are deleted after this time.                                                                                   |
| `DELETION_GRACE_DAYS`      | `7`          | Time between deleting an account or workspace and the physical purge. Access ends at once; `0` purges within a minute. |

### Mail

| Variable             | Default    | Meaning                                                                                                                                                                                    |
| -------------------- | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `SMTP_HOST`          | –          | Mail server. Empty = no mail delivery.                                                                                                                                                     |
| `SMTP_PORT`          | `587`      | Port of the mail server.                                                                                                                                                                   |
| `SMTP_TLS`           | `starttls` | `starttls`, `tls` (implicit TLS, usually port 465) or `none`. `none` is only allowed for a mail server on localhost. With `starttls`, sending fails if the server does not offer STARTTLS. |
| `SMTP_FROM`          | –          | Sender, e.g. `GoPensieve <noreply@example.org>`.                                                                                                                                           |
| `SMTP_USERNAME`      | –          | User name for SMTP authentication (optional).                                                                                                                                              |
| `SMTP_PASSWORD_FILE` | –          | File containing the SMTP password, e.g. a Docker secret. The password is never logged.                                                                                                     |

### Docker Compose

These values are substituted into `compose.yaml` by Docker Compose and must therefore be set in `.env` or in the shell, not in `.env.local`.

| Variable                              | Default     | Meaning                                                                |
| ------------------------------------- | ----------- | ---------------------------------------------------------------------- |
| `GOPENSIEVE_UID`, `GOPENSIEVE_GID`    | `1000`      | User and group the container runs as; owner of `./volumes/gopensieve`. |
| `GOPENSIEVE_PORT`                     | `8080`      | Port on `127.0.0.1` of the host.                                       |
| `GOPENSIEVE_DEMO_PORT`                | `8081`      | Port of the demo (profile `demo`).                                     |
| `GOPENSIEVE_DOMAIN`                   | –           | Host name for the Caddy reverse proxy (profile `proxy`).               |
| `ACME_EMAIL`                          | –           | Optional contact address for Let's Encrypt.                            |
| `PROXY_HTTP_PORT`, `PROXY_HTTPS_PORT` | `80`, `443` | Ports of the reverse proxy.                                            |

`GIT_REMOTE_ENABLED` is reserved for the optional remote synchronization ([roadmap.md](roadmap.md#after-release-10)) and must not be set to `true` in this version.

---

[Index](index.md) · [Deutsch](../de/dotenv.md)
