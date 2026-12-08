# 02: Architecture

## Overview

```mermaid
flowchart TB
  subgraph Clients["MCP clients"]
    CC[Claude Code]
    CU[Cursor]
    CX[Codex CLI]
    HE[Hermes / personal agents]
  end

  subgraph Hub["FireGuild (server)"]
    MCP[MCP endpoint<br/>Streamable HTTP + OAuth 2.1]
    SK[Skills hub]
    MEM[Memory service]
    GW[Connector gateway]
    CM[Code Mode<br/>sandbox process]
    CUR[Curation and consolidation<br/>scheduled and event jobs]
    ING[Ingestion<br/>hooks and webhooks]
    UI[Web panel]
  end

  subgraph Data["Storage"]
    PG[(Postgres<br/>full-text search + pgvector)]
    GIT[(Skills git repository<br/>source of truth)]
  end

  subgraph External["The team's systems"]
    VCS[Git: GitHub, GitLab, Azure Repos]
    OUT[Other MCP servers and APIs]
  end

  CC & CU & CX & HE -->|MCP| MCP
  CC & CU & CX -->|lifecycle hooks| ING
  MCP --> SK & MEM & GW & CM
  CM --> GW
  GW --> OUT
  SK <--> GIT
  MEM <--> PG
  CUR <--> PG
  ING --> PG
  VCS -->|webhooks| ING
  UI --> PG
```

## Components

| Component | Responsibility | Depends on |
|---|---|---|
| MCP endpoint | One Streamable HTTP transport. Exposes tools and `skill://` resources. Checks the OAuth token and applies its scope | Auth |
| Skills hub | Catalog by layer (organization, team, project, person), proposals, publishing and versions | Git, Postgres |
| Memory service | Working, episodic and semantic memory, with hybrid search and context assembly | Postgres |
| Gateway | Connectors (remote MCP servers and OpenAPI APIs) exposed under a namespace, with per-person credentials, approval policies and audit | Auth, sealed secrets |
| Code Mode | Takes code from the agent and runs it in a separate process that can only reach the gateway's tools (D7) | Gateway |
| Ingestion | Receives agent hook events and git webhooks. Normalizes and stores them | Postgres |
| Curation and consolidation | Jobs that turn episodes into knowledge, deduplicate, check and create proposals | Postgres, the organization's language models (D13) |
| Web panel | Board, sessions, memory, skills, review queue and administration | Postgres |

## Main flows

### A. An agent uses a skill
1. The client connects to the endpoint and signs in with OAuth.
2. It calls the `skills_list` tool (the MCP Skills extension, `skills/list`, when the Go SDK supports it).
3. To use a skill, it reads the `SKILL.md` and its files through `resources/read` (or `skills_read`) and checks the SHA-256.
4. The hub records the use, which feeds curation and the panel.

### B. An agent proposes a skill
1. The agent calls `skills_propose` with the content.
2. The hub checks the format, looks for secrets and works out the risk.
3. If the risk is low and the policy allows it, it publishes to the personal layer. Otherwise it opens a proposal (a pull request on the skills repository's remote, or an item in the panel's queue).
4. Once approved, the skill is published and its digest changes. Clients see the new version on their next listing.

### C. Memory of a working day
1. During the day, the agent writes working notes (`working_note_append`), and the hooks send the session's events.
2. When a PR is merged, the webhook produces a summary of it, linked to the commit, the card and the author (episodic).
3. At night, consolidation turns episodes into semantic knowledge (decisions, gotchas, rules) as drafts, which go through curation (see 06).
4. The next day, `session_context` gives the agent what matters for that project.

## Stack

| Layer | Choice | Why |
|---|---|---|
| Server | Go | Single binary, official MCP Go SDK, the author's experience. *Decided (D4)* |
| Database | Postgres 17 with `pgvector` and built-in full-text search (`tsvector`, `unaccent`) | Text, vectors, filters and transactions in one place, on the official `pgvector/pgvector` image, without third-party extensions. Row-level security per organization (D16). *Decided (D5, D12)* |
| Skills | One git repository per organization, with Postgres as the index | Review by PR, history and export for free |
| Code Mode sandbox | goja (JavaScript in Go), started as a separate process (`fireguild sandbox`) per run | The agent's code never runs in the hub's process and has no file, network or process API. *Decided (D7)* |
| Panel | Server-rendered HTML (Go `html/template`) served by the same binary, own CSS and icons, live board over SSE | One artifact to deploy, strict CSP, no JavaScript build |
| Jobs | Queues in Postgres (`SKIP LOCKED`) | No extra dependency |
| Embeddings | OpenAI-compatible API (OpenAI, Azure OpenAI, Ollama, vLLM) | Light hub; to keep text in-house, point it at a local server. Each organization can have its own. *Decided (D6)* |
| Language models (summaries, extraction, contradictions) | Providers per organization: OpenAI, Claude, Gemini, OpenRouter, Ollama or any compatible server, with models in order of preference per task | Whoever pays chooses; cost counted per call, monthly budget, local-only option. *Decided (D13)* |
| Deployment | `docker compose` (hub and Postgres) and a Helm chart | Self-host in minutes |
| Observability | `/healthz`, `/readyz` and optional `/metrics` in the Prometheus format | *Decided (D18)* |

## Typical deployment: one VPS for the team

```
Internet ──HTTPS──> Caddy/Traefik (automatic TLS)
                       │
                       ├── fireguild      :8080  (MCP at /mcp, panel at /panel, hooks at /hooks, git webhooks at /webhooks)
                       │     └── fireguild sandbox (one process per Code Mode run, no files or network)
                       └── postgres       (persistent volume, internal network only)
```

- **One URL for the team:** `https://hub.yourcompany.com/mcp`. Each person adds that URL to their MCP client and signs in with OAuth on first use.
- **Each person's machine:** only the MCP configuration and, optionally, the coding agent's hooks, installed by `fireguild setup` (see 03, onboarding).
- **Sizing:** a 2 vCPU, 4 GB VPS serves a small team, as long as embeddings come from an API or a small local model.
- **One instance per database:** the hub takes a Postgres lock when it starts; a second hub on the same database refuses to start (D15).
- **Backup:** `fireguild backup` writes a `.tar.gz` with a `pg_dump` of the database, a `git bundle` of each skills repository (with the proposal branches), the proposal records and the audit log, with the server running. `fireguild restore` loads the database with `pg_restore` in a single transaction, always into an empty database (restoring never deletes data), and unpacks the files into a staging folder inside `data_dir`, swapping only at the end and keeping the previous files in `.before-restore-<time>` when `-force` is given. A skills repository with a git remote is a second copy. Before migrating, `serve` and `migrate` take a backup and check it restores.
- **One or many organizations:** the same server can host many organizations (multi-tenant), for example a consultancy with one hub per client.
