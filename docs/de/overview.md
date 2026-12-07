# Überblick

GoPensieve ist ein selbst gehosteter Speicher für Ideen und Konzepte. KI-Agenten erfassen, konsolidieren und
aktualisieren Ideen über das Model Context Protocol (MCP); Menschen lesen alles, einschließlich der
vollständigen Historie, in einer schreibgeschützten Weboberfläche.

## Warum

Ideen, Anforderungen und Architekturentscheidungen entstehen in Gesprächen mit ChatGPT, Claude und anderen
KI-Systemen. Aus einer spontanen Idee wird über mehrere Gespräche oft ein Konzept, das später ein anderer
Agent umsetzt. Unterwegs gehen Kontext, Entscheidungen und offene Fragen verloren oder landen in
unverbundenen Markdown-Dateien.

GoPensieve ist eine dauerhafte Wissensbasis, die alle KI-Clients gemeinsam nutzen. MCP-Clients finden
bestehende Konzepte, legen neue an, konsolidieren Erkenntnisse und melden den Fortschritt der Umsetzung.
Menschen verfolgen das Ergebnis und jede Änderung im Browser.

## Prinzipien

MCP-first, Git-nativ, Local-first, menschenlesbar, herstellerunabhängig, selbst gehostet.

- MCP ist der einzige Weg, Inhalte zu schreiben. Die Weboberfläche ist für Inhalte schreibgeschützt;
  Anmeldung, Administration und der Import ganzer Ideen bleiben interaktiv. Einzelne Dokumente werden nie
  im Browser bearbeitet.
- Persönliche und Team-Workspaces sind die Mandantengrenze. Dasselbe Image dient Einzelpersonen, Teams und
  öffentlichen Instanzen.
- Jede Idee ist ein eigenes Git-Repository mit vollständiger Historie.
- SQLite hält Identitäten, Berechtigungen, technischen Zustand und den Suchindex; die Inhalte liegen in Git.
- GoPensieve braucht keine eigene KI und keinen externen KI-Dienst.
- Ein Go-Binary mit eingebetteter Weboberfläche und ein Datenverzeichnis.
- Die Daten bleiben auch ohne GoPensieve lesbar und portabel (Standard-Git und Markdown).

## Was GoPensieve nicht ist

Kein Issue-Tracker, keine Projektmanagement-Suite, kein Git-Hosting-Dienst, kein allgemeines Wiki und kein
automatischer Ausführer von Agentenanweisungen. Der Quellcode der eigentlichen Projekte liegt woanders:
GoPensieve speichert Konzepte, keine Implementierungen. Keine Echtzeit-Zusammenarbeit, keine
Vektordatenbank und keine LLM-Integration.

## Local-first und Erreichbarkeit

Local-first bedeutet **Datenhoheit des Betreibers**, nicht nur localhost. Inhalte, Historie, Identitäten und
Schlüssel liegen nur im Datenverzeichnis der Instanz, der Kern funktioniert ohne Internetzugang, und die
Daten bleiben mit Standardwerkzeugen lesbar. Das gilt auch, wenn der MCP-Endpunkt aus dem Internet
erreichbar ist.

| Bereitstellung                        | Nutzbare MCP-Clients                                                                               |
| ------------------------------------- | -------------------------------------------------------------------------------------------------- |
| Nur lokal oder im internen Netz       | Lokale Clients wie Claude Code, IDE-Agenten, MCP Inspector                                         |
| Per HTTPS aus dem Internet erreichbar | Zusätzlich Cloud-Clients wie claude.ai- und ChatGPT-Konnektoren, deren Server die Instanz aufrufen |

Bei öffentlicher Erreichbarkeit verarbeitet der KI-Anbieter die übertragenen Inhalte nach seinen eigenen
Bedingungen; die gespeicherten Daten bleiben trotzdem beim Betreiber.

## Szenarien

1. Ein Benutzer bespricht mit ChatGPT ein SSH-Zugangs-Gateway. Der Agent sucht nach verwandten Ideen, legt
   bei Bedarf ein Konzept an und speichert eine konsolidierte Zusammenfassung.
2. Später liest Claude Code Konzept, Anforderungen, Entscheidungen und offene Fragen über MCP, ohne das
   ursprüngliche Gespräch.
3. Nach der Umsetzung meldet Claude Code den Fortschritt mit Repository-URL, Commits, abgedeckten
   Anforderungen, Testergebnissen und offenen Aufgaben.
4. Der Benutzer verfolgt den aktuellen Stand, die Historie und die Diffs im Browser, ohne versehentlich
   etwas zu ändern.
5. Ein anderer Agent findet ein verwandtes Konzept, verknüpft beide und ergänzt neue Erkenntnisse, ohne
   bestätigte Entscheidungen zu überschreiben.
6. Ein neuer Benutzer wird eingeladen, erhält einen privaten Workspace, lädt Kollegen in einen
   Team-Workspace ein und autorisiert einen MCP-Client nur für diesen Workspace. Andere Workspaces bleiben
   unsichtbar, auch in Suche und Historie.

GoPensieve verwaltet seine eigene Entwicklung: Sein Konzept war die erste Idee, die darin gespeichert wurde.

## Profile

Dasselbe Image unterstützt drei Profile; nur die Konfiguration unterscheidet sich (siehe
[operations.md](operations.md#betriebsprofile)).

| Profil   | Typische Nutzung                                                            |
| -------- | --------------------------------------------------------------------------- |
| Personal | Eine Person, Registrierung deaktiviert (Standard)                           |
| Team     | Gemeinsame Team-Workspaces; Personen werden eingeladen                      |
| Public   | Offene Registrierung mit E-Mail-Bestätigung, Kontingente, Missbrauchsschutz |

Eine öffentlich erreichbare Instanz macht nie Dokumente öffentlich.

## Umfang von Release 1.0

Release 1.0 ist vollständige Software, keine abgespeckte Vorschau: mehrere Benutzer, Workspaces,
Konzeptberechtigungen, konfigurierbare Selbstregistrierung, MFA, Mandantentrennung, Kontingente, Import und
Export sowie Englisch und Deutsch. Die Entwicklungsphasen legten nur die Reihenfolge der Umsetzung fest
([ADR 0004](adr/0004-release-scope.md), [roadmap.md](roadmap.md)).

---

[Index](index.md) · [English](../en/overview.md)
