# Why FireGuild exists

## The setting

In 2026, almost every software team works with agents: Claude Code, Cursor and Codex in the editor, and personal agents like Hermes outside it. Each person has their own, set up their own way, on their own machine.

For one person on their own, that works very well. For a **team**, problems show up that none of these agents solve, because they were all built for one person:

| Problem | How it shows up day to day |
|---|---|
| **Scattered skills** | The "how we deploy" skill exists in five versions, one on each machine. The new person has none. When the process changes, nobody knows whom to update. |
| **Isolated memory** | Ana's agent finds out on Tuesday that the payments service needs a specific header. On Wednesday, Bruno's agent gets the same thing wrong. What one agent learns dies in a session or on one person's machine. |
| **Decisions that get lost** | "Why do we use a queue here instead of a direct call?" The decision was made in an agent session two months ago. It is nowhere. |
| **Duplicated integrations** | Each person sets up their own MCP servers, with their own credentials, without an audit trail. Whoever left the team still has a token somewhere. |
| **Cost and privacy out of control** | Everyone uses whatever model they want, with whatever key they have, sending the code wherever. The company knows neither how much it spends nor where the text goes. |

## What FireGuild is

A **server the team hosts itself**, which every agent on the team uses through a single MCP address. It keeps what should belong to the team, not to each machine:

1. **Skills hub.** The team's skills live in a git repository, in layers (organization → team → project → person). Every connected agent gets the right version. Agents can *propose* new skills, and publishing goes through human review, like a pull request.
2. **Team memory.** Decisions, gotchas, rules and facts the agents record live in the hub, with provenance, versions and curation. At the start of each session, the agent gets the project's context: what the team already knows. Search combines text, vectors and a light graph.
3. **One endpoint, with sign-in.** Each person signs in with their own account (OAuth 2.1; the agent opens the browser on first use). Roles, projects, tokens with scopes and expiry, and an audit trail of everything administrative.
4. **Connectors under control.** Remote MCP servers and APIs registered once for the organization, with grants by project, team or person, each person's own credentials, tools turned on one by one and approval before writing.
5. **Models under control.** Summaries and knowledge extraction use the providers and models the organization picks: OpenAI, Claude, Gemini, OpenRouter or open models (Llama, Qwen) running on the same server with Ollama. With a monthly budget, cost per call and the option of never sending text out.
6. **Team panel.** Cards linked to branches, PRs and agent sessions, a live board, session timelines, the skills catalog and proposals, memory with search and curation, and administration.

## What it solves, in practice

- **The new person is productive on day one.** They run `fireguild setup`, sign in, and their agent already knows the project's skills, decisions and gotchas.
- **The mistake does not repeat.** What one agent finds out and records shows up for another person's agent the next day (v0.2's definition of done, tested).
- **Skills have an owner and a history.** A skill change is a reviewed proposal, with a digest and an audit trail, not a file copied over chat.
- **Knowledge is measured.** A reference set (real questions and the items that should answer them) measures search quality on every change (hit@5 and MRR).
- **The data stays with the team.** Everything runs on your server. Secrets are masked before writing and before any call to a model. Backup and restore of everything with one command. No lock-in: skills in git, memory exportable.

## Who it is for

- Teams that already use coding agents and want them to work **as a team**.
- Companies that need to know where code and text go (LGPD, GDPR, client contracts) and want to run local models.
- Whoever already has a repository of skills or prompts and wants to distribute it with review, instead of copies.

## What it is not

- **Not an agent.** FireGuild does not write code. It serves the agents you already use.
- **Not a third-party service.** You host it. The project is open source (MIT) and depends on no external account to work.
- **Not a replacement for your git.** It links to it: skills in a repository (GitHub, GitLab or Azure Repos, with PRs), and cards linked to branches, PRs and agent sessions.

## Why it was built this way

| Choice | Why |
|---|---|
| **Self-hosted, one `docker compose up`** | A team's knowledge is sensitive. It should live on a machine the team controls. |
| **MCP** | It is the protocol every major agent already speaks. No plugin per client. |
| **Go, single binary** | Light (a 2 vCPU, 4 GB VPS serves a small team), easy to run, no runtime. |
| **Postgres + pgvector** | One database for accounts, memory, full-text and vector search. One `pg_dump` backs it up. |
| **Skills in git** | Review, history and merging already solved, and they plug into the forge the team uses. |
| **Models through APIs, chosen by the organization** | Whoever pays and answers for the data chooses. No model inside the process. |
| **Human review for what changes behavior** | A skill steers what agents do. Publishing one is a decision for people, not agents. |

The full specification, with architecture, threat model and roadmap, is in [spec/](spec).

## Next step

[Run your own in 10 minutes](self-host.md).
