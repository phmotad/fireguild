# 03: Skills hub

## Goal

A single source of skills per organization, served over MCP to any compatible agent. Agents can propose new skills, and publishing is controlled.

## Format

- The standard is **Agent Skills**: one directory per skill, with `SKILL.md` at its root. The YAML frontmatter has at least `name` and `description`. Supporting files are optional (`references/`, `scripts/`, `templates/`, `assets/`).
- Limits, following the extension: at most 512 files and 16 MiB per skill.
- Extra frontmatter fields the hub understands (any others are kept unchanged):

| Field | Use |
|---|---|
| `owner` | The person or team responsible |
| `layer` | `org`, `team:<slug>`, `project:<slug>` or `user:<id>` |
| `required` | `true` = a lower layer can neither turn it off nor override it |
| `risk` | `low`, `medium` or `high`, for the publishing policy |
| `tags` | Search and grouping |

## How skills reach the agent

### 1. Tools (every client)

| Tool | Input | Output |
|---|---|---|
| `skills_list` | `filter?`, `layer?` | name, description, uri and digest |
| `skills_search` | `query` | ranked skills (BM25 over name, description and body) |
| `skills_read` | `uri` | content and manifest |
| `skills_propose` | `name`, `files[]`, `layer`, `reason` | proposal id and status |
| `skills_remove` | `name`, `layer`, `reason?` | the removal proposal (`remove: true`), id and status |
| `skills_proposals` | `status?` | your proposals and the ones you can review |
| `skills_review` | `id`, `decision`, `note?` | approves or rejects; needs the `skills:review` scope and the right to review the layer, your own proposals included (11) |

The exact input schemas are part of the public contract and frozen by the `TestContract*` tests ([versioning](../versioning.md)).

### 2. Resources

Each file is exposed as `skill://<org>/<layer>/<skill>/<file>` and read with `resources/read`, with a SHA-256 digest per file.

### 3. The MCP Skills extension (`io.modelcontextprotocol/skills`): after 1.0

The extension (`skills/list`, `skills/get`, `resources/directory/read`, `ttlMs`) is still **beta**, and the Go SDK (v1.9.0) only routes methods from the specification. The hub will add it when the SDK can route it; until then the tools above cover every client.

### 4. Local sync: after 1.0

A `fireguild skills sync` that copies the effective skills into `.claude/skills/` or `.agents/skills/`, for agents that only read skills from disk, is planned but not in 1.0.

## Layers and resolution

```
org (required and default) → team:<slug> → project:<slug> → user:<id>
```

- Skills with the same `name` resolve from the most specific layer to the most general, **except** those marked `required: true`, which cannot be overridden.
- Each skill is identified by the pair (hub, uri), never by name alone. That keeps a skill from another MCP server from silently replacing one of the hub's.
- `skills_list` returns the **effective** set for the caller, with the layer each skill comes from.

## Lifecycle and publishing

`draft → in review → published → obsolete`

| Risk | Examples | Default policy (configurable) |
|---|---|---|
| Low | Personal skill, text only, no `scripts/` | Published straight to the `user` layer |
| Medium | Team or project skill, or an edit to an existing skill | 1 approval from whoever maintains the layer (11) |
| High | `org` layer, `required: true`, a skill with `scripts/` or `allowed-tools` | Approval from an organization owner or admin, by PR on the repository |

- **Removing a skill** is a proposal too (`skills_remove`, or "Propose removal" on the skill's page in the panel): its branch deletes the skill's directory, and approving it takes the skill off the catalog. It follows the same review: low risk in the personal layer, medium in a team, high in `org` or when the skill is `required`. The files stay in the repository's history, so a removal is undone by proposing the skill again.
- **Source of truth:** one git repository per organization. A proposal becomes a branch and a PR when a remote is configured (GitHub, GitLab or Azure Repos), or an internal proposal approved in the panel, which makes a commit.

### With a remote

- Each org's remote lives under `remotes:` in `fireguild.yaml`: provider, the repository's https URL and the environment variable that holds the token. The token reaches git through the environment, never the command line.
- When it opens the org, the hub links the local repository to the remote: an empty remote gets the local `main`; a hub without skills adopts the remote's `main`; diverging histories stop the org until someone runs `fireguild remote attach -org <o> -adopt`, which keeps the local `main` on a branch.
- **Proposing** pushes the branch and opens the PR (title `[FireGuild] <skill> in <layer>`, or `[FireGuild] remove <skill> from <layer>` for a removal, with author, risk, reason and a link to the panel).
- **Approving** (panel, MCP or CLI) merges through the forge's API, with the expected commit; if the forge refuses (conflict, checks, branch protection), the proposal stays pending with the reason. The reviewer's note becomes a comment on the PR. **Rejecting** closes the PR with the note.
- **Sync:** every `sync_interval` (2 min by default) and on `fireguild proposals sync`, the hub pulls the remote's `main` (including changes merged straight on the forge) and closes the proposals whose PRs were merged or closed there, with `forge:<login>` as who decided. On Azure, which completes PRs in the background, the proposal stays "merge requested" until the merge shows up on `main`.
- **Whoever can merge on the forge also publishes.** FireGuild's risk and review rules apply to what is decided in FireGuild; on the forge, its permissions and branch protection apply. Set up `CODEOWNERS` and required reviews on the skills repository to keep the same policy.
- **Automatic checks on every proposal:** valid frontmatter, size limits, a secret scan and obvious prompt-injection detection.
- Publishing changes the digest. Clients that stored an approval for the old version must approve again.

## Onboarding

`fireguild setup` does three things:

1. Signs in with OAuth (or takes a token) and picks the organization.
2. Writes the MCP entry for the client: Claude Code, Cursor, Codex or Hermes.
3. Installs the lifecycle hooks if the person agrees (`-hooks`, see 05): Claude Code, Cursor and Codex.

After 1.0: a short interview (by `setup` or by an `onboarding` skill) that writes a personal profile skill in the `user` layer (preferred stack, commit style, language, autonomy, what to always ask first) and shows the organization's required rules.

## Example skills

`examples/skills/org` has skills to start an organization's repository with:

| Skill | For |
|---|---|
| `write-card` | A card with context, testable acceptance criteria and what is out of scope |
| `review-pr` | Review against the card's criteria, the repository's standards and security |
