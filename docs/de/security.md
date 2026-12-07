# Sicherheit

Wie GoPensieve Personen und MCP-Clients authentifiziert, welche Regeln über den Zugriff entscheiden und
gegen welche Bedrohungen das Design schützt. Die betriebliche Sicherheit (TLS, Proxys, öffentliche
Instanzen, Löschverfahren) steht in [operations.md](operations.md).

## Konten und Sitzungen

Weboberfläche und MCP-Autorisierung teilen sich ein Kontosystem, aber eine Anmeldung im Browser ist nie
eine MCP-Autorisierung: Der Benutzer gibt jedem Client ausdrücklich Zugriff. Browser-Sitzungen und
MCP-Tokens haben getrennte Lebenszyklen und werden nie anstelle des jeweils anderen akzeptiert.

- Die erste Administration wird einmalig mit `gopensieve admin create` angelegt; es gibt keine
  Standard-Zugangsdaten.
- Passwörter: Argon2id (64 MiB, 3 Durchläufe) mit zufälligem Salt pro Passwort, mindestens 12 Zeichen.
  Höchstens 4 Hashes werden gleichzeitig berechnet, damit Anmeldefluten den Speicher nicht erschöpfen.
- Sitzungen: ein zufälliges Token in einem `HttpOnly`-, `SameSite=Lax`-Cookie (`Secure` bei https), als
  Hash gespeichert, widerrufbar; bei jeder Anmeldung eine neue Sitzung. Jedes Formular, das Zustand
  ändert, trägt ein CSRF-Token und wird auf gleiche Herkunft geprüft.
- Allgemeine Fehlermeldungen; keine Kontoermittlung über Anmeldung, Registrierung oder Zurücksetzen des
  Passworts.
- Das Zurücksetzen des Passworts beendet alle Sitzungen und MCP-Autorisierungen; ein gesperrtes Konto
  verliert sofort den Zugriff. Benutzer widerrufen einzelne Sitzungen und Autorisierungen unter Konto.

### Registrierung

| Modus                 | Verhalten                                                                                                                     |
| --------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `disabled` (Standard) | Keine Selbstregistrierung; nur Instanz-Administratoren laden neue Personen ein ([ADR 0007](adr/0007-registration-default.md)) |
| `invite`              | Registrierung nur über eine Einladung, gebunden an die eingeladene Adresse; auch Team-Owner und -Admins laden ein             |
| `public`              | Offene Registrierung mit verpflichtender Bestätigung der E-Mail-Adresse                                                       |

- E-Mail-Adressen werden normalisiert; Konten sind eindeutig. Keine Rechte entstehen aus
  Anfrageparametern.
- Vor der Bestätigung gibt es keinen Workspace, keinen MCP-Grant und keine reguläre Sitzung; die
  Aktivierung legt den persönlichen Workspace atomar und nie doppelt an.
- Einladungs-, Bestätigungs- und Reset-Links sind zufällige Einmal-Tokens, als Hash gespeichert, mit
  Ablaufzeit. Eine Einladung gilt nur für die eingeladene Adresse und nur für eine Rolle, die die
  einladende Person vergeben darf. Ohne Mailversand bekommen nur Instanz-Administratoren einen Link zum
  persönlichen Weitergeben; Team-Einladungen neuer Adressen brauchen Mail, weil die Registrierung über
  den Link das Konto ohne separate Bestätigung aktiviert.
- `public` verlangt funktionierendes SMTP, eine `IMPRINT_URL` und `MFA_REQUIRED` von mindestens
  `admins` und begrenzt Selbstregistrierungen auf 5 pro Adresse (IPv6: pro /64) und Stunde. Die
  Konfiguration wird beim Start geprüft.
- Mails werden mit TLS verschickt, mit Wartezeiten pro Empfänger und einem stündlichen Limit pro
  Instanz. Während einer Wartezeit bleibt ein bereits verschickter Link gültig.

### Zwei-Faktor-Anmeldung

- TOTP (RFC 6238) mit Bestätigung per Code bei der Einrichtung; jeder Zeitschritt wird einmal
  akzeptiert.
- Zehn Wiederherstellungscodes, als Hash gespeichert, jeder einmal gültig.
- Geheimnisse sind verschlüsselt (AES-256-GCM) mit dem Schlüssel in `keys/secret.key`, der in jedes
  Backup gehört.
- Das Abschalten braucht das Passwort. `MFA_REQUIRED` (`none`, `admins`, `all`) erzwingt die
  Einrichtung vor jeder anderen Aktion, auch vor der Autorisierung eines MCP-Clients.
- Instanz-Administratoren können die MFA eines anderen Kontos zurücksetzen, nachdem sie die Identität
  außerhalb des Systems geprüft haben (auditiert; Sitzungen und Autorisierungen enden).

### Drosselung von Anmeldeversuchen

- Pro Adresse (IPv6: pro /64): 30 Fehlversuche in 15 Minuten sperren die Adresse (im Speicher).
- Pro Konto und Adresse: 10 Fehlversuche in 15 Minuten sperren nur diese Kombination (gespeichert),
  damit niemand den echten Benutzer aussperren kann.
- Pro Konto von beliebigen Adressen: ab 20 Fehlversuchen wachsen die Wartezeiten (1 s, 2 s, 4 s … bis
  zu einer Minute), und die Administration sieht das Konto als auffällig.
- `TRUSTED_PROXIES` entscheidet, wer `X-Forwarded-For` setzen darf.

## MCP-Autorisierung

`/mcp` ist eine OAuth Protected Resource; GoPensieve enthält einen eigenen Autorisierungsserver
([ADR 0002](adr/0002-oauth-authorization-server.md)).

1. Der Client ermittelt die Metadaten der Protected Resource und des Autorisierungsservers
   (RFC 9728, RFC 8414).
2. Er registriert sich per Dynamic Client Registration (RFC 7591) oder nutzt ein Client ID Metadata
   Document (eine HTTPS-URL als `client_id`).
3. Authorization Code Flow mit PKCE (nur S256); der Benutzer meldet sich an (einschließlich MFA) und
   stimmt auf der Consent-Seite zu.
4. Access Tokens sind an die MCP-Ressource (RFC 8707) und die gewährten Scopes gebunden; jede Anfrage
   prüft Token, Ablauf, Ressource und Berechtigungen. Die Autorisierungsantwort enthält `iss`
   (RFC 9207).
5. Refresh Tokens rotieren; die Wiederverwendung eines Tokens widerruft den Grant. Der Widerruf eines
   Grants beendet jeden weiteren Zugriff.

Details:

- Redirect-URIs müssen exakt übereinstimmen; bei Loopback-Adressen darf nur der Port abweichen. Codes
  leben eine Minute und sind nur einmal verwendbar; eine Wiederverwendung widerruft den Grant.
- Tokens sind undurchsichtige Zufallswerte und werden nur als Hash gespeichert.
- Client-Metadatendokumente werden mit Timeouts, einer Größengrenze, ohne Weiterleitungen und nur von
  öffentlichen Adressen abgerufen (Sonderbereiche wie private, Loopback-, NAT64- und 6to4-Adressen
  werden abgelehnt).
- Registrierungs-, Autorisierungs- und Token-Endpunkte sind pro Adresse begrenzt; Clients ohne Grant
  werden nach 24 Stunden entfernt.
- Die Consent-Seite zeigt den Client und sein Weiterleitungsziel und lässt den Benutzer die Workspaces
  und die Scopes getrennt für Lesen und Schreiben wählen. Neue Mitgliedschaften erweitern nie einen
  bestehenden Grant; das Entfernen eines Mitglieds entfernt den Workspace auch aus dessen Grants.
- Kein Weiterreichen von Tokens an andere Dienste; Secrets und Tokens erscheinen nie in Commits, Logs
  oder Tool-Ausgaben.

Scopes: `workspaces:read`, `ideas:read`, `ideas:write`, `documents:read`, `documents:write`,
`history:read`, `progress:write`.

## Rollen und Berechtigungen

Instanzrollen: `admin`, `member`. Die Instanzrolle allein gibt keine Workspace-Mitgliedschaft und
keinen Zugriff auf Inhalte.

| Workspace-Rolle | Inhalte                                                       | Verwaltung                                                                          |
| --------------- | ------------------------------------------------------------- | ----------------------------------------------------------------------------------- |
| Owner           | Alle Ideen lesen und schreiben                                | Mitglieder, Rollen, Übertragung der Ownership, Export, Löschung des Workspace       |
| Admin           | Alle Ideen lesen und schreiben                                | Mitglieder und Konzeptberechtigungen; keine Übertragung der Ownership oder Löschung |
| Member          | Nicht eingeschränkte Ideen lesen und schreiben; Ideen anlegen | Keine Verwaltung                                                                    |
| Viewer          | Nicht eingeschränkte Ideen lesen                              | Keine Verwaltung                                                                    |

- Ideen in einem Team sind seinen Mitgliedern entsprechend ihrer Rolle zugänglich. **Eingeschränkte**
  Ideen brauchen für Member und Viewer zusätzlich eine Konzeptberechtigung (`owner`, `writer`,
  `reader`).
- Konzeptberechtigungen erweitern nie die Workspace-Rolle: Ein Viewer bleibt mit `writer` nur lesend.
  Berechtigungen ändern dürfen nur Owner und Admins des Workspace.
- Ein persönlicher Workspace ist nur seinem Owner zugänglich.

Durchsetzung:

- Jede Prüfung findet zentral in den Anwendungsdiensten statt, standardmäßig verweigernd, auf jedem
  Zugriffsweg: Suche, Historie, Diff, Export, Beziehungen und Kontext eingeschlossen.
- Den angemeldeten Benutzer bestimmt der Server; UUIDs sind keine Sicherheitsgrenze. Fremde oder
  unbekannte IDs werden mit einem neutralen `NOT_FOUND` beantwortet.
- Widerrufene Mitgliedschaften und Grants stoppen weiteren Zugriff sofort; ein Schreibvorgang prüft
  die Berechtigung unmittelbar vor dem Veröffentlichen erneut.
- Browser-Sitzungen lesen Inhalte, schreiben sie aber nie; der Import ganzer Ideen ist der einzige
  Schreibvorgang in der Weboberfläche.

Die Regeln werden durch eine Testmatrix zur Mandantentrennung auf jedem Zugriffsweg geprüft
([quality.md](quality.md)).

## Bedrohungen und Gegenmaßnahmen

| Bedrohung                                   | Gegenmaßnahme                                                                                                    |
| ------------------------------------------- | ---------------------------------------------------------------------------------------------------------------- |
| Zugriff über Mandanten hinweg, IDOR         | Zentrale Workspace-Policy, Fremdschlüssel, Berechtigungsfilter vor Ranking und Zählung, Tests für jeden Weg      |
| Missbrauch der öffentlichen Registrierung   | Bestätigung, Einmal-Tokens, Rate-Limits, Kontingente, Kontolimit, Sperren                                        |
| Unbefugter Zugriff                          | Authentifizierung, Scopes, Grant-Workspaces und Berechtigungen auf jedem Weg                                     |
| Prompt Injection aus gespeicherten Inhalten | Inhalte werden als nicht vertrauenswürdige Daten markiert; der Server führt keine automatischen Aktionen aus     |
| Abfluss von Zugangsdaten                    | Gehashte Secrets, keine Secrets in Logs, Rotation und Prozess für Sicherheitsvorfälle                            |
| Path Traversal, Missbrauch von Git          | Strenge Pfadregeln, keine Shell, Hooks oder Remotes, geprüfte Importe                                            |
| XSS über Markdown oder Diffs                | Escaping, Bereinigung, kein rohes HTML, externe Bilder als Links, strikte CSP                                    |
| Verlorene Änderungen                        | `base_commit`, Compare-and-Swap, Repository-Sperren, Idempotenz                                                  |
| Diebstahl von Tokens                        | HTTPS, kurze Lebensdauer, gehashte Speicherung, Rotation, Widerruf                                               |
| Datenverlust, Indexfehler                   | Git als maßgeblicher Speicher, Abgleich, getestete Backups                                                       |
| Denial of Service, übergroße Eingaben       | Größengrenzen, Kontingente, Rate-Limits, begrenztes Hashing und begrenzte Git-Schreibvorgänge, begrenzte Importe |
| Unbeabsichtigte Veröffentlichung            | Private Repositories, keine externen Bilder oder Remotes                                                         |

## Audit und Logging

Das Audit-Log vermerkt Zeit, Benutzer, Client, Operation, Ziel, Ergebnis und gegebenenfalls den Commit.
Normale Logs enthalten keine Prompts, Tokens, Passwörter oder Dokumentinhalte. Fachliche Historie (Git)
und Sicherheitslog sind getrennt.

Externe MCP-Clients verarbeiten übertragene Inhalte nach ihren eigenen Bedingungen; Selbsthosting allein
garantiert keine Vertraulichkeit gegenüber dem KI-Anbieter.

---

[Index](index.md) · [English](../en/security.md)
