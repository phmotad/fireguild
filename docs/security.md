# Security

How to harden a FireGuild installation and what each role sees. The threats and controls, one by one, are in [spec 08](spec/08-security-and-privacy.md). To report a vulnerability, follow [SECURITY.md](../SECURITY.md): never in a public issue.

## Production checklist

**Network**

- Serve the hub over HTTPS only, behind a proxy (Caddy, nginx, an ingress) that terminates TLS. `public_url` must be the `https://` address people use: it goes into OAuth tokens and links.
- Turn on `trust_proxy` only when there is a proxy in front. With it, the client's address is the last one in `X-Forwarded-For`, the one the proxy added. Without a proxy, turning on `trust_proxy` lets anyone pick their own address and dodge the sign-in throttling.
- Do not expose the Postgres port. The hub is its only client.
- The hub refuses to reach internal addresses for organizations (connectors, model providers, embeddings, git provider APIs): only public addresses, plus what you list in `egress.allow` or `FIREGUILD_EGRESS_ALLOW` (addresses, ranges such as `10.0.0.0/8`, or host names). List only what organizations should use, such as `ollama`; never the database, the proxy or a range that holds them. The model and embedding addresses in `fireguild.yaml` are allowed already. The compose file allows `ollama` and `files`.
- `/metrics` is off by default. When on, it needs `FIREGUILD_METRICS_TOKEN` with at least 16 characters; restrict access by network too, if you can.

**Secrets**

- `FIREGUILD_SECRET_KEY` seals model keys, webhook secrets and connector credentials. It stays out of the database and out of backups: keep it in a vault and hand it to the hub as a variable (on Kubernetes, a Secret; never in `values.yaml` or in git).
- Rotate the key with `fireguild secrets rekey` when someone who knew it leaves ([operations](operations.md#rotating-fireguild_secret_key)).
- API keys and tokens come in through environment variables, never CLI flags (which show up in shell history and the process list). A stored secret is never shown again: not in the panel, the CLI or the audit log.

**Database**

- The hub should run with a Postgres role **without** `BYPASSRLS` that is not a superuser. Each table with `org` has a `FORCE` RLS policy (D16): a query that forgets the organization filter cannot see the others, not even for the tables' owner. A superuser bypasses RLS, leaving only the application's filter (that is why the hub switches to `fireguild_app` when it connects as one).
- Use `sslmode=require` (or `verify-full`) when the database is on another machine.

**Container**

- The image runs as non-root. The Helm chart already turns on a read-only file system, drops every capability, blocks privilege escalation and does not mount the Kubernetes API token. With `docker compose`, [self-host](self-host.md) shows the equivalent.
- Verify the signature of the image and releases before installing ([operations](operations.md#verifying-what-you-install)).

**Features that widen what an agent does**

- **Code Mode** is off by default. When on, code runs in a separate process, without files, network or environment variables, and only reaches the tools already granted to the caller. Turn it on only if teams need it.
- **Connectors:** new tools arrive off, and the ones that can write start asking for approval on each call. Turn them on one by one.
- **External models:** text goes through redaction before each call. Organizations that cannot send data out mark "local only" (Ollama or a server marked as local).

**Accounts**

- Sign-in waits after 5 failures in a row per account and 20 per address, doubling up to 1 hour. Failures and lockouts go to the audit log, without the password.
- Tokens have scopes and can be bound to a project. Give integrations a service account with the minimum, not a person's token.
- When someone leaves, disable the account (`fireguild users disable -user <id>`, or on the instance page): their tokens stop at once. To erase a person's data on request (LGPD, GDPR), use `fireguild users erase`.

**Routine**

- Daily backup off the machine and a tested restore ([operations](operations.md#backup-and-restore)).
- Read the `Security` section of the [CHANGELOG](../CHANGELOG.md) for each version and upgrade.
- Look at the audit log now and then: role changes, connectors, credentials and policies.

## What each role sees

Access is the sum of a person's role in the organization, teams and projects. Every rule applies the same way in the panel, the CLI and the MCP tools. The full model is in [spec 11](spec/11-projects-and-permissions.md).

### In the instance

| Role | Sees and does |
|---|---|
| `superadmin` | Creates and archives organizations, sets their owners, creates accounts, sees the instance audit log. Does not see an organization's content just by being `superadmin`: for that, they must become a member |

### In the organization

| Role | Sees and does |
|---|---|
| `owner` | Everything in the organization: policies, the organization credential on connectors, promoting other owners, deleting the organization |
| `admin` | Members (except owners), teams, projects, connectors, service accounts, other people's tokens, approving any skill, the audit log and every session in full |
| `member` | The internal projects and the ones granted to them. Reads and proposes skills, uses the connectors granted to them |
| `guest` | Only the projects granted to them. For third parties and clients |

### In teams and projects

| Where | Role | Sees and does |
|---|---|---|
| Team | `maintainer` | Manages the team's members, approves the team's skills, curates its memory |
| Team | `member` | Reads and proposes the team's skills |
| Project | `maintainer` | Edits the project (repositories, session visibility, board), grants access, approves the project's skills, curates its memory |
| Project | `contributor` | Reads and proposes the project's skills, creates and moves cards |
| Project | `reader` | Read only |

### Memory

Each item has a visibility:

| Visibility | Who sees it |
|---|---|
| `private` | The owner only. Working notes and session summaries start this way. Consolidation and curation never take a private item to the team |
| `team` | The team's members |
| `org` | Whoever sees the item's project, or the whole organization when the item has no project |

A `guest` only sees items from the projects granted to them. A token bound to a project sees that project and the items without a project. The filter applies before search, deduplication included.

### Sessions

The organization picks the visibility, and each project can pick another (D14):

| Visibility | Whoever sees the project sees |
|---|---|
| `full` (default) | The whole timeline, with prompts, already without secrets |
| `summary` | Cards, PRs, files, duration and counts, without prompts or commands |
| `private` | Nothing |

Each person sees all their own sessions, and so do the organization's admins, for audit. A session without a project is seen only by the person and the admins. The "Mine, as others see them" tab shows each person what others see about them. The People screen shows the week's work, without ranking.

### Audit log

Only `owner` and `admin` see the organization's audit log. It records sign-in, role and policy changes, connectors and credentials, gateway calls, Code Mode, skill publishing and curation. It never keeps secrets or passwords. Whoever is audited cannot change it.

### Metrics

`/metrics` shows nothing about people: counts, durations and queues, split by organization at most (D18). Even so, each organization's slug shows up in the metrics, so treat the token as operator access.
