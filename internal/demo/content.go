package demo

import (
	"time"

	"gopensieve/internal/view"
)

const (
	wsPersonal = "019a8b2c-0000-7000-8000-0000000000a1"
	wsTeam     = "019a8b2c-0000-7000-8000-0000000000b2"
	wsResearch = "019a8b2c-0000-7000-8000-0000000000c3"
	wsGarden   = "019a8b2c-0000-7000-8000-0000000000d4"

	ideaSSH      = "019a8b2c-0000-7000-8000-000000000001"
	ideaPensieve = "019a8b2c-0000-7000-8000-000000000002"
	ideaFlags    = "019a8b2c-0000-7000-8000-000000000003"
	ideaNotes    = "019a8b2c-0000-7000-8000-000000000004"
	ideaRelease  = "019a8b2c-0000-7000-8000-000000000005"
	ideaChatOps  = "019a8b2c-0000-7000-8000-000000000006"
	ideaCost     = "019a8b2c-0000-7000-8000-000000000007"
	ideaVault    = "019a8b2c-0000-7000-8000-000000000008"
	ideaGarden   = "019a8b2c-0000-7000-8000-000000000009"
	ideaRAG      = "019a8b2c-0000-7000-8000-00000000000a"
)

const (
	h   = time.Hour
	day = 24 * time.Hour

	claude  = "Claude Code"
	chatgpt = "ChatGPT"
)

func (s *Source) build() {
	s.user = view.User{ID: "u2", Name: "Alex Morgan", Email: "alex@example.org", InstanceAdm: true, Locale: "", MFAEnabled: true}
	s.workspaces = []view.Workspace{
		{ID: wsPersonal, Name: "Personal", Type: "personal", Role: "owner", IdeaCount: 3, MemberCount: 1,
			Quota: view.Quota{Ideas: 3, MaxIdeas: 100, StorageBytes: 3 << 20, MaxStorage: 512 << 20}},
		{ID: wsTeam, Name: "Platform Team", Type: "team", Role: "admin", IdeaCount: 6, MemberCount: 5,
			Quota: view.Quota{Ideas: 6, MaxIdeas: 100, StorageBytes: 41 << 20, MaxStorage: 512 << 20}},
		{ID: wsResearch, Name: "Research Guild", Type: "team", Role: "viewer", IdeaCount: 1, MemberCount: 12,
			Quota: view.Quota{Ideas: 1, MaxIdeas: 50, StorageBytes: 1 << 20, MaxStorage: 256 << 20}},
		{ID: wsGarden, Name: "Garden Club", Type: "team", Role: "owner", IdeaCount: 0, MemberCount: 3,
			Quota: view.Quota{Ideas: 0, MaxIdeas: 100, StorageBytes: 0, MaxStorage: 512 << 20}},
	}

	s.addSSH()
	s.addPensieve()

	s.addIdea(wsTeam, view.IdeaSummary{ID: ideaFlags, Title: "Feature Flag Service", Slug: "feature-flag-service",
		Summary: "Self-hosted feature flags with gradual rollouts and an audit trail.", Status: view.StatusReady,
		Tags: []string{"platform", "delivery"}},
		[]relation{{"integrates_with", ideaRelease}},
		[]step{
			{ago: 21 * day, message: "Create idea", author: "Sam Rivera", client: chatgpt, changes: map[string]string{
				"idea.yaml": ideaYAML(ideaFlags, "Feature Flag Service", "ready"),
				"README.md": "# Feature Flag Service\n\nSelf-hosted feature flags with percentage rollouts, targeting rules and a full audit trail.\n\n## Goals\n\n- Decouple deployment from release\n- Kill switches for risky features\n- No per-seat pricing\n",
			}},
			{ago: 6 * day, message: "Add evaluation architecture", author: "Kim Bauer", client: claude, model: "claude-sonnet-5-5", changes: map[string]string{
				"architecture.md": "# Architecture\n\nFlags are evaluated locally in the SDK from a cached ruleset that is streamed via SSE.\n\n| Component | Responsibility |\n|---|---|\n| API | Rules, audit log |\n| Relay | Fan-out of ruleset updates |\n| SDK | Local evaluation, no network on the hot path |\n",
			}},
		})

	s.addIdea(wsTeam, view.IdeaSummary{ID: ideaRelease, Title: "Release Notes Generator", Slug: "release-notes-generator",
		Summary: "Turns merged MRs and conventional commits into readable release notes in EN and DE.", Status: view.StatusInDevelopment,
		Tags: []string{"delivery", "docs"}},
		nil,
		[]step{
			{ago: 15 * day, message: "Create idea", author: s.user.Name, client: claude, changes: map[string]string{
				"idea.yaml": ideaYAML(ideaRelease, "Release Notes Generator", "in_development"),
				"README.md": "# Release Notes Generator\n\nCollects merged merge requests since the last tag, groups them by type and renders release notes in English and German.\n",
			}},
			{ago: 2 * day, message: "Report progress: grouping and templates", author: s.user.Name, client: claude, model: "claude-opus-5-5", changes: map[string]string{
				"progress/2026-12-03-grouping.md": "---\nschema_version: 1\nid: P-2026-12-03\ndate: 2026-12-03\nsummary: Grouping by conventional commit type and DE/EN templates implemented.\nevidence:\n  - type: verified\n    ref: https://gitlab.example.org/platform/relnotes/-/pipelines/4711\n    note: CI pipeline green, 42 tests\n  - type: claimed\n    ref: manual check\n    note: Output reviewed for two sample releases\nremaining:\n  - Breaking-change detection\n---\n\n## Done\n\n- Grouping by `feat`, `fix`, `perf`, `docs`\n- Templates for EN and DE\n",
			}},
		})

	s.addIdea(wsTeam, view.IdeaSummary{ID: ideaCost, Title: "Cloud Cost Guardrails", Slug: "cloud-cost-guardrails",
		Summary: "Budgets per team with alerts before the invoice arrives.", Status: view.StatusIdea,
		Tags: []string{"finops", "platform"}},
		nil,
		[]step{{ago: 9 * h, message: "Create idea", author: "Jo Lindqvist", client: chatgpt, changes: map[string]string{
			"idea.yaml": ideaYAML(ideaCost, "Cloud Cost Guardrails", "idea"),
			"README.md": "# Cloud Cost Guardrails\n\nDaily cost import per project, budgets per team and alerts at 50/80/100 % forecast.\n\nOpen: Do we need showback or real chargeback?\n",
		}}})

	s.addIdea(wsTeam, view.IdeaSummary{ID: ideaVault, Title: "Secrets Rotation Runbook", Slug: "secrets-rotation-runbook",
		Summary: "Automated rotation for database and API credentials. Restricted to the security group.", Status: view.StatusOnHold,
		Tags: []string{"security"}, Restricted: true},
		[]relation{{"related", ideaSSH}},
		[]step{{ago: 34 * day, message: "Create idea", author: "Sam Rivera", client: claude, changes: map[string]string{
			"idea.yaml": ideaYAML(ideaVault, "Secrets Rotation Runbook", "on_hold"),
			"README.md": "# Secrets Rotation Runbook\n\nOn hold until the SSH Access Gateway provides short-lived credentials.\n",
		}}})

	s.addIdea(wsTeam, view.IdeaSummary{ID: ideaChatOps, Title: "ChatOps Deploy Bot", Slug: "chatops-deploy-bot",
		Summary: "Deployments triggered from chat. Superseded by the delivery pipeline.", Status: view.StatusArchived,
		Tags: []string{"delivery"}},
		nil,
		[]step{{ago: 80 * day, message: "Create idea", author: "Sam Rivera", client: chatgpt, changes: map[string]string{
			"idea.yaml": ideaYAML(ideaChatOps, "ChatOps Deploy Bot", "archived"),
			"README.md": "# ChatOps Deploy Bot\n\nArchived: deployments now run through the delivery pipeline.\n",
		}}})

	s.addIdea(wsPersonal, view.IdeaSummary{ID: ideaNotes, Title: "Offline-first Notes Sync", Slug: "offline-first-notes-sync",
		Summary: "CRDT-based note sync between laptop and phone without a cloud account.", Status: view.StatusIdea,
		Tags: []string{"crdt", "mobile"}},
		nil,
		[]step{{ago: 4 * day, message: "Create idea", author: s.user.Name, client: chatgpt, changes: map[string]string{
			"idea.yaml": ideaYAML(ideaNotes, "Offline-first Notes Sync", "idea"),
			"README.md": "# Offline-first Notes Sync\n\nSync Markdown notes peer-to-peer over the local network using CRDTs.\n\n- [ ] Compare Automerge and Yjs\n- [ ] Pairing via QR code\n",
		}}})

	s.addIdea(wsPersonal, view.IdeaSummary{ID: ideaGarden, Title: "Gartenbewässerung mit Bodensensoren", Slug: "gartenbewaesserung",
		Summary: "Bewässerung nach Bodenfeuchte und Wettervorhersage statt nach Zeitplan.", Status: view.StatusDiscarded,
		Tags: []string{"iot", "home"}},
		nil,
		[]step{{ago: 60 * day, message: "Idee angelegt", author: s.user.Name, client: chatgpt, changes: map[string]string{
			"idea.yaml": ideaYAML(ideaGarden, "Gartenbewässerung mit Bodensensoren", "discarded"),
			"README.md": "# Gartenbewässerung mit Bodensensoren\n\nVerworfen: Fertige Systeme decken den Bedarf ab.\n",
		}}})

	s.addIdea(wsResearch, view.IdeaSummary{ID: ideaRAG, Title: "Evaluating Retrieval for Internal Docs", Slug: "retrieval-evaluation",
		Summary: "Benchmark of keyword, trigram and embedding search on our documentation.", Status: view.StatusConcept,
		Tags: []string{"search", "research"}},
		nil,
		[]step{{ago: 11 * day, message: "Create idea", author: "Dana Kowalski", client: claude, changes: map[string]string{
			"idea.yaml": ideaYAML(ideaRAG, "Evaluating Retrieval for Internal Docs", "concept"),
			"README.md": "# Evaluating Retrieval for Internal Docs\n\nCompare BM25, trigram and embedding search on 2,000 internal pages with 150 labelled queries.\n",
		}}})
}

func ideaYAML(id, title, status string) string {
	return "schema_version: 1\nid: " + id + "\ntitle: " + title + "\nstatus: " + status + "\n"
}

func (s *Source) addSSH() {
	readme1 := `# SSH Access Gateway

Centralised, audited SSH access to customer servers without distributing personal keys.

## Problem

Today every engineer has their public key on dozens of customer servers. Offboarding means
touching every server, and nobody knows who accessed what.

## Goals

- One place to grant and revoke access
- Short-lived certificates instead of static keys
- Session recording for compliance
`
	readme2 := readme1 + `
## Scope

The gateway handles interactive SSH and SCP/SFTP. Database tunnels are out of scope for
the first release; see [requirements](requirements.md#out-of-scope).
`
	reqs1 := `# Requirements

## R-0001 Certificate-based login

Users authenticate with SSO and receive an SSH certificate valid for at most 8 hours.

## R-0002 Revocation

Removing a user from a group revokes access within one minute.

## R-0003 Audit log

Every session start and end is logged with user, target and duration.

## Out of scope

- Database tunnels
- Windows RDP
`
	reqs2 := `# Requirements

## R-0001 Certificate-based login

Users authenticate with SSO and receive an SSH certificate valid for at most 8 hours.
Certificates are bound to the user's group memberships at issue time.

## R-0002 Revocation

Removing a user from a group revokes access within one minute, including open sessions.

## R-0003 Audit log

Every session start and end is logged with user, target, source IP and duration.

## R-0004 Session recording

Interactive sessions are recorded and retained for 90 days.

## Out of scope

- Database tunnels
- Windows RDP
`
	arch := "# Architecture\n\n```mermaid\nflowchart LR\n  U[Engineer] -->|SSO| CA[Certificate Authority]\n  U -->|ssh| G[Gateway]\n  G --> S[(Customer servers)]\n```\n\nThe gateway terminates SSH, checks the certificate and opens a new connection to the target with a\nshort-lived host-specific key. Recordings are written as asciicast v2 files.\n\n## Components\n\n| Component | Technology | Notes |\n|---|---|---|\n| CA | Go, `x/crypto/ssh` | Signs user certificates, 8 h TTL |\n| Gateway | Go | Proxy, policy check, recording |\n| Store | PostgreSQL | Grants, audit log |\n\n> Recordings may contain secrets typed into the terminal. They are encrypted at rest.\n"
	security := "# Security\n\n- Certificates expire after 8 hours; no refresh without SSO.\n- The CA key lives in an HSM; the gateway never sees it.\n- Recordings are encrypted with a per-customer key.\n- Break-glass access requires two approvers and is alerted.\n"
	d1 := `---
schema_version: 1
id: D-0001
title: SSH certificates instead of static keys
status: accepted
date: 2026-11-20
decided_by: Alex Morgan (confirmed in chat, 2026-11-20)
supersedes: null
sources:
  - https://man.openbsd.org/ssh-keygen#CERTIFICATES
---

## Context

Static keys cannot be revoked centrally and do not expire.

## Decision

The gateway issues OpenSSH user certificates with a TTL of 8 hours after SSO login.

## Consequences

Customer servers need ` + "`TrustedUserCAKeys`" + ` once; afterwards no per-user configuration.
`
	d2 := `---
schema_version: 1
id: D-0002
title: Record sessions as asciicast v2
status: proposed
date: 2026-12-04
decided_by: null
supersedes: null
sources:
  - https://docs.asciinema.org/manual/asciicast/v2/
---

## Context

Compliance requires session recordings that can be replayed in a browser.

## Proposal

Store recordings as asciicast v2 and replay them in the web UI.
`
	q1 := `---
schema_version: 1
id: Q-0001
title: Which SSO provider do we support first?
status: open
raised_at: 2026-11-21
---

Keycloak is used internally, but two customers require Entra ID.
`
	q2 := `---
schema_version: 1
id: Q-0002
title: Do customers accept a central gateway in the data path?
status: open
raised_at: 2026-12-02
---

Some contracts forbid third-party systems between us and the customer network.
`
	q3 := `---
schema_version: 1
id: Q-0003
title: How long must recordings be kept?
status: answered
raised_at: 2026-11-22
resolved_at: 2026-11-28
resolution: 90 days, confirmed by the compliance team; see R-0004.
---

Legal requirements differ per customer.
`
	p1 := `---
schema_version: 1
id: P-2026-12-04
date: 2026-12-04
summary: Prototype of the certificate authority and gateway proxy is working end to end.
repository: https://gitlab.example.org/platform/ssh-gateway
commits:
  - 3f9c2e1
  - a71d004
requirements: [R-0001, R-0003]
evidence:
  - type: verified
    ref: https://gitlab.example.org/platform/ssh-gateway/-/pipelines/1289
    note: 37 tests passed, including certificate expiry
  - type: claimed
    ref: manual test against staging server
    note: Login and audit entry observed
remaining:
  - R-0002 revocation of open sessions
  - R-0004 session recording
---

## Done

- CA issues certificates after SSO login (R-0001)
- Gateway proxies sessions and writes audit entries (R-0003)

## Not yet done

- Revocation of open sessions
- Recording
`

	s.addIdea(wsTeam, view.IdeaSummary{ID: ideaSSH, Title: "SSH Access Gateway", Slug: "ssh-access-gateway",
		Summary: "Centralised, audited SSH access to customer servers with short-lived certificates.",
		Status:  view.StatusInDevelopment, Tags: []string{"ssh", "security", "infrastructure"}},
		[]relation{{"depends_on", ideaFlags}},
		[]step{
			{ago: 15 * day, message: "Create idea from chat about customer server access", author: s.user.Name, client: chatgpt, model: "gpt-5", changes: map[string]string{
				"idea.yaml": ideaYAML(ideaSSH, "SSH Access Gateway", "idea"),
				"README.md": readme1,
			}},
			{ago: 14 * day, message: "Add requirements and first decision", author: s.user.Name, client: chatgpt, changes: map[string]string{
				"requirements.md":                    reqs1,
				"decisions/0001-ssh-certificates.md": d1,
				"questions/0001-sso-provider.md":     q1,
				"questions/0003-retention.md":        q3,
				"idea.yaml":                          ideaYAML(ideaSSH, "SSH Access Gateway", "concept"),
			}},
			{ago: 9 * day, message: "Describe architecture and security model", author: "Kim Bauer", client: claude, model: "claude-opus-5-5", changes: map[string]string{
				"architecture.md": arch,
				"security.md":     security,
				"README.md":       readme2,
			}},
			{ago: 3 * day, message: "Tighten requirements after compliance review", author: s.user.Name, client: claude, model: "claude-opus-5-5", changes: map[string]string{
				"requirements.md":             reqs2,
				"questions/0002-data-path.md": q2,
				"idea.yaml":                   ideaYAML(ideaSSH, "SSH Access Gateway", "in_development"),
			}},
			{ago: 5 * h, message: "Report progress: CA and proxy prototype", author: s.user.Name, client: claude, model: "claude-opus-5-5", changes: map[string]string{
				"progress/2026-12-04-prototype.md":    p1,
				"decisions/0002-session-recording.md": d2,
			}},
		})
}

func (s *Source) addPensieve() {
	readme := `# GoPensieve

Selbst gehosteter, MCP-nativer Ideen- und Konzeptspeicher. Jede Idee ist ein eigenes Git-Repository;
KI-Agenten schreiben über MCP, Menschen lesen im Browser.

## Leitprinzipien

- MCP-first, Git-native, local-first
- Webinterface für Inhalte read-only
- Englisch und Deutsch ab Release 1.0
`
	readme2 := readme + `
## Stand

Konzept Version 1.2 ist abgestimmt, siehe [Entscheidungen](decisions/0001-release-scope.md).
`
	d1 := `---
schema_version: 1
id: D-0001
title: Release-1.0-Scope statt reduzierter Vorabversion
status: accepted
date: 2026-12-05
decided_by: Alex Morgan (im Chat bestätigt, 2026-12-05)
supersedes: null
---

## Kontext

Ein implementierender Agent könnte eine Aufteilung in Stufen als Rechtfertigung nutzen, Anforderungen wegzulassen.

## Entscheidung

Es gibt nur einen verbindlichen Release-1.0-Scope. Phasen legen nur die Reihenfolge fest.
`
	q1 := `---
schema_version: 1
id: Q-0001
title: Import über Weboberfläche oder CLI?
status: open
raised_at: 2026-12-05
---

Der Import ganzer Ideen wäre die einzige fachliche Schreibfunktion im Web.
`
	s.addIdea(wsPersonal, view.IdeaSummary{ID: ideaPensieve, Title: "GoPensieve", Slug: "gopensieve",
		Summary: "MCP-nativer Ideen- und Konzeptspeicher mit Git-Historie und Weboberfläche.",
		Status:  view.StatusConcept, Tags: []string{"mcp", "git", "knowledge"}},
		[]relation{},
		[]step{
			{ago: 2 * day, message: "Konzept 1.1 übernommen", author: s.user.Name, client: chatgpt, changes: map[string]string{
				"idea.yaml": ideaYAML(ideaPensieve, "GoPensieve", "concept"),
				"README.md": readme,
			}},
			{ago: 40 * time.Minute, message: "Konzept 1.2: Release-1.0-Scope, Zweisprachigkeit", author: s.user.Name, client: claude, model: "claude-opus-5-5", changes: map[string]string{
				"README.md":                       readme2,
				"decisions/0001-release-scope.md": d1,
				"questions/0001-import.md":        q1,
			}},
		})
}
