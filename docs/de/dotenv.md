# Vorlagen für `.env` und `.env.local.example`

Vollständiger Soll-Stand der beiden Dateien, zum Übernehmen in die echten Dateien. Er wird bei jeder Änderung an den Umgebungsvariablen aktualisiert. Die Kommentare in den Dateien sind wie im Repository auf Englisch, damit beide Sprachfassungen denselben Dateiinhalt zeigen. Die Bedeutung aller Variablen steht in der [Referenz](#referenz) unten. 🇬🇧 English: [../en/dotenv.md](../en/dotenv.md)

## `.env`

Gemeinsame, nicht geheime Standardwerte. Diese Datei wird committet, also niemals Geheimnisse eintragen.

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

Vorlage für die lokale `.env.local`, die nicht committet wird (`cp .env.local.example .env.local`). Werte daraus überschreiben `.env`.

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

## Referenz

Die Konfiguration wird beim Start geprüft. Ungültige Werte oder widersprüchliche Kombinationen beenden den Server mit einer Fehlermeldung.

### Instanz und Daten

| Variable             | Standard                     | Bedeutung                                                                                                                                                                                                              |
| -------------------- | ---------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `APP_BASE_URL`       | `http://localhost:8080`      | Öffentliche URL. Muss `https` sein; reines `http` ist nur für `localhost`, `127.0.0.1` und `::1` erlaubt. Grundlage aller Links in E-Mails, von OAuth und des MCP-Endpunkts `/mcp`.                                    |
| `APP_LISTEN_ADDR`    | `0.0.0.0:8080`               | Adresse, auf der der Server im Container lauscht.                                                                                                                                                                      |
| `APP_DEFAULT_LOCALE` | `en`                         | Sprache der Oberfläche, wenn weder Konto-Einstellung, Sprach-Cookie noch Browser entscheiden. `en` oder `de`.                                                                                                          |
| `LOG_LEVEL`          | `info`                       | `debug`, `info`, `warn` oder `error`. Logs erscheinen als JSON auf stdout.                                                                                                                                             |
| `DATA_DIR`           | `/data`                      | Datenverzeichnis. Nur eine Instanz darf es nutzen (Instanzsperre).                                                                                                                                                     |
| `DB_PATH`            | `<DATA_DIR>/database.sqlite` | SQLite-Datenbank.                                                                                                                                                                                                      |
| `GIT_STORAGE_PATH`   | `<DATA_DIR>/workspaces`      | Git-Repositories aller Ideen.                                                                                                                                                                                          |
| `SECRET_KEY_FILE`    | `<DATA_DIR>/keys/secret.key` | Schlüssel, der die TOTP-Geheimnisse verschlüsselt. Wird beim ersten Start mit Rechten 0600 angelegt. Gehört zusammen mit der Datenbank ins Backup; ohne ihn muss jedes Konto die Zwei-Faktor-Anmeldung neu einrichten. |

### Rechtliche Links

Die Links erscheinen im Footer jeder Seite sowie auf Anmelde-, Registrierungs- und Zustimmungsseite; der Datenschutz-Link hängt außerdem an der Bestätigungs-Checkbox der Registrierung.

| Variable      | Standard | Bedeutung                                                                                                                                                                                            |
| ------------- | -------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `PRIVACY_URL` | –        | **Pflicht.** Datenschutzinformationen dieser Instanz. Ohne sie starten weder Server noch Admin-CLI. Absolute `https`-URL (`http` nur für localhost); Platzhalter wie `example.org` werden abgelehnt. |
| `IMPRINT_URL` | –        | Impressum. Pflicht bei `REGISTRATION_MODE=public`, sonst optional. Gleiche Regeln wie `PRIVACY_URL`.                                                                                                 |

### Reverse Proxy

| Variable          | Standard | Bedeutung                                                                                                                                                                                                                                                                                                                                                                                                                         |
| ----------------- | -------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `TRUSTED_PROXIES` | –        | Kommagetrennte Adressen oder CIDR-Bereiche von Reverse Proxies. Nur Anfragen von diesen Adressen dürfen `X-Forwarded-For` setzen; Client ist die am weitesten rechts stehende Adresse, die kein vertrauenswürdiger Proxy ist. Ohne diese Einstellung trüge hinter einem Proxy jede Anfrage die Adresse des Proxys, und die Anmeldelimits pro IP träfen alle Benutzer gleichzeitig. Mit dem mitgelieferten Caddy: `172.16.0.0/12`. |

### Konten und Sicherheit

Fehlgeschlagene Anmeldungen und Codes für den zweiten Faktor werden in drei Stufen begrenzt: 30 Fehlversuche pro IP-Adresse in 15 Minuten sperren diese Adresse (im Arbeitsspeicher); 10 Fehlversuche für ein Konto von einer Adresse in 15 Minuten sperren nur diese Kombination (gespeichert, übersteht Neustarts), sodass niemand den echten Benutzer aussperren kann; ab 20 Fehlversuchen für ein Konto von beliebigen Adressen werden weitere Versuche verlangsamt (1 s, 2 s, 4 s … bis eine Minute) und das Konto wird in der Administration angezeigt.

| Variable            | Standard   | Bedeutung                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| ------------------- | ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `REGISTRATION_MODE` | `disabled` | Selbstregistrierung. `disabled`: keine Selbstregistrierung; nur Instanz-Admins laden neue Personen ein, Team-Owner und -Admins können nur bestehende Konten hinzufügen. `invite`: Registrierung nur über eine Einladung (der Administration oder von Team-Ownern und -Admins), gebunden an die eingeladene Adresse. `public`: offene Registrierung mit Pflicht zur E-Mail-Bestätigung; verlangt SMTP und `MFA_REQUIRED` mindestens `admins`. |
| `MFA_REQUIRED`      | `admins`   | `none`, `admins` (Instanz-Administratoren) oder `all`. Betroffene Konten müssen TOTP einrichten, bevor sie irgendetwas anderes tun können, auch bevor sie einen MCP-Client autorisieren.                                                                                                                                                                                                                                                     |

### Workspaces und Kontingente

| Variable                              | Standard    | Bedeutung                                                                   |
| ------------------------------------- | ----------- | --------------------------------------------------------------------------- |
| `WORKSPACE_CREATION_ENABLED`          | `true`      | Ob Benutzer Team-Workspaces anlegen dürfen.                                 |
| `WORKSPACE_DEFAULT_MAX_IDEAS`         | `100`       | Ideen pro Workspace. Ist das Limit erreicht, bleibt Lesen möglich.          |
| `WORKSPACE_DEFAULT_MAX_STORAGE_BYTES` | `536870912` | Speicher pro Workspace in Bytes (512 MiB), einschließlich der Git-Historie. |
| `USER_MAX_TEAM_WORKSPACES`            | `5`         | Team-Workspaces, deren Owner ein Benutzer sein darf; `0` = unbegrenzt.      |

### Limits und Missbrauchsschutz

Jeder Schreibvorgang reserviert vor dem Start ein konservatives Speicherbudget und wird danach neu gemessen; parallele Schreibvorgänge können eine Quote also nicht gemeinsam überschreiten. Ist ein Limit erreicht, scheitert der Schreibvorgang mit `LIMIT_EXCEEDED`; Lesen, Exportieren und das Löschen von Dateien bleiben möglich. Abweichende Werte pro Workspace: `gopensieve quota <workspace-id> --max-ideas N --max-storage-bytes N` (`default` setzt zurück).

| Variable                         | Standard    | Bedeutung                                                                                                            |
| -------------------------------- | ----------- | -------------------------------------------------------------------------------------------------------------------- |
| `MAX_FILE_BYTES`                 | `1048576`   | Größe einer Datei (1 MiB), auch in jeder Revision eines Imports.                                                     |
| `MAX_CHANGESET_BYTES`            | `5242880`   | Größe aller Inhalte eines Changesets (5 MiB).                                                                        |
| `MAX_CHANGESET_FILES`            | `100`       | Dateien pro Changeset.                                                                                               |
| `IDEA_MAX_FILES`                 | `1000`      | Dateien in einer Idee.                                                                                               |
| `INSTANCE_MAX_STORAGE_BYTES`     | `0`         | Speicher aller Repositories zusammen; `0` = nur die Festplatte begrenzt.                                             |
| `INSTANCE_MAX_USERS`             | `0`         | Konten der Instanz (unbestätigt und aktiv); `0` = unbegrenzt. Für `REGISTRATION_MODE=public` empfohlen.              |
| `MIN_FREE_DISK_BYTES`            | `536870912` | Schreibvorgänge und Exporte stoppen, wenn weniger Speicherplatz (512 MiB) frei ist.                                  |
| `RATE_LIMIT_REQUESTS_PER_MINUTE` | `300`       | MCP-Anfragen pro Benutzer und Minute; darüber HTTP 429 mit `Retry-After`. `0` = aus (im Public-Modus nicht erlaubt). |
| `RATE_LIMIT_WRITES_PER_MINUTE`   | `60`        | Schreibvorgänge pro Benutzer und Minute. `0` = aus (im Public-Modus nicht erlaubt).                                  |
| `MAX_PARALLEL_WRITES`            | `8`         | Gleichzeitig laufende Git-Schreibvorgänge; weitere warten.                                                           |
| `PENDING_ACCOUNT_DAYS`           | `7`         | Unbestätigte Konten werden nach so vielen Tagen entfernt.                                                            |

### Export, Import und Löschung

| Variable                   | Standard     | Bedeutung                                                                                                                                            |
| -------------------------- | ------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| `IMPORT_MAX_BYTES`         | `52428800`   | Größe einer hochgeladenen Datei (50 MiB) und jedes Bundles in einem Archiv.                                                                          |
| `EXPORT_MAX_BYTES`         | `1073741824` | Größe einer Exportdatei (1 GiB).                                                                                                                     |
| `EXPORT_MAX_JOBS_PER_USER` | `3`          | Exporte eines Benutzers, die gleichzeitig warten oder laufen dürfen.                                                                                 |
| `EXPORT_RETENTION_HOURS`   | `24`         | Exporte werden nach dieser Zeit gelöscht.                                                                                                            |
| `DELETION_GRACE_DAYS`      | `7`          | Zeit zwischen dem Löschen eines Kontos oder Workspace und der endgültigen Entfernung. Der Zugriff endet sofort; `0` entfernt innerhalb einer Minute. |

### Mail

| Variable             | Standard   | Bedeutung                                                                                                                                                                                                   |
| -------------------- | ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SMTP_HOST`          | –          | Mailserver. Leer = kein Mailversand.                                                                                                                                                                        |
| `SMTP_PORT`          | `587`      | Port des Mailservers.                                                                                                                                                                                       |
| `SMTP_TLS`           | `starttls` | `starttls`, `tls` (implizites TLS, meist Port 465) oder `none`. `none` ist nur für einen Mailserver auf localhost erlaubt. Bei `starttls` schlägt der Versand fehl, wenn der Server kein STARTTLS anbietet. |
| `SMTP_FROM`          | –          | Absender, z. B. `GoPensieve <noreply@example.org>`.                                                                                                                                                         |
| `SMTP_USERNAME`      | –          | Benutzername für die SMTP-Anmeldung (optional).                                                                                                                                                             |
| `SMTP_PASSWORD_FILE` | –          | Datei mit dem SMTP-Passwort, z. B. ein Docker-Secret. Das Passwort wird nie geloggt.                                                                                                                        |

### Docker Compose

Diese Werte setzt Docker Compose in `compose.yaml` ein. Sie müssen deshalb in `.env` oder in der Shell stehen, nicht in `.env.local`.

| Variable                              | Standard    | Bedeutung                                                                                    |
| ------------------------------------- | ----------- | -------------------------------------------------------------------------------------------- |
| `GOPENSIEVE_UID`, `GOPENSIEVE_GID`    | `1000`      | Benutzer und Gruppe, unter denen der Container läuft; Eigentümer von `./volumes/gopensieve`. |
| `GOPENSIEVE_PORT`                     | `8080`      | Port auf `127.0.0.1` des Hosts.                                                              |
| `GOPENSIEVE_DEMO_PORT`                | `8081`      | Port der Demo (Profil `demo`).                                                               |
| `GOPENSIEVE_DOMAIN`                   | –           | Hostname für den Caddy-Reverse-Proxy (Profil `proxy`).                                       |
| `ACME_EMAIL`                          | –           | Optionale Kontaktadresse für Let's Encrypt.                                                  |
| `PROXY_HTTP_PORT`, `PROXY_HTTPS_PORT` | `80`, `443` | Ports des Reverse Proxy.                                                                     |

`GIT_REMOTE_ENABLED` ist für die optionale Remote-Synchronisierung reserviert ([roadmap.md](roadmap.md#nach-release-10)) und darf in dieser Version nicht auf `true` stehen.

---

[Index](index.md) · [English](../en/dotenv.md)
