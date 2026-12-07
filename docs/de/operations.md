# Betrieb

🇬🇧 [English version](../en/operations.md)

Diese Anleitung beschreibt Installation, Betrieb, Backup und Wartung einer GoPensieve-Instanz. Alle
Einstellungen mit ihren Standardwerten stehen in [dotenv.md](dotenv.md).

GoPensieve ist ein Container mit einem Datenverzeichnis. Zur Laufzeit braucht es keine externen Dienste;
Mail (SMTP) ist nur für die öffentliche Registrierung und das Zurücksetzen von Passwörtern nötig.

## Betriebsprofile

Dasselbe Image deckt drei Profile ab; nur die Konfiguration unterscheidet sich.

| Profil   | Einstellungen                                                                                                                                                                                 |
| -------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Personal | `REGISTRATION_MODE=disabled` (Standard), ein Konto (die Administration).                                                                                                                      |
| Team     | `REGISTRATION_MODE=disabled` (die Administration lädt alle ein) oder `invite` (auch Team-Owner und -Admins laden neue Personen ein), SMTP empfohlen.                                          |
| Public   | `REGISTRATION_MODE=public`, SMTP, `IMPRINT_URL`, `MFA_REQUIRED=admins` oder `all`, `INSTANCE_MAX_USERS`, Rate-Limits aktiv (Standard). Siehe [Öffentliche Instanzen](#öffentliche-instanzen). |

Eine öffentlich erreichbare Instanz macht nie Dokumente öffentlich: Jede Seite und jeder MCP-Aufruf
braucht ein Konto mit Zugriff auf den Workspace.

## Installation

```bash
git clone <repository> gopensieve && cd gopensieve     # oder compose.yaml, .env und .env.local.example kopieren
cp .env.local.example .env.local                         # serverspezifische Werte und Secrets
mkdir -p volumes/gopensieve
docker compose up -d
```

Setze mindestens `APP_BASE_URL` und `PRIVACY_URL` (ohne Datenschutz-Link startet der Container nicht).
Der Container läuft als `GOPENSIEVE_UID:GOPENSIEVE_GID` (Standard 1000:1000); das Verzeichnis
`volumes/gopensieve` muss diesem Benutzer gehören.

Erste Administratorin bzw. ersten Administrator anlegen (das Passwort wird abgefragt):

```bash
docker compose exec gopensieve /gopensieve admin create --email du@example.org --name "Dein Name"
```

Anmeldung unter `APP_BASE_URL/login`. Mit `MFA_REQUIRED=admins` (Standard) richtet die Administration
bei der ersten Anmeldung die Zwei-Faktor-Anmeldung ein.

### MCP-Clients verbinden

Der MCP-Endpunkt ist `APP_BASE_URL/mcp` (Streamable HTTP mit OAuth 2.1). Clients registrieren sich
selbst (Dynamic Client Registration oder Client ID Metadata Documents); der Benutzer bestätigt den
Zugriff im Browser und wählt Workspaces und Berechtigungen.

| Client         | Einrichtung                                                                                                                              |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| Claude Code    | `claude mcp add --transport http gopensieve https://ideas.example.org/mcp`, danach `claude mcp login gopensieve`                         |
| claude.ai      | Einstellungen → Konnektoren → eigenen Konnektor mit der MCP-URL hinzufügen; die Instanz muss per https aus dem Internet erreichbar sein. |
| MCP Inspector  | Transport „Streamable HTTP“, URL `https://ideas.example.org/mcp`, Anmeldung per OAuth.                                                   |
| Andere Clients | Jeder Client mit MCP Streamable HTTP, OAuth 2.1 und PKCE.                                                                                |

Benutzer sehen und widerrufen ihre Autorisierungen unter Konto → Autorisierte MCP-Clients.

## TLS und Reverse Proxy

Der Container veröffentlicht Port 8080 nur auf `127.0.0.1`. Für Zugriffe von anderen Rechnern gehört ein
TLS-Reverse-Proxy davor.

**Mitgelieferter Caddy** (automatische Let's-Encrypt-Zertifikate): `GOPENSIEVE_DOMAIN` (optional
`ACME_EMAIL`) in `.env` setzen, `TRUSTED_PROXIES=172.16.0.0/12` setzen und starten:

```bash
docker compose --profile proxy up -d
```

**Eigener Proxy**: alles an `127.0.0.1:8080` weiterleiten, Antworten von `/mcp` nicht puffern
(Server-Sent Events), `X-Forwarded-For` weitergeben und die Proxy-Adressen in `TRUSTED_PROXIES`
eintragen. Ohne `TRUSTED_PROXIES` scheinen alle Anfragen vom Proxy zu kommen, und die Anmeldelimits pro
Adresse träfen alle Benutzer gleichzeitig.

## Zustand und Überwachung

| Prüfung                                             | Zweck                                                                                                                               |
| --------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| `GET /healthz`                                      | Prozess läuft.                                                                                                                      |
| `GET /readyz`                                       | Instanzsperre gehalten, Datenbankschema aktuell, Datenverzeichnis beschreibbar. Wird vom Container-Healthcheck genutzt.             |
| `docker compose exec gopensieve /gopensieve status` | Version, Konten, Ideen, veraltete Indexeinträge, Quarantäne, ausstehende Löschungen, Speicher, Bereitschaft.                        |
| Administrationsseite (`/admin`)                     | Konten, auffällige Anmeldeversuche, ausstehende Löschungen, Speicherbelegung, letztes Backup. Sie zeigt nie Inhalte von Workspaces. |
| Logs (`docker compose logs gopensieve`)             | JSON auf stdout, ohne Passwörter, Tokens oder Dokumentinhalte.                                                                      |

Behalte den freien Speicherplatz im Blick: Unter `MIN_FREE_DISK_BYTES` stoppen Schreibvorgänge und
Exporte (Lesen geht weiter).

## Backup und Wiederherstellung

### Backup erstellen

```bash
docker compose exec gopensieve /gopensieve backup nightly-2026-12-06
```

Das Backup ist eine Datei `volumes/gopensieve/backups/<name>.tar.gz` mit

- der Datenbank als konsistenter Online-Kopie (geprüft mit `PRAGMA integrity_check`),
- allen Git-Repositories mit vollständiger Historie,
- `keys/secret.key` (verschlüsselt die Zwei-Faktor-Geheimnisse; ohne ihn müssen alle Konten MFA neu
  einrichten),
- dem Löschjournal (siehe [Löschung und Datenschutz](#löschung-und-datenschutz)),
- einem Manifest mit Version, Schema und Zeitpunkt.

Während des Backups pausieren Schreibvorgänge (meist deutlich unter einer Sekunde, bei großen Instanzen
länger), damit Datenbank und Repositories zusammenpassen. Lesen geht weiter. Exporte, temporäre Dateien
und ältere Backups gehören nicht dazu.

**Kopiere Backups auf ein anderes System und verschlüssele sie.** Sie enthalten alle Inhalte und
Kontodaten. Zum Beispiel mit [age](https://age-encryption.org):

```bash
age -r age1… -o nightly.tar.gz.age volumes/gopensieve/backups/nightly-2026-12-06.tar.gz
rclone copy nightly.tar.gz.age remote:gopensieve-backups/
rm volumes/gopensieve/backups/nightly-2026-12-06.tar.gz
```

Ein Cronjob auf dem Host, z. B. täglich um 03:00:

```cron
0 3 * * * cd /srv/gopensieve && docker compose exec -T gopensieve /gopensieve backup "nightly-$(date +\%F)" >> backup.log 2>&1
```

Bewahre Backups nur so lange auf wie nötig: Gelöschte Konten stecken in einem Backup, bis es abläuft (das
Löschjournal löscht sie nach einer Wiederherstellung erneut, siehe unten), und die Aufbewahrungsdauer
gehört in die Datenschutzinformationen der Instanz.

### Wiederherstellen

Der Server muss gestoppt sein; die Wiederherstellung nimmt die Instanzsperre selbst.

```bash
docker compose stop gopensieve
cp nightly-2026-12-06.tar.gz volumes/gopensieve/backups/      # entschlüsselt
docker compose run --rm gopensieve restore nightly-2026-12-06.tar.gz
docker compose start gopensieve
```

Die Wiederherstellung

1. prüft das Archiv (nur erwartete Pfade, Manifest, Integrität der Datenbank, Schema nicht neuer als das
   Binary),
2. verschiebt die aktuelle Datenbank, die Repositories und den Schlüssel nach
   `volumes/gopensieve/pre-restore-<zeit>/`,
3. setzt das Backup an ihre Stelle,
4. führt die Löschjournale zusammen, damit nach dem Backup gelöschte Konten und Workspaces gelöscht
   bleiben,
5. öffnet die Instanz einmal: Migrationen, Recovery, neuer Suchindex, fällige Löschungen.

Prüfe danach die Instanz und lösche `pre-restore-<zeit>/`. Ein Backup einer älteren Version lässt sich in
eine neuere einspielen (Migrationen laufen automatisch); umgekehrt wird es abgelehnt.

**Teste die Wiederherstellung regelmäßig** auf einem eigenen Rechner oder Verzeichnis: Backup in ein
leeres `volumes/gopensieve` einspielen, den Container mit derselben `.env` starten, anmelden und einige
Ideen öffnen.

## Updates

```bash
docker compose exec gopensieve /gopensieve backup before-update
docker compose pull && docker compose up -d
```

Datenbankmigrationen laufen beim Start. Ein fehlgeschlagener Start lässt die Daten unverändert; nimm in
`compose.override.yaml` den vorherigen Image-Tag und spiele bei Bedarf das Backup ein. Ein Downgrade auf
eine ältere Version mit älterem Schema wird nicht unterstützt.

### Release Candidate testen

Release Candidates (z. B. `1.0.0-rc1`) erscheinen nur unter ihrem genauen Tag, nie als `1` oder
`latest`. Teste einen auf einem eigenen Datenverzeichnis oder nach einem Backup, mit einer von Git
ignorierten `compose.override.yaml`:

```yaml
services:
  gopensieve:
    image: ghcr.io/jmatthiesen81/gopensieve:1.0.0-rc1
```

```bash
docker compose up -d && docker compose exec gopensieve /gopensieve version
```

Ohne die Override-Datei gilt wieder der Major-Tag.

## Kontingente und Limits

Die Standardgrenzen stehen in `.env` (siehe [dotenv.md](dotenv.md#limits-und-missbrauchsschutz)). Der
Speicher wird an der echten Größe der Repositories einschließlich Git-Historie gemessen. Kontingent
eines einzelnen Workspace anzeigen oder ändern:

```bash
docker compose exec gopensieve /gopensieve quota <workspace-id>
docker compose exec gopensieve /gopensieve quota <workspace-id> --max-storage-bytes 2147483648 --max-ideas 300
docker compose exec gopensieve /gopensieve quota <workspace-id> --max-storage-bytes default
```

Die Workspace-ID steht in jeder Workspace-URL (`/w/<id>/`).

## Export und Import

Benutzer exportieren über die Weboberfläche: eine Idee als Git-Bundle (vollständige Historie) oder als
ZIP (aktuelle Dateien), einen ganzen Workspace (nur Owner) als Archiv aus Bundles mit Manifest oder die
eigenen Kontodaten mit allen Ideen, die sie lesen dürfen. Exporte laufen im Hintergrund, bleiben
`EXPORT_RETENTION_HOURS` erhalten und lassen sich nur vom anfordernden Benutzer herunterladen. Sie
enthalten keine Tokens, Passwörter oder Daten anderer Mitglieder.

Bundles sind normales Git: `git clone idee.bundle idee` ergibt ein gewöhnliches Repository mit
Markdown-Dateien.

Der Import (Ideen → Importieren) nimmt GoPensieve-Bundles und -Archive, jedes lineare Git-Bundle und
ZIP-Dateien mit Markdown an. Jede Revision wird geprüft; symbolische Links, Submodule, ausführbare
Dateien, `.git`-Pfade und Dateien über der Größengrenze lehnen den Import ab, der dann nichts
hinterlässt. Auf Wunsch wird eine ungültige Historie als ein Commit des neuesten Stands importiert.
Importierte Ideen erhalten immer eine neue ID; `idea.yaml` vermerkt die ursprüngliche ID in
`imported_from`.

## Löschung und Datenschutz

### Konten

Benutzer löschen ihr Konto unter Konto → Konto löschen nach Eingabe des Passworts (und eines
Zwei-Faktor-Codes, falls MFA aktiv ist). Für jeden Team-Workspace, der nur ihnen gehört, wählen sie eine
neue Ownerin bzw. einen neuen Owner oder löschen den Workspace mit. Die letzte Instanz-Administration
kann das eigene Konto nicht löschen.

Mit dem Löschauftrag sofort:

- wird das Konto gesperrt; alle Browser-Sitzungen und MCP-Autorisierungen enden,
- verlässt der Benutzer alle Team-Workspaces (Team-Inhalte bleiben),
- werden der persönliche Workspace und die gewählten Team-Workspaces unzugänglich.

Nach `DELETION_GRACE_DAYS` entfernt der Löschjob endgültig

- die Repositories des persönlichen Workspace und der gelöschten Team-Workspaces samt Historie,
- deren Suchindex, Berechtigungen, Einladungen und Operationsdaten,
- alle personenbezogenen Daten des Kontos: E-Mail, Name, Passwort-Hash, MFA-Geheimnis,
  Wiederherstellungscodes, Sitzungen, Autorisierungen, offene Einladungen, Exporte, Fehlversuche.

Übrig bleibt ein anonymer Datensatz mit der Konto-ID, weil Team-Ideen und ihre Historie darauf
verweisen. Die Weboberfläche zeigt „Gelöschtes Konto“ statt des Namens. Die E-Mail-Adresse kann neu
registriert werden.

### Workspaces

Owner löschen einen Team-Workspace in dessen Einstellungen (mit Passwort und gegebenenfalls
Zwei-Faktor-Code). Mitglieder verlieren sofort den Zugriff; die endgültige Löschung folgt nach der Frist.

### Löschjournal und Backups

Jede Löschung und ihr Abschluss werden in der Datenbank und in der nur anhängenden Datei
`volumes/gopensieve/deletion-journal.jsonl` vermerkt. Eine Wiederherstellung behält das aktuelle Journal
und führt es mit dem aus dem Backup zusammen. Beim nächsten Start wird jede vermerkte Löschung erneut
angewendet; ein Backup aus der Zeit vor einer Löschung reaktiviert also weder das Konto noch seine Daten.
Der Löschjob ist idempotent und darf jederzeit unterbrochen werden; die Administration sieht ausstehende
Löschungen unter `/admin` und kann sie vorziehen.

### Personenbezogene Daten in der Git-Historie von Team-Workspaces

Commits tragen den Anzeigenamen der Autorin bzw. des Autors zum Zeitpunkt der Änderung und eine
pseudonyme Adresse (`<benutzer-id>@users.gopensieve.invalid`); echte E-Mail-Adressen gelangen nie in die
Historie. Nach einer Kontolöschung behalten Team-Historien den alten Anzeigenamen, weil ein Umschreiben die
Historie der Arbeit anderer verändern würde. Muss ein Name oder Inhalt aus einer Historie entfernt werden
(etwa bei einem begründeten Löschersuchen), erledigt das der Betreiber bewusst außerhalb der normalen
Werkzeuge:

1. Backup erstellen. Server stoppen: `docker compose stop gopensieve`.
2. Repository auf dem Host mit [git filter-repo](https://github.com/newren/git-filter-repo) umschreiben:
   ```bash
   repo=volumes/gopensieve/workspaces/<workspace-id>/repositories/<ideen-id>.git
   git clone --mirror "$repo" /tmp/rewrite.git
   cd /tmp/rewrite.git
   git filter-repo --name-callback 'return b"Ehemaliges Mitglied" if name == b"Alter Name" else name'
   # oder eine Datei aus jeder Revision entfernen: git filter-repo --invert-paths --path notes/privat.md
   cd - && rm -rf "$repo" && git clone --bare /tmp/rewrite.git "$repo"
   git -C "$repo" symbolic-ref HEAD refs/heads/main
   chown -R "$(id -u):$(id -g)" "$repo"
   ```
3. Server starten und Index neu aufbauen: `docker compose start gopensieve`, dann
   `docker compose exec gopensieve /gopensieve reindex`.

Commit-IDs ändern sich; Clients mit einem alten `base_commit` erhalten einen Revisionskonflikt und lesen
die Idee neu. Alte Backups enthalten die ursprünglichen Daten, bis sie ablaufen. Dokumentiere das
Verfahren und etwaige gesetzliche Aufbewahrungspflichten in den Datenschutzinformationen der Instanz.

## Öffentliche Instanzen

Vor dem Öffnen der Registrierung:

- [ ] `APP_BASE_URL` mit https, Reverse Proxy mit `TRUSTED_PROXIES`
- [ ] funktionierendes SMTP mit TLS (`SMTP_*`), Absenderdomain mit SPF/DKIM
- [ ] `PRIVACY_URL` und `IMPRINT_URL` mit Aufbewahrungsfristen, Löschverfahren und Kontakt für Missbrauchsmeldungen
- [ ] `MFA_REQUIRED=admins` oder `all`
- [ ] `INSTANCE_MAX_USERS`, `INSTANCE_MAX_STORAGE_BYTES` und Workspace-Kontingente passend zum Server
- [ ] Rate-Limits aktiv (Standard), Überwachung von `/readyz` und Speicherplatz
- [ ] tägliche verschlüsselte Backups auf einem anderen System und eine getestete Wiederherstellung
- [ ] ein Plan für Sicherheitsupdates des Images

Unbestätigte Konten haben keinen Workspace und keinen MCP-Zugriff und werden nach
`PENDING_ACCOUNT_DAYS` entfernt. Die Administration sperrt missbräuchliche Konten unter `/admin`;
gesperrte Konten verlieren sofort alle Sitzungen und Autorisierungen. GoPensieve hat kein eingebautes
CAPTCHA (es bräuchte einen externen Dienst); begrenze die Registrierung mit `INSTANCE_MAX_USERS` oder
wechsle bei Missbrauch auf `invite`.

## Fehlerbehebung

| Symptom                                                                              | Ursache und Abhilfe                                                                                                                           |
| ------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------- |
| Container beendet sich mit „data directory is in use by another GoPensieve instance“ | Ein anderer Container nutzt dasselbe Verzeichnis. Stoppe ihn; nach einem Absturz wird die Sperre automatisch frei.                            |
| Container beendet sich mit einem Konfigurationsfehler                                | Die Meldung nennt die Variable, z. B. eine fehlende `PRIVACY_URL`.                                                                            |
| Suche findet neue Änderungen nicht, Ideenliste zeigt einen Hinweis                   | Der Index holt auf; `docker compose exec gopensieve /gopensieve reindex` baut ihn neu auf.                                                    |
| `status` meldet Verzeichnisse in Quarantäne                                          | Repositories ohne Registereintrag, z. B. von Hand hineinkopiert. Sie bleiben gesperrt; entfernen oder aus einem Backup herstellen.            |
| Schreibvorgänge scheitern mit `LIMIT_EXCEEDED`                                       | Ein Kontingent oder Rate-Limit ist erreicht; siehe `quota` und [dotenv.md](dotenv.md#limits-und-missbrauchsschutz).                           |
| Schreibvorgänge scheitern mit `STORAGE_UNAVAILABLE` („out of disk space“)            | Der freie Speicher liegt unter `MIN_FREE_DISK_BYTES`. Platz schaffen; alte Backups in `volumes/gopensieve/backups` sind eine häufige Ursache. |
| `restore` meldet, dass der Server läuft                                              | Erst `docker compose stop gopensieve`, dann `docker compose run --rm gopensieve restore …`.                                                   |

---

[Index](index.md) · [English](../en/operations.md)
