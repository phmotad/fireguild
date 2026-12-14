# 09: Roadmap

One version at a time, each usable on its own.

## v0.1: Skills hub

**Delivers:** a server on a VPS that serves the organization's skills to any MCP client, with reviewed proposals.

| Slice | Content | State |
|---|---|---|
| 1 | MCP endpoint, layered skills in a git repository, search, proposals as branches, static tokens, audit log | Done |
| 2 | Accounts in a database: accounts, organizations, members, teams, **projects**, grants, roles (11), scoped tokens with expiry, service accounts, project skill layer, review over MCP by the layer's maintainers | Done |
| 3 | OAuth 2.1 (built-in authorization server, PKCE, protected resource metadata) and `fireguild setup` for Claude Code, Cursor, Codex and Hermes, with the project detected from `git remote` | Done (Hermes came in v0.2) |
| 4 | Minimal panel: sign-in, skills catalog, proposal queue, members, projects and audit log | Done (with teams, tokens and the instance page) |
| 5 | Skills extension (`skills/list`, `skills/get`) when the SDK supports it, proposals as PRs (GitHub, GitLab, Azure Repos), backup and restore | Done, except the extension: go-sdk v1.9.0 only routes methods from the specification. Skills go through tools and `resources` |

**Done when:**
- A team of 3 uses the same skills from at least 3 different clients.
- A skill proposed by an agent is approved and shows up for the others with no manual step on their machines.
- An automatic cross-organization isolation test passes.

## v0.2: Working and semantic memory

- Postgres for everything (D5, D12): accounts move off SQLite, backup uses `pg_dump`, and `docker compose` brings up the hub and Postgres with `pgvector`.
- Memory, version and edge tables, with hybrid search (text, vector, graph and RRF) and filters. Embeddings through an API (D6).
- Memory tools and `session_context`.
- Claude Code hooks (first client), with secret redaction, session summaries and context at session start. `fireguild setup` for Hermes too.
- Write gate (06, level 1).
- First reference set and the `fireguild eval` command, with cases from feedback.
- Memory pages in the panel: browse, search, item, feedback, curation, review queue and evaluation.

**Done when:** the reference set has a measured hit@5; a decision recorded by one person shows up in another person's agent context the next day. *Reached:* hit@5 0.97 and MRR 0.91 with text only on the starting set (06); one person's decision shows up in another's `session_context` and search (`TestMemoryOverMCP`). Still to measure with a real embedding model and a real team's questions.

## v0.3: Episodic memory, consolidation and curation

- Language model providers and models per organization (D13): OpenAI, Claude, Gemini, OpenRouter, Ollama and compatible servers; models per task with fallback; sealed keys; budget, local-only and embeddings per organization; Models screen in the panel and `fireguild llm`.
- Distribution: a public multi-arch image at `ghcr.io/phmotad/fireguild` (CI publishes `edge` on each push to `main` and the version on each tag), CLI binaries in releases, a deploy compose file with the image and optional Ollama, the self-host guide.
- Git webhooks, with `pr_summary` on merge: GitHub, GitLab and Azure DevOps, a queue with retries, files from the provider's API, a summary by the organization's model or without one, the Git webhooks screen and `fireguild webhooks`.
- Daily consolidation: the previous day becomes drafts (`decision`, `gotcha`, `rule`, `fact`) through the `extract` model, with batches split by privacy, private suggestions the owner shares, runs logged with cost, Memory → Review in the panel and `fireguild consolidate`.
- Weekly curation (06, level 3): items about files removed, renamed or heavily changed by PRs go to review; archiving what nobody uses (undoable for 30 days); rules proposed from what shows up in 3 or more sessions or PRs; merges and contradictions through the `contradictions` model, without paying again for unchanged groups; proposals in Memory → Curation and `fireguild curate`. Left out: checks by symbol and against HEAD (files only, through webhooks) and promotion to a skill.
- Curation screen with batch approval: before and after diff, evidence, filters, batch approval and dismissal for low and medium risk, overdue proposals highlighted after 14 days, memory metrics and model cost per week. Left out: the team's weekly digest.

## v0.4: Gateway and Code Mode

| Slice | Content | State |
|---|---|---|
| 1 | Remote MCP connectors with an organization credential, tools turned on one by one, grants by project, team and person (11), `connector__tool` tools on the MCP endpoint, calls in the audit log, Connectors screen and `fireguild connectors` | Done |
| 2 | Each person's credential: OAuth with the remote MCP server ("Connect my account") or a personal key, kept sealed and refreshed by the hub | Done |
| 3 | OpenAPI connectors: the chosen operations become tools | Done |
| 4 | Policy per tool (allowed, approve, blocked), tool profiles and `tools_search` | Done |
| 5 | Local MCP (stdio) through `fireguild bridge`, which runs next to the hub and exposes it over HTTP | Done |
| 6 | Code Mode: a prototype to pick the runtime (D7), `code_run` and TypeScript definitions | Done |
| 7 | Cursor and Codex hooks | Done |

## v0.5: Team panel

FireGuild's own cards instead of integrating a tracker (D8), with a look inspired by Vibe Kanban (D9).

| Slice | Content | State |
|---|---|---|
| 1 | Own cards: columns per project, cards with a readable id (`APP-12`), assignee and labels, in the panel, the CLI (`fireguild cards`) and the MCP tools (`cards_list`, `card_get`, `card_create`, `card_update`), with the project's permissions | Done |
| 2 | Automatic links: branch `feat/APP-12-…` and PR (opened and merged) link to the card; `fireguild hook` sends the branch and the session inherits the card; the merge can move the card; warning for a branch without a card | Done |
| 3 | Session screen: timeline, visibility by organization and project (D14) and the "how others see me" view | Done |
| 4 | Live board: cards with branch, PR and active sessions, drag between columns, updates over SSE | Done |
| 5 | People screen: the week's sessions, PRs and cards, without ranking | Done |

## v0.9: Stability

Published first as 1.0.0 and 1.1.0 and renumbered 0.9.0 before anyone used it (D19).

What already works becomes reliable to run and to upgrade, and what the security spec (08) required and was still missing comes in. Decisions: one instance per database (D15), RLS (D16), signed releases (D17) and metrics (D18).

| Slice | Content | State |
|---|---|---|
| 1 | Missing security: `SECURITY.md` (private channel, deadlines), sign-in throttling (per account and per address, with growing waits and audit), `govulncheck` in CI, sign-in that returns to the address with its parameters (`?project=`), spec 08 consistent with D14 | Done |
| 2 | RLS in Postgres (D16): a per-organization policy on every table with `org`, an application role without `BYPASSRLS`, the organization set on each transaction, explicit paths for what crosses organizations; isolation tests run with RLS on | Done |
| 3 | Organization data: `fireguild export` (skills in git, memory in markdown and JSON, cards, sessions and audit in JSON) and erasure of a person on request (LGPD and GDPR: events, notes, sessions and accounts, with what is anonymized and the audit entry) | Done |
| 4 | Safe upgrades: before migrating, `serve` takes a backup and checks it restores (`-skip-backup` for whoever backs up elsewhere); `fireguild migrate -check` says what will run; one instance per database enforced by a lock (D15) | Done |
| 5 | Stable contract: versioning policy (what is API: MCP tools and their schemas, hooks, webhooks, CLI and configuration), tests that freeze the schemas and fail on an incompatible change, `CHANGELOG.md` and a deprecation rule | Done: [versioning](../versioning.md), `TestContract*` tests (also CLI, configuration, hooks, webhooks, routes and metrics) and the [CHANGELOG](../../CHANGELOG.md) |
| 6 | Observability (D18): optional, protected `/metrics` (requests, gateway calls, webhook and embedding queues, Code Mode, errors) and `/readyz` | Done: own package in the Prometheus format (no new dependency), required token, `/readyz` checks the database; guide in [self-host](../self-host.md#monitoring) |
| 7 | Delivery: Helm chart, releases and image signed with cosign keyless with SBOM (D17), and the operations guides (upgrading, backup and restore, rotating `FIREGUILD_SECRET_KEY`, monitoring) and security guide (hardening, what each role sees) | Done: chart in `deploy/helm/fireguild`, image and `SHA256SUMS` signed in CI with SBOM, `fireguild secrets rekey`, [operations](../operations.md) and [security](../security.md) guides |
| 8 | First release: final review of the specs (and the translation promised in D3), release checklist and the tag. Publishing the repository and the tag is up to the author | Done: specs and docs in English, README also in Portuguese ([README.pt-BR.md](../../README.pt-BR.md)), [release checklist](../release-checklist.md) |

## v0.9: Portuguese

The panel, the sign-in pages and the CLI in Brazilian Portuguese, with the language chosen by the browser (or the locale, for the CLI) and switched per person in the panel; guides and specs in Portuguese under `docs/pt-BR`. Names that must match the CLI and the docs (roles, kinds, tools, commands) stay in English.

## Until 1.0

Real use: teams running FireGuild in production, and what they learn turned into fixes to the contract while it can still change. 1.0.0 comes when the contract holds.

## After 1.0

- Several instances on one database (D15).
- CI status on the card and mirroring external trackers (Jira, Linear, Azure Boards, GitHub Issues).
- The MCP Skills extension, when the Go SDK routes it, and `fireguild skills sync`.
- An external OIDC provider for sign-in.
- Onboarding interview and personal profile skill; promoting memory to a skill; the team's weekly digest.
- Checks against the code by symbol; the structural map per repository.
