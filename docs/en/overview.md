# Overview

GoPensieve is a self-hosted store for ideas and concepts. AI agents capture, consolidate and update
ideas over the Model Context Protocol (MCP); people read everything, including the complete history,
in a read-only web interface.

## Why

Ideas, requirements and architecture decisions come up in conversations with ChatGPT, Claude and
other AI systems. A spontaneous idea often grows into a concept over several conversations and is
implemented later by another agent. Along the way, context, decisions and open questions get lost or
end up in unconnected Markdown files.

GoPensieve is a durable knowledge base shared by all AI clients. MCP clients find existing concepts,
create new ones, consolidate insights and report implementation progress. People follow the result
and every change in the browser.

## Principles

MCP-first, Git-native, local-first, human-readable, vendor-independent, self-hosted.

- MCP is the only way to write content. The web interface is read-only for content; sign-in,
  administration and the import of whole ideas stay interactive. Single documents are never edited
  in the browser.
- Personal and team workspaces are the tenant boundary. The same image serves individuals, teams and
  public instances.
- Every idea is its own Git repository with complete history.
- SQLite holds identities, permissions, technical state and the search index; content lives in Git.
- GoPensieve needs no AI of its own and no external AI service.
- One Go binary with embedded web interface and one data directory.
- The data stays readable and portable without GoPensieve (standard Git and Markdown).

## What GoPensieve is not

No issue tracker, project management suite, Git hosting service, general wiki or automatic executor
of agent instructions. The source code of the actual projects stays elsewhere: GoPensieve stores
concepts, not implementations. No real-time collaboration, vector database or LLM integration.

## Local-first and reachability

Local-first means **data sovereignty of the operator**, not localhost-only. Content, history,
identities and keys live only in the data directory of the instance, the core works without internet
access, and the data stays readable with standard tools. This also holds when the MCP endpoint is
reachable from the internet.

| Deployment                             | Usable MCP clients                                                                                   |
| -------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| Local or internal network only         | Local clients such as Claude Code, IDE agents, MCP Inspector                                         |
| Reachable over HTTPS from the internet | Additionally cloud clients such as claude.ai and ChatGPT connectors, whose servers call the instance |

With public reachability, the AI provider processes the transferred content under its own terms; the
stored data still stays with the operator.

## Scenarios

1. A user discusses an SSH access gateway with ChatGPT. The agent searches for related ideas, creates
   a concept if needed and stores a consolidated summary.
2. Later, Claude Code reads the concept, requirements, decisions and open questions over MCP, without
   the original conversation.
3. After the implementation, Claude Code reports progress with repository URL, commits, covered
   requirements, test results and open tasks.
4. The user follows the current state, the history and the diffs in the browser without changing
   anything by accident.
5. Another agent finds a related concept, links both and adds new insights without overwriting
   confirmed decisions.
6. A new user is invited, receives a private workspace, invites colleagues into a team workspace and
   authorizes an MCP client for that workspace only. Other workspaces stay invisible, also in search
   and history.

GoPensieve manages its own development: its concept was the first idea stored in it.

## Profiles

The same image supports three profiles; only the configuration differs (see
[operations.md](operations.md#profiles)).

| Profile  | Typical use                                                         |
| -------- | ------------------------------------------------------------------- |
| Personal | One person, registration disabled (default)                         |
| Team     | Shared team workspaces; people are invited                          |
| Public   | Open registration with email verification, quotas, abuse protection |

A publicly reachable instance never makes documents public.

## Release 1.0 scope

Release 1.0 is complete software, not a reduced preview: multiple users, workspaces, concept
permissions, configurable self-registration, MFA, tenant isolation, quotas, import and export, and
English and German. The development phases only defined the order of implementation
([ADR 0004](adr/0004-release-scope.md), [roadmap.md](roadmap.md)).

---

[Index](index.md) · [Deutsch](../de/overview.md)
