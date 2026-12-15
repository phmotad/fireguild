# FireGuild

**English** · [Português](README.pt-BR.md) (guides and specs in Portuguese: [docs/pt-BR](docs/pt-BR))

**One MCP endpoint per organization: shared skills, team memory and the agents' work visible to the team.**

A personal open source project. It belongs to no company and is not derived from any company's product.

> Status: **beta**, 0.9.0. Not used in production by any team yet: try it, and expect the contract to still change before 1.0 ([versioning](docs/versioning.md)). What is there: skills, team memory, panel, language models, connectors, cards, RLS isolation, metrics, Helm chart and signed releases; interface and docs also in Portuguese. License: [MIT](LICENSE). What changes in each version is in the [CHANGELOG](CHANGELOG.md), and how versions and the contract work, in [docs/versioning.md](docs/versioning.md). Found a vulnerability? See [SECURITY.md](SECURITY.md), never a public issue. Server in Go, public image at `ghcr.io/phmotad/fireguild`.

**Why it exists, what it is for and what it solves:** [docs/why-fireguild.md](docs/why-fireguild.md). **Run it on your server:** [docs/self-host.md](docs/self-host.md). **Run it in production** (Helm, signatures, upgrades, backup, key rotation): [docs/operations.md](docs/operations.md). **Harden it and learn what each role sees:** [docs/security.md](docs/security.md).

## Up in 5 commands

```sh
mkdir fireguild && cd fireguild
for f in docker-compose.yml Caddyfile .env.example; do curl -fsSLO https://raw.githubusercontent.com/phmotad/fireguild/main/deploy/$f; done
cp .env.example .env            # domain, Postgres password and master key (openssl rand -hex 32)
docker compose up -d            # FireGuild + Postgres/pgvector + Caddy with HTTPS
docker compose exec fireguild fireguild init -user you -name "Your Name"
```

Then `docker compose exec fireguild fireguild users invite -user you` prints the link to set your password and sign in to the panel. Open models on the same server: `docker compose --profile ollama up -d`. The full walkthrough, with backup, upgrades and common problems, is in [docs/self-host.md](docs/self-host.md). On Kubernetes, use the Helm chart in [deploy/helm/fireguild](deploy/helm/fireguild) ([operations](docs/operations.md#installing-on-kubernetes-helm)).

## The problem

Teams that use coding agents (Claude Code, Cursor, Codex) and personal agents (Hermes, OpenClaw) run into four problems:

- **Scattered skills.** Each person has a copy on their own machine, in different versions. Nobody knows which one is right.
- **Isolated memory.** What one agent learns stays in one person's session or machine. A colleague's agent repeats the same mistake the next day.
- **Duplicated integrations.** Each person sets up their own MCP servers, with their own credentials and no audit trail.
- **Invisible work.** The team does not see what the agents are doing, on which card, with what result.

## What it does

A server the organization hosts itself:

1. **Skills hub.** Serves skills over MCP, through tools and `skill://` resources (the official Skills extension comes when the Go SDK supports it). Agents can *propose* skills, and publishing goes through review.
2. **Team memory.** Short-term working memory and long-term memory with hybrid search (BM25 + vector + RRF, plus a light graph). With automatic consolidation and curation with human review.
3. **Gateway.** A single MCP endpoint with OAuth 2.1 that gathers the organization's connectors. Optional Code Mode, in a sandbox.
4. **Team panel.** The hub's own cards linked to branches, PRs and agent sessions, with session timelines and visibility chosen by the team.

## Specification

| # | Document | Topic |
|---|---|---|
| 01 | [Vision and scope](docs/spec/01-vision-and-scope.md) | Problem, principles, audience, non-goals |
| 02 | [Architecture](docs/spec/02-architecture.md) | Components, flows, stack |
| 03 | [Skills hub](docs/spec/03-skills-hub.md) | Tools, proposals, layers, onboarding |
| 04 | [Gateway, auth and Code Mode](docs/spec/04-gateway-auth-code-mode.md) | OAuth 2.1, multi-tenancy, connectors, sandbox |
| 05 | [Memory](docs/spec/05-memory.md) | Layers, data model, ingestion, hybrid search |
| 06 | [Curation](docs/spec/06-curation.md) | Write gate, lifecycle, curator agent, review queue |
| 07 | [Team panel](docs/spec/07-team-panel.md) | Cards, board, sessions, privacy |
| 08 | [Security and privacy](docs/spec/08-security-and-privacy.md) | Threat model and controls |
| 09 | [Roadmap](docs/spec/09-roadmap.md) | Versions v0.1 to v1.0 and what comes after |
| 10 | [Decisions](docs/spec/10-decisions.md) | What was decided and why |
| 11 | [Projects and permissions](docs/spec/11-projects-and-permissions.md) | Superadmin, roles, projects, grants, tokens and service accounts |

## Where it runs

FireGuild is a **server**. The organization runs it on a VPS or its own server (`docker compose up` with the public image: hub + Postgres + Caddy, or the Helm chart), and the whole team connects to its URL. Each person signs in with their own account, and every agent talks to the same endpoint.

All three memory layers live on the server: working (short term, per person), episodic and semantic (long term, the team's). It depends on no local memory engine. See [05-memory.md](docs/spec/05-memory.md).

[FireMemory](https://github.com/phmotad/firememory), by the same author, is a separate, independent project: one person's local memory, kept in a `.fbrain` file.

## Features

- **MCP endpoint** (`/mcp`, Streamable HTTP) serving many organizations, isolated in the application and by Row-Level Security in Postgres.
- **Accounts and permissions:** **superadmin**, organizations, members with roles (`owner`, `admin`, `member`, `guest`), teams, **projects** with repositories and grants, service accounts and tokens with scopes, expiry and an optional bound project ([11](docs/spec/11-projects-and-permissions.md)).
- **Skills** in layers org → team → project → person in a git repository, with BM25 search. Agents propose skills (each proposal is a branch; approving merges it), reviewed by whoever maintains the layer. With a remote on GitHub, GitLab or Azure Repos, proposals become PRs and what is merged on the forge comes back on its own.
- **Built-in OAuth 2.1:** the agent opens the browser on first use, the person signs in and consents ([04](docs/spec/04-gateway-auth-code-mode.md)). Sign-in throttling per account and per address.
- **`fireguild setup`** configures Claude Code, Cursor, Codex and Hermes on the developer's machine, and optionally the Claude Code, Cursor and Codex hooks.
- **Team memory:** working notes, decisions, gotchas, rules and facts, with versions, secret redaction and hybrid search (text, vector and graph, fused with RRF). Embeddings through any OpenAI-compatible API. Agents use it through `session_context`, `memory_search`, `memory_record`, `working_note_append` and others ([05](docs/spec/05-memory.md)). With the **hooks**, the hub records the session's events, already without secrets, and a private summary at the end; each session starts with the project's context.
- **Language models:** each organization picks its providers (OpenAI, Claude, Gemini, OpenRouter, Ollama with Llama or Qwen, or any compatible server) and the models for each task, in order, on the **Models** screen or with `fireguild llm`. Keys sealed with `FIREGUILD_SECRET_KEY`, redaction before text leaves, a monthly budget and a local-only option (D13).
- **Daily consolidation:** every night the organization's model reads the previous day's working notes, sessions and PRs and proposes decisions, gotchas, rules and facts as drafts. What comes from a person's private notes is shown to them first, and they decide whether to share it.
- **Weekly curation:** items about files PRs removed or changed heavily go to review, unused low-confidence items are archived (with undo), rules are proposed from what the team keeps running into, and the model merges duplicates and points out contradictions without picking a winner. Curators decide in Memory → Curation, with a diff per proposal and batch approval ([06](docs/spec/06-curation.md)).
- **Git webhooks:** when a PR is merged on GitHub, GitLab or Azure DevOps, the hub writes a summary (`pr_summary`) to the repository's project memory, linked to the files, the commit and the card.
- **Cards:** each project has its own cards (`APP-12`), in columns, with assignee and labels, on the **Cards** screen, with `fireguild cards` and through the `cards_*` tools. Branches, PRs and agent sessions that name the card link to it on their own, and the merge moves it to Done. A live board with drag and drop. **Sessions** shows each agent session's timeline with the visibility the organization and project chose, and **People** shows each person's week, without ranking ([07](docs/spec/07-team-panel.md)).
- **Connectors:** remote MCP servers and OpenAPI-described HTTP APIs, with tools turned on one by one and granted to projects, teams or people. Calls use each person's account or the organization's credential, always sealed and never the agent's token; tools that change are held; tools that write ask the person first; every call is logged. Local stdio servers come in through `fireguild bridge`. With **Code Mode** (`FIREGUILD_CODE_MODE=true`), the agent writes TypeScript that chains tools in a sandbox (`code_run`) and gets only the result ([04](docs/spec/04-gateway-auth-code-mode.md)).
- **Panel** at `/panel/`: overview, cards, sessions, people, skills and proposals, memory (search, review, curation, evaluation), projects, teams, members, tokens, connectors, models, git webhooks and the audit log, each with the permissions of [11](docs/spec/11-projects-and-permissions.md). Own CSS and icons, strict CSP.
- **Measured search:** a **reference set** of real questions and the items that should answer them; `fireguild eval run -org acme` measures hit@5 and MRR and compares with the previous run.
- **Operations:** backup and restore with the server running, a verified backup before each migration, `fireguild migrate -check`, one instance per database, `fireguild export` and `fireguild users erase` (LGPD, GDPR), `fireguild secrets rekey`, `/readyz` and optional `/metrics`, a Helm chart, and images and releases signed with cosign keyless, with SBOM ([operations](docs/operations.md)).

## Building from source

To develop or test without Docker for the hub, it needs Postgres 17 with `pgvector`:

```sh
docker run -d --name fireguild-pg -p 127.0.0.1:5432:5432 \
  -e POSTGRES_USER=fireguild -e POSTGRES_PASSWORD=fireguild pgvector/pgvector:pg17
export FIREGUILD_DATABASE_URL='postgres://fireguild:fireguild@127.0.0.1:5432/fireguild?sslmode=disable'
```

```sh
go build -o fireguild ./cmd/fireguild
./fireguild init -user paulo -name "Paulo"            # first superadmin
./fireguild orgs add -org acme -name Acme -owner paulo
./fireguild users add -user ana -name Ana
./fireguild members set -org acme -user ana -role member
./fireguild teams add -org acme -team backend
./fireguild teams member -org acme -team backend -user ana -role maintainer
./fireguild projects add -org acme -project site -repo git@github.com:acme/site.git -visibility private
./fireguild projects grant -org acme -project site -subject team:backend -role maintainer
./fireguild users invite -user paulo                 # link to set your password
./fireguild serve                                    # panel at http://localhost:8080/panel/
```

Behind a proxy, set `public_url` (or `FIREGUILD_PUBLIC_URL=https://guild.example.com`) so the OAuth issuer and resource use the public address. `fireguild help` lists every command. On a VPS, use [deploy/](deploy) with the public image ([docs/self-host.md](docs/self-host.md)) and administer with `docker compose exec fireguild fireguild <command>`.

## Connecting an agent

On the developer's machine, inside the repository:

```sh
fireguild setup -server https://guild.example.com              # Claude Code and Cursor
fireguild setup -server https://guild.example.com -clients codex -project site
fireguild setup -server https://guild.example.com -dry-run     # only shows
fireguild setup -server https://guild.example.com -clients claude-code,cursor,codex -hooks   # with hooks
fireguild setup -server https://guild.example.com -clients hermes -project site # Hermes
```

Hooks and Hermes do not sign in through the browser: they read the token from `$FIREGUILD_TOKEN`. Create one in the panel (Tokens) with `memory:write` and set the variable in your shell profile (or in `~/.hermes/.env`). Hooks live in personal files, outside git: `.claude/settings.local.json` in the project, `~/.cursor/hooks.json` and `~/.codex/hooks.json`. The last two serve every folder: the project comes from each folder's `git remote`.

Setup writes the endpoint and the `Fireguild-Repo` header (from `git remote`); the hub finds the project by its repository. No token goes into a file: the agent signs in with OAuth on first use. For hooks, CI or clients without OAuth, create a token (`fireguild tokens new -org acme -user ana -name ci -ttl 90d`) and use `-token-env FIREGUILD_TOKEN`, which makes the configuration read the token from the variable.

Without setup: endpoint `https://<host>/mcp`, OAuth or `Authorization: Bearer <token>`, and `Fireguild-Project: <slug>` or `Fireguild-Repo: <url>` to pick the project. A token created with `-project` is already bound to it.

| Tool | Does | Scope |
|---|---|---|
| `whoami` | Your role, teams, projects, scopes and the session's project | — |
| `projects_list` | Projects you can use, with your role and the repositories | — |
| `skills_list` | The skills that apply to you, already resolved across layers | `skills:read` |
| `skills_search` | The most relevant skills for a task | `skills:read` |
| `skills_read` | A skill file by its `skill://` URI; on `SKILL.md` it returns the manifest | `skills:read` |
| `skills_propose` | A new skill or a new version; low risk in the personal layer publishes right away | `skills:propose` |
| `skills_remove` | Proposes removing a published skill, reviewed like any other proposal | `skills:propose` |
| `skills_proposals` | Your proposals and the ones you can review | — |
| `skills_review` | Approves or rejects a proposal in a layer you may review, your own included | `skills:review` |

Memory, card and connector tools are listed in [05](docs/spec/05-memory.md), [07](docs/spec/07-team-panel.md) and [04](docs/spec/04-gateway-auth-code-mode.md). A personal token's default has every scope except `skills:review` and `admin`. Reviewing requires asking for `skills:review` when creating the token, on purpose: giving an agent the power to publish skills is an explicit decision.

Starter skills are in [examples/skills](examples/skills).

### Skills in a GitHub, GitLab or Azure Repos repository

In `fireguild.yaml` (example in [examples/fireguild.yaml](examples/fireguild.yaml)):

```yaml
remotes:
  acme:
    provider: github            # github | gitlab | azure
    url: https://github.com/acme/skills.git
    token_env: FIREGUILD_ACME_GIT_TOKEN
```

The token needs to write to the repository and to PRs. On startup the hub links the local repository to the remote; if the histories diverge, it warns you and you decide with `fireguild remote attach -org acme -adopt`. Whoever can merge on the forge also publishes skills: use `CODEOWNERS` and required reviews there. Details in [03](docs/spec/03-skills-hub.md).

### Backup

```sh
fireguild backup -out /backups/fireguild-$(date +%F).tar.gz     # with the server running
fireguild restore -in /backups/fireguild-2026-12-06.tar.gz        # with the server stopped
```

Backup includes a `pg_dump` of the database, so `pg_dump` and `pg_restore` must be installed (the Docker image has them). Restore only writes to an **empty** database: create a new one, or drop and recreate the old one, and point `database_url` at it. The file has password and token hashes: keep it as a secret. More in [operations](docs/operations.md#backup-and-restore).

### Tests

Tests use a real Postgres, with a new database per test:

```sh
docker run -d --name fireguild-pg -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=fireguild -e POSTGRES_PASSWORD=fireguild pgvector/pgvector:pg17
export FIREGUILD_TEST_DATABASE_URL='postgres://fireguild:fireguild@127.0.0.1:55432/fireguild?sslmode=disable'
export FIREGUILD_TEST_PG_CONTAINER=fireguild-pg   # only if pg_dump is not installed
go test ./...
```
