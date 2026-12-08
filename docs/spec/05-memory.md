# 05: Memory

## Three layers

| Layer | What it keeps | Lifetime | Who writes |
|---|---|---|---|
| **Working** (short term) | What the person is doing now: session notes, current task, next steps | A day or a week, then consolidated | The agent, during the session (`working_note_append`), and the hooks |
| **Episodic** | What happened: sessions, commits, PRs, cards, linked by hash and id | Long, with progressive summarizing and archiving | Ingestion (hooks and webhooks) and the PR summarizer |
| **Semantic and procedural** | What the team knows: decisions, gotchas, rules, domain facts, knowledge about modules | Long, while it holds | Consolidation (as drafts) and agents (`memory_record`), always going through curation (06) |

Working memory is **one markdown document per person, per project and per day**, kept in the hub. It is private to the person by default. During consolidation, what matters moves up to episodic and semantic memory.

## What is **not** indexed

**Source code is not indexed for RAG.** It changes all the time, and a nightly index is stale by morning. Coding agents read the repository live, with grep, LSP and file reads. The hub keeps **knowledge about the code**:

- the summary of each merged PR (what changed and why), linked to the commit, the files touched, the card and the author;
- decisions and gotchas linked to paths and symbols;
- after 1.0: an optional **structural map** per repository (modules, public symbols and package dependencies), built with tree-sitter on each merge to the main branch.

## Data model (Postgres)

```
orgs, teams, projects, users, memberships(role)

memory_items
  id, org, project?, team?, owner?
  layer        -- working | episodic | semantic
  kind         -- note | session | pr_summary | decision | gotcha | rule | fact | module_note
  status       -- draft | active | needs_review | archived
  visibility   -- private | team | org
  title, body_md
  provenance   -- jsonb: actor, client, session_id, commit_sha, pr_url, card_id, source_url
  confidence   -- 0..1
  valid_from, last_verified_at, created_at, updated_at
  retrieved_count, useful_count
  version, superseded_by?

memory_versions   (item_id, version, body_md, changed_by, changed_at, reason)

memory_chunks
  id, item_id, org, ord, title, text, tsv (generated), embedding vector, dims, model
  -- GIN index on tsv (title weighted A, text weighted B); one partial HNSW index per
  -- vector size, so switching models needs no migration: the backfill re-embeds

memory_edges
  org, src_type, src_id, rel, dst_type, dst_id, created_by, created_at
  -- rel: supersedes | contradicts | confirms | touches_file | from_commit
  --      | about_card | authored_by | derived_from | near_duplicate_of | depends_on

memory_events  (raw, append-only, with configurable retention)
  id, org, user_id, client, session_id, type, payload jsonb, ts
```

Full-text search uses a language-neutral configuration (`simple` + `unaccent`), because teams write in more than one language and search for exact names, card ids and error messages.

### Status on write

| Write | Initial status |
|---|---|
| Working note, episode | `active` |
| Semantic item with evidence (commit, PR, card, file, URL or a justification; the session and client say where it came from, not why it is true, and do not count) | `active` |
| Semantic item without evidence | `draft`, out of default search |
| A rule written by someone who does not maintain the scope (project or team maintainer, org admin) | `draft` |
| Near-duplicate | `draft`, with a `near_duplicate_of` edge |

So a decision with evidence shows up in the team's context the same day, and curation (06) corrects it later, instead of every write waiting for review.

### Visibility

An item is `private` (owner only), `team` (team members) or `org` (whoever sees the item's project, or the whole org if it has no project). Guests only see items from the projects granted to them. A token bound to a project sees that project and the items without a project. The filter goes into every query, including deduplication: a duplicate of an item the person cannot see is not folded into it.

## Ingestion

| Source | How it arrives | What it becomes |
|---|---|---|
| Coding agent hooks: session start, prompt, tool use, compaction, session end | Fire-and-forget POST to `/hooks`, with each person's token | `memory_events`. At session end, a `session` item (episodic) with a summary |
| MCP memory tools | Agent calls | Working notes, and semantic items (as `draft` without evidence) |
| Git webhook (PR merged) | GitHub, GitLab or Azure Repos | A `pr_summary` item on merge, with edges to commit, files and card |
| Git webhook (PR opened or updated) | GitHub, GitLab or Azure Repos | Links between PR and cards, used by the panel (07) |

Ingestion rules:
- **Idempotency:** a natural key per event (for example `commit_sha` + type). Reprocessing does not duplicate.
- **Redaction before writing:** secrets (tokens, keys, passwords) and configurable personal data are masked **before** they reach the database (see 08).
- **Hooks never block the agent:** short timeout. If it fails, the event is lost.

### Claude Code hooks

Implemented in `internal/memory/events.go`, `internal/server/hooks.go` and `fireguild setup -hooks`.

- **Endpoint:** `POST /hooks/{client}` with `Authorization: Bearer <token>` and the project in `Fireguild-Project` or `Fireguild-Repo`. Needs `memory:write`. Unknown events get 204 and are ignored.
- **Events stored:** `SessionStart`, `UserPromptSubmit`, `PostToolUse` (only `Write`, `Edit`, `MultiEdit`, `NotebookEdit` and `Bash`), `PreCompact` and `SessionEnd`.
- **How they arrive:** the last four are Claude Code's own HTTP hooks, with no new process on each tool call. `SessionStart` only accepts command hooks, so it runs `fireguild hook`, which posts the event and prints the context the hub returns (`additionalContext` with the rules, working notes and project knowledge, the same bundle as `session_context`). The command always exits 0: a hub that is down or a missing token never blocks the agent.
- **Where they live:** `.claude/settings.local.json`, the personal file that stays out of git. Each person uses their own token, read from `$FIREGUILD_TOKEN` (or the variable named by `-token-env`). Running setup again replaces FireGuild's hooks and keeps the others.
- **Cleanup before writing:** `transcript_path` and tool responses are dropped. Of large input fields (`content`, `new_string`, `old_string`, `edits`) only the size is kept. Every string goes through redaction and is cut at 4 KiB; from a failed call the error message is kept (500 characters).
- **Session summary:** on `SessionEnd` the hub builds a `session` item (episodic, `private`, in the session's project) with what was asked, the files changed, the commands, the failures and the tools used. The summary is deterministic, without a model. A resumed session is summarized again with only the new events. Sessions without `SessionEnd` (terminal closed) are summarized by the sweeper after 2 idle hours.
- **Retention:** raw events are deleted after `memory.events_retention` (90 days by default). Summaries stay.

### Cursor and Codex hooks

Implemented in `internal/memory/clients.go`, `internal/setup/hooks_more.go` and `fireguild hook`.

- **Command hooks only:** both clients run a command per event, so everything goes through `fireguild hook -client cursor|codex`, which posts to `/hooks/cursor` or `/hooks/codex` and exits before the client's timeout. A hub that is down or a missing token never blocks the agent.
- **Where they live:** in each client's personal file, never in the repository: `~/.cursor/hooks.json` and `hooks.json` in Codex's folder (`$CODEX_HOME`, else `~/.codex`). One file serves every folder, so the command does not carry the repository: it reads the event's folder (`cwd` in Codex, the first of `workspace_roots` in Cursor) and sends its `git remote` as `Fireguild-Repo`. With `setup -project`, every session goes to that project. Running setup again replaces FireGuild's hooks and keeps the others.
- **Cursor:** `sessionStart`, `beforeSubmitPrompt`, `afterFileEdit`, `afterShellExecution`, `preCompact` and `sessionEnd` become the usual events (`afterFileEdit` as `Edit`, `afterShellExecution` as `Bash`), with the conversation as the session. The user's email, terminal output and attachments are dropped before writing. On `sessionStart` the hub answers `additional_context` with the project's context.
- **Codex:** `SessionStart`, `UserPromptSubmit`, `PostToolUse` (only `Bash` and `apply_patch`) and `PreCompact`, already in Claude Code's format. Tool output is not stored (Codex sends text even on success), and of `apply_patch` only the patch's files are kept. Codex has no session end: the session is summarized by the sweeper after 2 idle hours. `SessionStart` also fires after a compaction, and the context comes back.
- **Branch:** `fireguild hook` adds the folder's branch (`git_branch`) to the event, so the session inherits the card the branch names (07).
- **Token:** the same `$FIREGUILD_TOKEN` (or `-token-env`). The client has to see the variable: in an app opened from the menu, it comes from the system environment, not the shell profile.

### Daily consolidation

Implemented in `internal/consolidate`, `internal/memory/consolidation.go`, the panel under Memory → Review and `fireguild consolidate`.

- **When:** every day, after `memory.consolidation_hour` (3 a.m. by default, in the `memory.timezone` time zone), the hub consolidates the previous day of each organization, once a day. `-1` turns it off. Owners and admins run a day by hand in the panel or with `fireguild consolidate run`, and `-force` runs an already consolidated day again.
- **What it reads:** the day's working notes and the episodes written that day (session and PR summaries), `active` only.
- **Model:** the organization's `extract` task (D13). Without a model, the run is `skipped` and nothing else changes. With the budget spent, it stops and records why. Each run keeps how many items it read, the batches, the proposals and the cost.
- **Batches and privacy:** no batch mixes what different people can see. A person's private notes and sessions are read on their own, and what comes out of them is a draft **private to that person**, shown to them under "Suggested from your notes". They share it (with the project or a team) or archive it. Once shared, the draft goes to the scope's curators' queue. Material the project already sees (PR summaries) produces drafts straight for the curators, written by the `consolidation` actor.
- **What it proposes:** up to 5 items per batch, of kinds `decision`, `gotcha`, `rule` and `fact`, always as `draft` (out of default search until someone approves). The model gets the titles of what the project already knows so it does not repeat them, and the sources' text is marked as data, not instructions. Each proposal links to its sources with a `derived_from` edge and says in its evidence which day it came from. A proposal equal to an existing item falls into the gate's deduplication (06).

### Git webhooks

Implemented in `internal/gitevents`, `internal/server/webhooks.go`, the panel's **Git webhooks** screen and `fireguild webhooks`.

- **Endpoint:** `POST /webhooks/{org}/{provider}`, with provider `github`, `gitlab` or `azure`. It is outside OAuth: the provider proves itself with the webhook secret, generated by the hub and shown once. GitHub signs the body (HMAC-SHA256 in `X-Hub-Signature-256`), GitLab sends the secret in `X-Gitlab-Token`, and Azure DevOps as a basic auth password. An organization without a webhook and one that does not exist get the same 404.
- **What counts:** for memory, only the merge (GitHub: `pull_request` closed with `merged`; GitLab: merge request with `action=merge`; Azure DevOps: PR with status `completed`). Opened, updated and closed PRs also arrive, but only link the PR to cards (07) and get 200. Pings and other events get 200 and are ignored.
- **Queue:** the webhook only queues the merge (202), so the provider gets its answer right away. The natural key is provider + repository + number, so redeliveries become `duplicate`. Title and description are masked before writing. A worker processes the queue, with up to 5 attempts and exponential backoff; after that the delivery is `failed` and can be retried in the panel.
- **Project:** the PR's repository is matched against the projects' repositories. Without a project, the delivery is `ignored` with the reason, and goes back to the queue when someone links the repository and clicks Retry.
- **Files:** with an API token (read-only is enough, kept sealed), the hub lists the changed files: GitHub (`/pulls/{n}/files`, which answers without a token for public repositories), GitLab (`/merge_requests/{iid}/diffs`) and Azure DevOps (changes of the last iteration). The token only goes to https addresses.
- **Summary:** with a model on the organization's `summarize` task (D13), the summary reads the description and the diff (cut at 24 KB) and says what changed, why, and what needs care. Without a model, with the budget spent or with the provider down, the summary is the description plus the file list, and the delivery's note says which path was used.
- **The item:** `pr_summary` (episodic, `active`, visibility `org`) in the repository's project, titled `repo#n: title`, with branch, author, line counts and link. Its provenance carries the PR URL, the merge commit, the files and the card named in the branch, title or description (`AB#123` for Azure Boards, `KEY-123` for Jira and Linear, or FireGuild's own card ids), which creates the graph edges for search. After summarizing, the queue keeps only the metadata.

### Hermes

`fireguild setup -clients hermes` writes the server to `~/.hermes/config.yaml` (or `$HERMES_HOME`), under `mcp_servers.fireguild`, keeping the file's comments. Hermes usually runs without a browser, on a VPS or behind a chat app, so it reads the token from `${FIREGUILD_TOKEN}` (which can live in `~/.hermes/.env`). It does not work in a folder: the project comes from `-project` or from a token bound to a project.

## Hybrid search

```
query
  ├─ text (tsvector, ts_rank)    top 50  ── exact names, card ids, error messages
  ├─ vector (pgvector, HNSW)     top 50  ── meaning
  └─ graph (edges, 1-2 hops)     top 50  ── neighbors of the best items from the two lists above
        │
        ▼
  RRF: score(d) = Σ list_weight / (60 + rank_of_d_in_list)
        │
        ▼
  filters (org, project, visibility, status=active) applied BEFORE ranking
        │
        ▼
  optional reranker (cross-encoder), only if the reference set shows a gain
```

- **Filters before ranking:** an item outside the person's scope never enters a list.
- **The graph comes from relations the system already knows** (commit, file, card, PR, author, typed links). There is no LLM entity extraction in v1. It only comes in if the reference set shows failures on multi-hop questions that the hybrid search does not solve.
- **Weights and k** are configurable (`memory.weights`, per instance), and the reference set decides the values (see 06).
- **Without embeddings** (no model configured, or the API down), search uses text and graph. Whatever was written without a vector is embedded later by a backfill, every minute.

## Context assembly

`session_context(project)` returns a bundle with a configurable token budget (2,000 by default):

1. the organization's and team's required rules (`org` layer and `required`);
2. the person's working memory from the last 48 h in that project;
3. the project's most used and most recent semantic items;
4. the open cards assigned to the person, with the decisions linked to them.

Each item comes with its id, so the agent can cite it and the hub can count `useful_count` when it does.

## MCP memory tools

Names follow the code (D3). They need the `memory:read` (reading) and `memory:write` (writing) scopes, which are in a personal token's default.

| Tool | Description |
|---|---|
| `session_context` | The context bundle above, with the required skills |
| `memory_search` | Hybrid search with filters (`kind`, `project`, `since`) |
| `memory_read` | The full item, with provenance, versions and edges |
| `memory_record` | Writes a decision, gotcha, rule, fact or module note, with evidence. The initial status follows the status table above; `supersedes` archives the item this one replaces |
| `working_note_append` | Appends to the day's working note |
| `working_note_read` | Reads the person's working notes |
| `memory_update` | Rewrites an item, keeping the previous version |
| `memory_curate` | For whoever maintains the scope: approves a draft, sends it to review or archives it |
| `memory_feedback` | Marks an item as useful, wrong or outdated, which feeds curation |

## Consolidation

| Trigger | Job | Output |
|---|---|---|
| PR merged | Summarize the diff and description, link to card and files | `pr_summary` (episodic, `active`) |
| Session end | Summarize the session from its events | `session` (episodic, `active`) |
| Daily (configurable hour) | Read the day's working memory and episodes, extract candidate decisions, gotchas and rules | Semantic drafts (`draft`) that go to curation |
| Weekly | Curation (06, level 3): code that changed, aging, promotion, merges and contradictions | Proposals to merge, archive and promote, and items in `needs_review` |

The language model used in consolidation is chosen by each organization (D13): provider and models per task, in order, with a monthly budget and the option to send text only to local models. Each call records tokens and cost, shown in the panel under Models. Without a model configured, ingestion, search and deterministic curation keep working, and only semantic extraction is off.
