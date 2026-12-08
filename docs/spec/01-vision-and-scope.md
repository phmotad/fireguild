# 01: Vision and scope

## Vision

A team that works with agents needs **a single source** for how it works (skills), what it already knows (memory) and what is going on (panel). That source is reachable through a single MCP endpoint, by any compatible agent.

## Audience

| Audience | What they get |
|---|---|
| Development teams of 3 to 50 people using coding agents | Shared skills and memory, PR review with context |
| Tech leads | Visibility into what the agents do, standards applied consistently |
| People with personal agents (Hermes, OpenClaw and other MCP clients) | The organization's skills and memory from their own agent |
| Consultancies and software houses | One hub per client (multi-tenant), with the house standards |

## Principles

1. **Open standards first.** MCP, the Skills extension, the Agent Skills format (`SKILL.md`) and OAuth 2.1. No proprietary integration per agent.
2. **Propose, don't publish directly.** Agents propose skills and memory changes. Publishing follows a risk policy and, when needed, human review.
3. **Nothing is really deleted.** Everything is versioned, and archiving can be undone. The one exception is erasing a person on request (LGPD, GDPR), which is recorded in the audit log.
4. **Everything has a source.** Every memory item and skill knows who created it, where it came from and when it was last verified.
5. **Layers without overrides.** Organization → team → person. A person can add, but cannot turn off rules marked as required.
6. **Connect, don't replace.** The hub links to the git the team already uses, and keeps its own cards only for what agents need (D8).
7. **Observe before orchestrating.** Up to v1, the hub shows what agents do. It does not start or control agents.
8. **A team server, easy to self-host.** The hub runs on a VPS or an organization's server, and the team connects by URL. One `docker compose up` (hub and Postgres) brings everything up, and a reverse proxy (Caddy or Traefik) takes care of HTTPS. Nothing has to be installed on each person's machine besides the MCP configuration and the hooks.

## Non-goals (up to v1.0)

- Being a full issue tracker or a git system.
- Being an agent or running coding agents. The hub serves agents; it is not one.
- Being an IDE.
- Working offline on each person's machine. The hub is a network service; whoever needs local memory uses another tool.
- Indexing the whole source code for RAG. Agents read the code live, and memory keeps knowledge *about* the code (see 05).

## How we know it worked

| Measure | v1.0 target |
|---|---|
| Time for a new team to have skills and memory working | Under 30 minutes |
| Duplicated or diverging skills between team members | Zero (one source) |
| Score on the memory's reference question set (see 06) | Measured and growing with each version |
| Memory items with a traceable source | 100% |
| MCP clients tested | Claude Code, Cursor, Codex CLI, Hermes, a generic client |
