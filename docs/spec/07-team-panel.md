# 07: Team panel

The goal is for the team to **see and understand** what the agents do in one place, without replacing the git it already uses.

## Own cards (D8)

- Cards **live in FireGuild**, per project, with a readable id (`APP-12`), columns, assignee and labels. People use the panel or the CLI; agents use the MCP tools. Mirroring an external tracker (Jira, Linear, Azure Boards, GitHub Issues) comes after 1.0: each card already keeps an external id.
- **Branch ↔ card:** by the naming convention (`<type>/<card-id>-<slug>`). A working branch that names no card brings a warning in the agent's context.
- **PR ↔ card:** by the branch name, or by a reference in the PR's title or description.
- **Session ↔ card:** the session inherits the card from the branch the agent is working on (sent by the hooks).

### Cards

Implemented in `internal/cards`, `internal/server/mcp_cards.go`, the panel's **Cards** screen and `fireguild cards`.

| Piece | Detail |
|---|---|
| Key and id | Each project has a key (`APP`, taken from the slug: letters and digits, up to 6) and cards are `APP-1`, `APP-2`… The key can only change while the project has no cards, because ids already written in branches and PRs would stop pointing at them. Two equal keys in the same organization do not exist |
| Columns | A project starts with Backlog, To do, In progress, Review and Done (marked as "done"). Maintainers and admins change the list: a column keeps its cards as long as the name stays (case-insensitive), and one that goes away must be empty. Up to 12 |
| Card | Title (up to 200), markdown body (up to 20 thousand), column, assignee (an organization member), up to 10 labels, external id and archived. Title and body go through secret redaction before writing |
| Permissions | By project role: reader sees, contributor creates, edits and moves, maintainer and admins change columns and key. A project the person cannot see answers as if it did not exist |
| History | Each change becomes a line (created, moved, assigned, labels, edited, archived) with who, when and from which client (`claude-code`, `cursor`, `panel`, `cli`). Creating and changing also go to the audit log |
| MCP | `cards_list` (filters for column, assignee, label, text, open, archived; `project: all` lists every project), `card_get`, `card_create` and `card_update`. Scopes `cards:read` and `cards:write`, in the default for new tokens. The default project is the session's, and `#12` refers to one of its cards |
| Panel and CLI | **Cards** screen with the project's board in columns, filters, creation, a card page with move, edit, archive and history, and the board settings. `fireguild cards list|show|add|update|columns`, acting as `-user` |

### Automatic links

Implemented in `internal/cards/links.go`, `internal/gitevents` (PR state and `OnPR`), `internal/server/hooks.go` and `fireguild hook`.

| Piece | Detail |
|---|---|
| Finding the card | A `KEY-n` id (case-insensitive: `feat/app-12-retry` finds `APP-12`) that belongs to one of the organization's cards. Glued to a digit before it (`1APP-2`) does not count. From the PR, the branch and title count and, in the description, only ids after `closes`, `fixes`, `resolves` or `refs`: an id merely mentioned there does not link. Up to 10 cards per PR or branch |
| PR | The git webhook also listens to PRs opened, updated, reopened and closed without merging (GitHub `opened`, `edited`, `synchronize`, `reopened`, `closed`; GitLab `open`, `update`, `reopen`, `close`; Azure status `active` and `abandoned`, with the "Pull request created" and "updated" events). Each links or updates the PR (title, link, state) and its source branch on the card. A state change becomes history with the provider's login and the client `github`/`gitlab`/`azure`. Only the merge goes on to the memory summary |
| Merge moves | When the PR merges, the card goes to the project's merge column: by default the first "done" column; in **Board settings** maintainers and admins pick another or "nowhere". An archived card, or one already in a done column, stays where it is |
| Session | `fireguild hook` sends the event folder's branch (`git_branch`, from `git symbolic-ref`). The hub links the session (and the branch) to the cards the branch names that the person can see; the first time goes into the history. On `SessionStart`, the context tells the agent which card it is on |
| Warning | On `SessionStart`, a working branch that names no card (other than `main`, `master`, `develop`, `dev`, `trunk`, `staging`, `production`, `release`) brings a warning in the context: find or create the card and rename the branch with the project's key |
| Where it shows | A "Linked" section on the card's page (PRs with links, branches, sessions, with who and when) and `links` in `card_get` and `fireguild cards show` |

### Live board

Implemented in `internal/cards/board.go`, `internal/panel/cards.go` and the `/panel/static/board.js` script.

| Piece | Detail |
|---|---|
| On the card | Besides assignee and labels, the last linked branch, the last PR (with its state) and who has an agent session working on it right now: a session linked to the card with an event in the last 30 minutes and no end received |
| Dragging | Whoever can move cards drags them between columns and within a column. The position falls between the neighbors (`before` in the POST); changing column becomes "moved" in the history and the audit log, reordering does not. Without a mouse, the card's page keeps its move buttons |
| Live | `GET /panel/o/{org}/cards/live?project=` is an SSE stream: a `change` event on each board change (card created, edited or moved, columns, PR or session linked, session ending), with a heartbeat every 25 s. The script fetches the board again (`?fragment=board`) and also every minute, for sessions that go quiet without an event |
| Security | The panel has no inline script (not even `onchange`: a `select` with `data-autosubmit` submits through the script): the CSP only allows `script-src 'self'` and `connect-src 'self'`. The drag POST uses the same CSRF token and origin check as the forms |

## Screens

| Screen | What it shows |
|---|---|
| **Overview** | The organization at a glance: projects, open cards, proposals waiting, memory to review |
| **Cards** | The project's board. Each card shows its branch, PR, the active agent sessions (live) and the human assignee |
| **Sessions** | Timeline: prompts, tools called, files changed, failures. Links to the card and the PR |
| **People** | What the person's agents did during the week: sessions, PRs and cards |
| **Memory** | Item browser with the agent's search (showing which list found each item), status tabs, item page with provenance, use, history and links, feedback, curation for scope maintainers, review queue and evaluation (admins) |
| **Skills** | Catalog by layer, proposals under review |
| **Curation** | The review queue described in 06 |
| **Admin** | Projects, teams, members, tokens, connectors, models, git webhooks and the audit log. The superadmin has the instance page (organizations and accounts) |

### People screen

Implemented in `internal/panel/people.go`, `cards.Service.Worked` and the week filters in `sessions` and `memory`.

| Piece | Detail |
|---|---|
| People | The list of the organization's people (service accounts left out), in name order, without numbers: no ranking |
| Week | Monday to Sunday, in the `memory.timezone` time zone, with previous and next week (`?week=YYYY-MM-DD`) |
| What it shows | Open cards assigned to the person; cards they acted on that week (themselves or their agents: created, moved, edited, session) with what happened; PRs on those cards that changed that week; the week's agent sessions; memory they wrote that week |
| Who sees what | Each part uses the usual rules: sessions by the project's visibility (D14), cards from the projects the viewer sees, memory by the item's visibility. Working notes and private sessions are seen only by the person (and, for sessions, admins). The person has the link to "how others see me" |

## About "seeing the reasoning"

The panel shows the agent's **trail**: actions, tools, files, recorded decisions and memory used. The model's internal reasoning **only shows up if the client sends it** (some expose a summary, others nothing; the hooks send none today). The panel never promises to show what it does not receive.

## Privacy within the team

Session visibility is an **explicit setting** per organization and project, with three options:

| Option | The team sees |
|---|---|
| `full` (default, D14) | The whole timeline, with prompts |
| `summary` | Cards, PRs, files touched, duration and counts. No prompts or commands |
| `private` | Only the person and the admins, for audit |

- Secrets and personal data arrive already masked (05 and 08).
- The person sees exactly what the team sees about them, on a "how others see me" screen.
- The panel is for collaboration. Individual productivity metrics (ranking people) are **not** part of the product, on purpose.

### Sessions

Implemented in `internal/sessions` and the panel's **Sessions** screen.

| Piece | Detail |
|---|---|
| Source | The hook events the hub keeps (05), already cleaned and masked, grouped by person and session. A session stays visible while its events exist (`memory.events_retention`, 90 days by default). Model responses do not arrive through the hooks, so the timeline shows prompts and tools, not responses |
| List | Start, person and client, project, duration (open when no end arrived), prompts, tool calls, linked cards and the first prompt. Filters by project and person |
| Session | Branch, cards and those cards' PRs, files changed, tools used and failures. In the full view, the timeline (start, prompts, each tool on a line: command, file, search pattern, address, compaction, end) with the errors, up to the last 1000 lines |
| Visibility | `full`, `summary` and `private`. The organization picks the default (admins), and each project can pick another or follow the organization (maintainers and admins). The change goes to the audit log |
| Who sees | The person sees all their sessions in full, and so do the organization's admins, for audit. Others see the sessions of the projects they see, according to the project's visibility. A session without a project is seen only by the person and the admins |
| How others see me | The "Mine, as others see them" tab and the "See it as others do" link show the person's own sessions as a project member (not an admin) sees them, with the same visibility filter |
| Links | On the card's page, each linked session opens the session screen |
