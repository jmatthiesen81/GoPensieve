# Qualitätssicherung

🇬🇧 [English version](../en/quality.md)

Wie GoPensieve getestet wird, was gemessen wurde und wie jedes Akzeptanzkriterium von
Release 1.0 nachgewiesen ist. Stand: 07.12.2026.

## Testsuite

`make test` führt alle Tests mit Race-Detector im offiziellen Go-Image aus; die CI macht dasselbe bei
jedem Push und Pull Request. Die Tests arbeiten mit echten temporären Git-Repositories und
SQLite-Datenbanken, ohne Mocks der Speicherschicht.

| Bereich           | Tests                                                                                                                                                                                        |
| ----------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Git-Speicher      | Standard-Repositories, Commits über mehrere Dateien, Compare-and-Swap bei Parallelität, verwaiste Sperren, unbekannte IDs, Bundle-Rundreise, unsichere Historien, unerreichbare Pack-Objekte |
| Changeset-Engine  | Validierung, Idempotenz über Neustarts, Absturz nach Commit vor SQL, Kontingente unter Parallellast, Rate-Limits                                                                             |
| Mandantentrennung | Matrix über jeden Lese- und Schreibweg (siehe unten), Ende-zu-Ende über MCP mit echten OAuth-Tokens und über jede Web-Route                                                                  |
| OAuth             | Dynamische Registrierung, Client ID Metadata Documents, PKCE- und Code-Angriffe, Refresh-Rotation und Wiederverwendungserkennung, Widerruf, Sperre spezieller Adressbereiche                 |
| Konten            | Registrierungsmodi, Einladungen, Bestätigung, Passwort-Reset, MFA (TOTP, Wiederherstellungscodes, Replay), Drosselung, Löschung und endgültige Entfernung                                    |
| Datenverwaltung   | Export und Import in eine andere Instanz, abgelehnte Importe hinterlassen nichts, Backup und Restore mit Löschjournal                                                                        |
| Web               | Jede Seite auf Englisch und Deutsch, Sicherheits-Header, offene Weiterleitungen, Escaping, CSRF in jedem Formular, vollständige und unbenutzte Übersetzungsschlüssel                         |

## Mandantentrennung und Berechtigungen

`internal/service/isolation_test.go` baut eine Welt aus zwei Mandanten, einem Team-Workspace mit Owner,
Mitglied und Leser, einer eingeschränkten Idee und einer Instanz-Administration ohne Mitgliedschaften
und prüft jeden Inhaltsweg (Idee, Dokumente aktuell und historisch, Historie, Changeset, Diff,
Einträge, Kontext, Zugriffsverwaltung, Export, Import, alle fünf Schreib-Tools):

- ein anderer Mandant erhält überall `NOT_FOUND`, auch mit Commit-IDs fremder Ideen gegen die eigene
  Idee; Ergebnisse enthalten nie fremde Titel, Inhalte oder Snippets;
- ein MCP-Grant für Workspace A erreicht Workspace B nicht, obwohl der Benutzer B besitzt;
- Leser lesen, aber jeder Schreibvorgang ist `FORBIDDEN`, auch mit `writer`-Konzeptberechtigung;
- Mitglieder und Leser ohne Berechtigung sehen eingeschränkte Ideen weder in Listen, Suche, Dashboard,
  Relationen, Kontext noch in Zählern;
- die Instanz-Administration sieht keine Inhalte;
- entfernte Mitglieder und gesperrte Konten verlieren sofort den Zugriff; ein erneut eingeladenes
  Mitglied erhält weder alte Konzeptberechtigungen noch den Workspace im alten Token zurück; fertige
  Exporte werden nicht mehr ausgeliefert.

Dieselben Regeln werden Ende-zu-Ende geprüft: `internal/mcpserver/isolation_test.go` ruft jedes
MCP-Tool mit echten OAuth-Tokens gegen fremde Workspaces auf, `internal/app/isolation_test.go` ruft als
anderer Mandant und als Administration jede Webseite eines fremden Workspace ab und sendet jedes
Formular.

## Sicherheitsreview

Ein unabhängiges Review des Codes (Mandantentrennung, OAuth, Web, Dateiverarbeitung, Authentifizierung,
Denial of Service, Logging) fand keine kritischen oder hohen Schwachstellen. Alle Befunde sind behoben
und durch Tests abgedeckt:

| Befund                                                                                                     | Behebung                                                                                                            |
| ---------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| Übergroße Objekte in einem Bundle, die die Historie nicht erreicht, blieben lesbar (Speicher)              | Import übernimmt nur erreichbare Objekte; jedes Lesen eines Blobs ist begrenzt                                      |
| Team-Einladungslinks ohne Mail ersetzten die E-Mail-Bestätigung                                            | Ohne Mail lassen sich neue Personen nur per Mail oder von der Administration einladen                               |
| Paralleles Passwort-Hashing konnte den Speicher erschöpfen                                                 | Höchstens 4 Argon2id-Berechnungen gleichzeitig; IPv6-Limits pro /64; 5 Selbstregistrierungen pro Adresse und Stunde |
| Unbegrenzte Client-Registrierung ohne Anmeldung                                                            | Limits pro Adresse für Registrierung, Autorisierung und Token; ungenutzte Clients nach 24 h entfernt                |
| Export-Download ohne Prüfung der aktuellen Berechtigung                                                    | Berechtigung beim Download erneut geprüft                                                                           |
| Konzeptberechtigungen und Grant-Workspaces überlebten das Entfernen eines Mitglieds                        | Werden zusammen mit der Mitgliedschaft entfernt                                                                     |
| Antworten von `entry_record` hingen vor der Rechteprüfung vom Inhalt ab; `since_commit` ohne History-Scope | Berechtigung zuerst; `since_commit` verlangt `history:read`                                                         |
| `append` konnte eine Datei über `MAX_FILE_BYTES` wachsen lassen                                            | Endgültige Dateigrößen werden geprüft                                                                               |
| Wiederholte Reset-Anfragen machten den bereits verschickten Link ungültig                                  | Während der Mail-Sperrfrist bleibt der verschickte Link gültig                                                      |
| Importierte Commits zeigten fremde Autor- und Client-Angaben als geprüft                                   | Nicht von dieser Instanz geschriebene Commits sind als „importiert“ markiert; ihre Trailer werden ignoriert         |
| Der Adressfilter des Metadaten-Abrufs übersah Spezialbereiche (NAT64, 6to4 …)                              | Vollständige Liste der Spezialbereiche, eingebettete IPv4-Adressen werden mitgeprüft                                |

## Fuzzing

`make fuzz` führt jedes Fuzz-Ziel aus (Standard 30 s je Ziel); die CI führt sie vor jedem Image-Build aus.

| Ziel               | Prüft                                                                                                                  |
| ------------------ | ---------------------------------------------------------------------------------------------------------------------- |
| `FuzzClean`        | Angenommene Pfade sind relativ, normalisiert, ohne `.git` oder versteckte Segmente, `.md` oder `idea.yaml`, idempotent |
| `FuzzParseIdea`    | Keine Panik; gültige `idea.yaml` übersteht eine Rundreise aus Serialisieren und Parsen                                 |
| `FuzzStructured`   | Frontmatter, Einträge und Schemas von Entscheidungen, Fragen und Fortschrittsberichten geraten nie in Panik            |
| `FuzzRender`       | Kein Markdown erzeugt aktive Inhalte (Tags, Event-Handler, `javascript:`/`data:`-Links)                                |
| `FuzzParseQuery`   | Nur einfache Wort-Tokens erreichen die Volltextsuche, höchstens 8                                                      |
| `FuzzDiff`         | Diffs geraten nie in Panik, Zählungen passen zu den Zeilen                                                             |
| `FuzzReadZip`      | Keine unsicheren Pfade, Größen- und Dateilimits halten (ZIP-Bomben, Zip-Slip)                                          |
| `FuzzImportBundle` | Keine Panik, abgelehnte Importe hinterlassen nichts, angenommene enthalten nur sichere Bäume                           |

Das Fuzzing fand zwei Fehler; beide sind behoben und als Regressionseingaben in `testdata/fuzz` abgelegt:

- Ein Pack-Header von wenigen Bytes ließ die Git-Bibliothek Speicher für Milliarden Objekte
  reservieren, bevor sie eines davon las. Der Pack-Header wird jetzt vorher geprüft (höchstens 500.000
  Objekte pro Idee).
- Ein Suchwort wie `a!b!c…` konnte in beliebig viele Suchbegriffe zerfallen. Die Grenze von 8 Begriffen
  gilt jetzt pro Begriff.

## Abhängigkeits- und Image-Scans

| Prüfung     | Wo                          | Regel                                                                                                      |
| ----------- | --------------------------- | ---------------------------------------------------------------------------------------------------------- |
| govulncheck | `make vuln`, CI-Job `test`  | Bekannte Schwachstellen in erreichbarem Code brechen den Build ab                                          |
| Trivy       | `make scan`, CI-Job `image` | HIGH- und CRITICAL-Schwachstellen mit verfügbarem Fix stoppen das Release, bevor etwas veröffentlicht wird |
| Dependabot  | `.github/dependabot.yml`    | Wöchentliche Updates von Go-Modulen, GitHub Actions und Basis-Images                                       |

Das Laufzeit-Image ist `distroless/static` mit einem statischen Binary, ohne Shell und Paketmanager.

## Kapazität

`go run ./tests/load` startet die vollständige Anwendung im Prozess auf einem temporären
Datenverzeichnis: Kontoanlage, parallele Commits mehrerer Mandanten, konkurrierende Commits auf einer
gemeinsamen Idee, Suche und Seitenaufrufe über HTTP. Die Zahlen umfassen Git, SQLite, Argon2id, den
Suchindex und das HTML-Rendering, nicht Netzwerk oder TLS. Gemessen auf 16 CPUs, 30 GiB RAM, lokaler
SSD, mit `fsync` bei jedem Commit, 20 Sekunden pro Phase:

| Phase                         | 20 Mandanten (40 Schreiber) | 50 Mandanten (100 Schreiber) |
| ----------------------------- | --------------------------- | ---------------------------- |
| Kontoanlage                   | 11 /s, p95 3,6 s            | 11 /s, p95 3,4 s             |
| Commits, eigene Ideen         | 66 /s, p95 1,1 s            | 65 /s, p95 2,5 s             |
| Commits, eine gemeinsame Idee | 17 /s, p95 78 ms            | 13 /s, p95 100 ms            |
| Suche                         | 1.026 /s, p95 62 ms         | 1.235 /s, p95 151 ms         |
| Seitenaufrufe                 | 929 /s, p95 131 ms          | 997 /s, p95 294 ms           |
| Speicher des Prozesses        | 226 MiB                     | 286 MiB                      |

Einordnung:

- **Commits** begrenzen der dauerhafte Schreibvorgang (`fsync`) und `MAX_PARALLEL_WRITES` (8).
  Darüber hinaus warten Schreiber; die Latenz steigt, der Durchsatz bleibt. Agenten schreiben meist
  einige Male pro Minute; selbst 1 Commit pro Sekunde aller Benutzer zusammen liegt weit unter dieser
  Grenze.
- **Konkurrierende Commits** auf einer Idee zeigen die optimistische Nebenläufigkeit: Jeder
  Schreibvorgang mit veraltetem `base_commit` erhält einen Revisionskonflikt, keiner geht verloren
  (AC-04). Agenten lesen neu und führen zusammen.
- **Kontoanlage** ist absichtlich langsam (Argon2id, 64 MiB) und auf 4 gleichzeitig begrenzt, damit
  Anmeldefluten den Speicher nicht erschöpfen.
- **Suche und Seiten** skalieren mit den CPUs; SQLite mit WAL bedient viele Leser parallel.

Eine einzelne Instanz bedient Teams und kleinere öffentliche Instanzen mit Hunderten aktiver Benutzer
problemlos. Die Grenzen sind die Platte (`fsync`-Rate) beim Schreiben und die CPU beim Lesen. Verteilter
Speicher oder PostgreSQL lohnen sich erst, wenn diese Werte in der Praxis erreicht werden
([ADR 0005](adr/0005-architecture-foundations.md)).

## MCP-Clients

| Client                        | Stand                                                                                                                                                                                                            |
| ----------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Claude Code                   | Am 06.12.2026 gegen eine laufende Instanz geprüft: OAuth mit Client ID Metadata Document, alle Tools; das Konzept wurde als erste Idee mit Entscheidungen, einer Frage und einem Fortschrittsbericht importiert. |
| Offizieller MCP-Go-SDK-Client | Automatisch in jedem CI-Lauf geprüft: Dynamic Client Registration, Client ID Metadata Document, PKCE, Refresh, alle zwölf Tools.                                                                                 |
| MCP Inspector                 | Zu prüfen: Transport „Streamable HTTP“, URL `<APP_BASE_URL>/mcp`, Anmeldung per OAuth.                                                                                                                           |
| claude.ai (eigener Konnektor) | Zu prüfen auf einer per https aus dem Internet erreichbaren Instanz: Einstellungen → Konnektoren → MCP-URL hinzufügen.                                                                                           |
| ChatGPT                       | Im tatsächlich genutzten Konto zu prüfen: Ob eigene MCP-Konnektoren verfügbar sind, hängt von Tarif und Workspace-Einstellungen ab.                                                                              |

`go run ./tests/mcpcall -url <APP_BASE_URL>/mcp -calls calls.json` ist ein kleiner Client zum Prüfen
einer Instanz: Er registriert sich, öffnet die Freigabe im Browser und führt die Tool-Aufrufe einer
JSON-Datei aus. Mit ihm wurde am 07.12.2026 der Fortschrittsbericht der Phasen 3 bis 6 in der Idee
GoPensieve erfasst.

Bekannte Einschränkungen: keine in der Protokoll-Implementierung. Cloud-Clients (claude.ai, ChatGPT)
brauchen eine öffentliche https-Adresse; eine Instanz auf `localhost` können nur lokale Clients nutzen.

## Akzeptanzkriterien

Status: ✅ durch automatisierte Tests nachgewiesen · 🔶 manuell nachgewiesen · ⏳ Prüfung durch den Betreiber nötig.

| ID    | Kriterium                                                                                                                                                                                                                                                                 | Status | Nachweis                                                                                                                                                                              |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| AC-01 | Ein autorisierter MCP-Client legt eine Idee an; ein eigenständiges lesbares Git-Repository mit initialem Commit entsteht.                                                                                                                                                 | ✅     | `TestCreateProducesStandardRepository`, `TestAllToolsEndToEnd`                                                                                                                        |
| AC-02 | Ein zweiter autorisierter Client findet die Idee per Volltextsuche und erhält denselben aktuellen Kontext.                                                                                                                                                                | ✅     | `TestSecondClientFindsIdeaAndContext` (zwei registrierte Clients), `TestCreateChangeReadSearch`                                                                                       |
| AC-03 | Zwei Dateien werden in genau einem Commit aktualisiert; Historie und Diff zeigen beide Änderungen.                                                                                                                                                                        | ✅     | `TestMultiFileCommitHistoryAndDiff`                                                                                                                                                   |
| AC-04 | Zwei konkurrierende Schreibvorgänge mit gleichem base_commit führen zu höchstens einem neuen HEAD; der andere erhält einen Konflikt.                                                                                                                                      | ✅     | `TestConcurrentWritersSameBase`; Lasttest, Phase „eine gemeinsame Idee“                                                                                                               |
| AC-05 | Wiederholter Request mit gleichem Idempotency-Key erzeugt keinen weiteren Commit, auch nach Neustart.                                                                                                                                                                     | ✅     | `TestIdempotency` (einschließlich Neustart)                                                                                                                                           |
| AC-06 | Simulierter Absturz nach Git-Commit vor SQL-Update verliert keine Inhalte; der Index wird wiederhergestellt.                                                                                                                                                              | ✅     | `TestCrashRecovery`                                                                                                                                                                   |
| AC-07 | Historischer Stand ist lesbar; Restore erzeugt einen neuen Commit und erhält die Historie.                                                                                                                                                                                | ✅     | `TestAllToolsEndToEnd` (`revision_restore` erzeugt einen neuen Commit)                                                                                                                |
| AC-08 | Ein Read-only-Client kann weder Dateien noch Metadaten verändern; fremde Ideen sind auch über Suche und Diff nicht sichtbar.                                                                                                                                              | ✅     | `TestIsolationMatrix`, `TestEveryToolRespectsIsolation`                                                                                                                               |
| AC-09 | Widerruf eines MCP-Grants verhindert weitere Zugriffe; Browser-Sitzung und Token sind getrennt.                                                                                                                                                                           | ✅     | `TestRevocationAndLockedAccount`                                                                                                                                                      |
| AC-10 | Die Weboberfläche zeigt Konzept, Historie und Diff, besitzt aber außer dem Import ganzer Ideen keinen fachlichen Schreibendpunkt; einzelne Dokumente sind im Web nicht bearbeitbar.                                                                                       | ✅     | `TestIsolationMatrix` (Browser-Sitzungen können keine Inhalte schreiben); der Import ist der einzige Schreibweg im Web (`TestExportImportAndDeletionThroughWeb`)                      |
| AC-11 | Path Traversal, Symlinks, .git-Pfade und übergroße Eingaben werden abgelehnt. Markdown-XSS wird nicht ausgeführt.                                                                                                                                                         | ✅     | `TestCleanRejects`, `FuzzClean`, `TestImportBundlesFromGit`, `TestImportRejectsAndReports`, `TestRenderSanitizesHTMLAndScripts`, `FuzzRender`, Schreiblimits in `TestWriteValidation` |
| AC-12 | Container-Neustart erhält Daten; Backup und Restore erhalten Historie, Benutzer und Rechte.                                                                                                                                                                               | ✅     | `TestBackupAndRestore`; Neustarts in `TestIdempotency`, `TestCrashRecovery`                                                                                                           |
| AC-13 | Bei Index-Rebuild bleibt die Autorisierung unverändert; unbekannte Repositories bleiben gesperrt.                                                                                                                                                                         | ✅     | `TestReindexAndQuarantine`                                                                                                                                                            |
| AC-14 | Fortschrittsberichte und Architekturentscheidungen sind versioniert und über context_get für einen anderen Agenten zugänglich.                                                                                                                                            | ✅     | `TestAllToolsEndToEnd` (Entscheidungen und Fortschritt über `context_get`)                                                                                                            |
| AC-15 | Exportierte Repositories bleiben ohne GoPensieve mit Standard-Git-Werkzeugen und Markdown-Editoren lesbar.                                                                                                                                                                | ✅     | `TestCreateProducesStandardRepository`, `TestExportImportRoundTrip` (`git bundle list-heads`)                                                                                         |
| AC-16 | Ohne externe KI-Dienste, Git-Remotes oder Internetzugriff bleibt der lokale Kern funktionsfähig.                                                                                                                                                                          | ✅     | Die vollständige Testsuite läuft in einem Container ohne Netzwerk (`docker run --network none`)                                                                                       |
| AC-17 | Alle drei Registrierungsmodi funktionieren; im öffentlichen Modus bleibt ein unbestätigtes Konto ohne Workspace-Zugriff und MCP-Grants. Wiederholte Aktivierung erzeugt keinen zweiten Personal Workspace.                                                                | ✅     | `TestPublicRegistration`, `TestBootstrapAndActivation`                                                                                                                                |
| AC-18 | Zwei Benutzer legen unabhängig Ideen gleichen Titels in separaten Workspaces an; gegenseitige UUIDs, Commit-IDs, Suche, Trefferzahlen, Snippets, Exporte und Relationen offenbaren nichts.                                                                                | ✅     | `TestIsolationMatrix`, `TestWebIsolation`, `TestTenantIsolation`                                                                                                                      |
| AC-19 | Eine Team-Einladung ist einmalig, befristet und an die verifizierte Empfängeridentität gebunden; ein Viewer kann auch mit manipulierten ACL-Parametern nicht schreiben.                                                                                                   | ✅     | `TestInvitations`, `TestIsolationMatrix` (Leser mit Writer-Berechtigung)                                                                                                              |
| AC-20 | Ein MCP-Grant für Workspace A erlaubt keinen Zugriff auf Workspace B, selbst bei bestehender Mitgliedschaft. Neue Mitgliedschaften erweitern den Grant nicht.                                                                                                             | ✅     | `TestEveryToolRespectsIsolation`, `TestGrantLosesWorkspaceOnRemoval`, `TestSDKClientWithDynamicRegistration`                                                                          |
| AC-21 | Mitgliedschaftsentzug oder Kontosperrung unterbindet weitere Zugriffe mit zuvor gültigem Token; ein parallel vorbereiteter, noch nicht veröffentlichter Commit wird bei vorher wirksamem Entzug abgelehnt.                                                                | ✅     | `TestRevocationStopsAccess`, `TestRevocationAndLockedAccount`; erneute Rechteprüfung vor jeder Veröffentlichung                                                                       |
| AC-22 | Gleichzeitige Repository-Anlagen und Changesets respektieren Workspace-Quoten und globale Limits; Überschreitung erzeugt keinen veröffentlichten Commit.                                                                                                                  | ✅     | `TestIdeaQuotaUnderParallelLoad`, `TestStorageQuotaUnderParallelLoad`                                                                                                                 |
| AC-23 | Ein Workspace-Owner kann das Eigentum übertragen; die letzte Owner-Mitgliedschaft kann nicht versehentlich entfernt werden. Team-Inhalte überstehen die Kontolöschung eines ehemaligen Mitglieds.                                                                         | ✅     | `TestTeamRolesAndLastOwner`, `TestAccountDeletionAndRestore`                                                                                                                          |
| AC-24 | Export und Löschung erfassen ausschließlich autorisierte Daten; der Löschjob übersteht einen Neustart und Restore respektiert das Löschjournal.                                                                                                                           | ✅     | `TestAccountDeletionAndRestore`, `TestBackupAndRestore`, `TestExportPermissionsAndLimits`                                                                                             |
| AC-25 | Reindexierung und Restore erhalten autoritative Workspace-Zuordnungen und ACLs; unbekannte Repositories bleiben gesperrt.                                                                                                                                                 | ✅     | `TestReindexAndQuarantine`, `TestBackupAndRestore`                                                                                                                                    |
| AC-26 | Eine Instanz-Administration ohne Workspace-Mitgliedschaft erhält keine fachlichen Inhalte über reguläre Web- und MCP-Schnittstellen.                                                                                                                                      | ✅     | `TestIsolationMatrix`, `TestWebIsolation`                                                                                                                                             |
| AC-27 | Der öffentliche Modus ohne gültige Mailkonfiguration wird abgelehnt; Reset- und Einladungstoken sind einmalig und ablaufend; Rate-Limits greifen.                                                                                                                         | ✅     | `TestPublicModeRequiresMailAndMFA`, `TestInvitations`, `TestPasswordResetRevokesEverything`, Drosselungstests                                                                         |
| AC-28 | Dasselbe Image unterstützt Personal-, Team- und Public-Profil; mandantenübergreifende Integrations- und Lasttests sind dokumentiert.                                                                                                                                      | ✅     | Ein Image für alle Profile (Konfigurationstests je Modus); Trennungs- und Lasttests oben dokumentiert                                                                                 |
| AC-29 | Weboberfläche, Anmelde- und Consent-Seiten und alle E-Mails sind vollständig auf Englisch und Deutsch verfügbar; die Sprache folgt Konto, Cookie bzw. Accept-Language; der CI-Test meldet keine fehlenden oder überzähligen Übersetzungsschlüssel.                        | ✅     | `TestAllPagesRenderInAllLanguages`, `TestNoUnusedTranslationKeys`, Vollständigkeitstests der Übersetzungen                                                                            |
| AC-30 | Die Suche nach „Zugriff“ findet ein Dokument mit „Zugriffsverwaltung“, „Strasse“ findet „Straße“; englische Wort- und Präfixsuche funktioniert gleichwertig.                                                                                                              | ✅     | `TestCreateChangeReadSearch`                                                                                                                                                          |
| AC-31 | Ein Konto mit aktivierter MFA kann sich ohne gültigen TOTP- oder Wiederherstellungscode weder im Web anmelden noch einen MCP-Grant erteilen; jeder Wiederherstellungscode ist nur einmal gültig; MFA_REQUIRED=admins erzwingt die Einrichtung vor jeder Admin-Aktion.     | ✅     | `TestMFA`, `TestMFAEnforcedForAdminsThroughWeb`                                                                                                                                       |
| AC-32 | Eine exportierte Idee lässt sich mit vollständiger Historie in eine andere Instanz importieren und erhält dort eine neue UUID; ein Import mit Symlink, Submodul, .git-Pfad oder überschrittener Quote in irgendeiner Revision wird abgelehnt, ohne Daten zu hinterlassen. | ✅     | `TestExportImportRoundTrip`, `TestImportRejectsAndReports`, `TestImportBundlesFromGit`, `FuzzImportBundle`                                                                            |
| AC-33 | Ein zweiter Prozess auf demselben Datenverzeichnis startet nicht und verändert keine Daten; nach einem Absturz startet die Instanz ohne manuelles Entfernen der Sperre.                                                                                                   | ✅     | `TestSecondAcquireFails`, `TestCLIWithoutRunningServer`                                                                                                                               |
| AC-34 | Ein Agent kann über entry_record keine Entscheidung direkt als accepted ohne decided_by anlegen; ungültiges Frontmatter strukturierter Dokumente wird mit INVALID_INPUT abgelehnt.                                                                                        | ✅     | `TestAllToolsEndToEnd`, `TestValidateStructured`                                                                                                                                      |
| AC-35 | context_get mit depth=overview bleibt innerhalb des Richtwerts, liefert next-Verweise und einen festen commit; nachgeladene Teile beziehen sich auf denselben Stand.                                                                                                      | ✅     | `TestAllToolsEndToEnd` (`depth=overview`, `next`, fester `commit`)                                                                                                                    |
| AC-36 | Eine Konzeptberechtigung schränkt Member und Viewer auf freigegebene Konzepte ein und erweitert nie die Workspace-Rolle; Suche, Historie, Diff, Export und Kontext respektieren sie.                                                                                      | ✅     | `TestIsolationMatrix`, `TestRolesAndRestrictedIdeas`                                                                                                                                  |

## Definition of Done

| Punkt                                                                       | Stand                                                                                           |
| --------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------- |
| Profile Personal, Team und Public umgesetzt                                 | ✅ Konfiguration und Tests je Modus                                                             |
| Alle MCP-Tools funktionsfähig                                               | ✅ zwölf Tools, Ende-zu-Ende-Tests                                                              |
| Berechtigungen serverseitig durchgesetzt                                    | ✅ zentrale Policy, Trennungsmatrix                                                             |
| Mandantentrennung durch automatisierte Sicherheitstests nachgewiesen        | ✅ auf Service-, MCP- und Web-Ebene                                                             |
| Keine Platzhalter, Mocks oder TODOs im produktiven Code                     | ✅                                                                                              |
| Weboberfläche, Mails und Dokumentation auf Englisch und Deutsch             | ✅ Vollständigkeitstests der Übersetzungen; Doku in `docs/en` und `docs/de`                     |
| Docker-Image auf ghcr.io für amd64 und arm64, Start ohne Quellcode          | ✅ Release-Workflow; ⏳ erste Veröffentlichung durch den Maintainer (Push eines Versions-Tags)  |
| Installation, Konfiguration, MCP-Anbindung, Backup und Restore dokumentiert | ✅ [operations.md](operations.md), [dotenv.md](dotenv.md)                                       |
| Alle Akzeptanzkriterien erfüllt                                             | ✅ siehe oben                                                                                   |
| Kompatibilität mit mindestens drei MCP-Clients                              | 🔶 Claude Code, MCP-Go-SDK; ⏳ MCP Inspector, claude.ai, ChatGPT auf einer öffentlichen Instanz |

---

[Index](index.md) · [English](../en/quality.md)
