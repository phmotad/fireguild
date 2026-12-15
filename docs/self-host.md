# Running FireGuild on your server

This guide runs FireGuild on a VPS or your own server with the public image `ghcr.io/phmotad/fireguild`, Postgres with pgvector and Caddy with automatic HTTPS. Nothing needs to be compiled. For Kubernetes (Helm), signature checks, upgrades and key rotation, see [operations](operations.md); for hardening, the [security guide](security.md).

## What you need

- A Linux server with Docker and the Compose plugin (`docker compose version`). For a small team, 2 vCPU and 4 GB of RAM are enough. With local models (Ollama), count on 8 GB or more and, ideally, a GPU.
- A domain or subdomain (for example `guild.yourcompany.com`) pointing at the server's IP.
- Ports 80 and 443 open (Caddy uses 80 to get the certificate).

## 1. Download the deploy files

You only need the [deploy/](../deploy) folder:

```sh
mkdir fireguild && cd fireguild
for f in docker-compose.yml Caddyfile .env.example; do
  curl -fsSLO https://raw.githubusercontent.com/phmotad/fireguild/main/deploy/$f
done
cp .env.example .env
```

(Or clone the repository and go into `deploy/`.)

## 2. Fill in `.env`

```sh
FIREGUILD_DOMAIN=guild.yourcompany.com
POSTGRES_PASSWORD=$(openssl rand -hex 24)
FIREGUILD_SECRET_KEY=$(openssl rand -hex 32)
FIREGUILD_VERSION=0.9.2
```

Generate both secrets with `openssl` and paste the values into the file. The compose file refuses to start without them.

- **`POSTGRES_PASSWORD`**: the database password, used by both containers. The database is not exposed outside.
- **`FIREGUILD_SECRET_KEY`**: the master key that seals the API keys, webhook secrets and connector credentials the organizations store (AES-256-GCM). **Keep a copy off the server and away from the backups.** Without it, the stored keys do not open and must be entered again. To rotate it, see [operations](operations.md#rotating-fireguild_secret_key).
- **`FIREGUILD_VERSION`**: `latest` is the last published version, `edge` follows the `main` branch, and `0.9.2` pins a version. In production, pin it.

## 3. Start it

```sh
docker compose up -d
docker compose ps                      # the three services "running" / "healthy"
docker compose logs -f fireguild       # "fireguild listening"
```

Open `https://guild.yourcompany.com/healthz`: the answer should be `ok`.

## 4. Create the first administrator

```sh
docker compose exec fireguild fireguild init -user paulo -name "Paulo Silva"
docker compose exec fireguild fireguild users invite -user paulo
```

The second command prints a single-use link. Open it, set your password and sign in to the panel at `https://guild.yourcompany.com/panel/`.

As superadmin, in the panel you create the organization, invite people, set up teams and projects and create tokens. Everything also exists in the CLI: `docker compose exec fireguild fireguild help`.

## 5. Connect the team's agents

Each person installs the `fireguild` binary on their own machine (download it from the [releases page](https://github.com/phmotad/fireguild/releases) or run `go install github.com/phmotad/fireguild/cmd/fireguild@latest`) and, inside the project's repository:

```sh
fireguild setup -server https://guild.yourcompany.com
```

That sets up Claude Code and Cursor (use `-clients codex` or `-clients hermes` for the others, and `-hooks` for the Claude Code, Cursor and Codex hooks, which record sessions into memory). No token goes into a file: the agent signs in through the browser on first use.

Without the binary, set up the MCP client by hand: endpoint `https://guild.yourcompany.com/mcp`, with OAuth.

## 6. Language models (optional)

With no model configured, skills, memory and text search already work. Models come in for summaries, knowledge extraction and vector search.

In the panel, under **Models** (organization owners and admins):

1. Add a provider: OpenAI, Anthropic (Claude), Gemini, OpenRouter, Ollama or any server compatible with OpenAI's API. The key is sealed with `FIREGUILD_SECRET_KEY`.
2. Click **Test** to see the models it offers.
3. Pick the models for each task, in order of preference.
4. Under **Policy**, set the monthly budget, whether text may only go to local models, and the organization's embedding model.

### Open models on the same server

```sh
docker compose --profile ollama up -d
docker compose exec ollama ollama pull llama3.1:8b
docker compose exec ollama ollama pull nomic-embed-text
```

In the panel, add the **Ollama** provider with the address `http://ollama:11434/v1`. The text never leaves the server.

With a model on the **extract** task, daily consolidation starts proposing knowledge from the previous day's notes, sessions and PRs (after 3 a.m. in memory's time zone; change it with `memory.consolidation_hour`). The proposals show up in Memory → Review.

Every Monday (change it with `memory.curation_weekday`), weekly curation reviews the knowledge. With a model on the **contradictions** task, it also proposes merges and points out contradictions; without a model it only runs the checks that need none (code that changed, unused items, rules to promote). Turn on git webhooks so it knows which files changed. The proposals are in Memory → Curation.

## Git webhooks (optional)

So each merged PR becomes project memory:

1. Under **Projects**, check the repository is linked to the project (`https://github.com/acme/site`, for example).
2. Under **Git webhooks**, click **Turn on** for the provider. The page shows the address (`https://guild.yourcompany.com/webhooks/<org>/github`) and the secret, **only once**.
3. On the provider, create the webhook with that address and secret:
   - **GitHub:** Settings › Webhooks, type `application/json`, event *Pull requests*.
   - **GitLab:** Settings › Webhooks, the secret as *Secret token*, trigger *Merge request events*.
   - **Azure DevOps:** Project settings › Service hooks › Web Hooks, events *Pull request created* and *Pull request updated* (any change), basic authentication with the secret as the password.
4. Optional: a read-only API token, so the summary can list the changed files and read the diff.

Received merges show up on the same screen, with their status and a link to the summary.

## Cards

Each project has its own cards, with no other system needed. Open **Cards** in the panel: the project starts with the columns Backlog, To do, In progress, Review and Done, and cards are named after the project's key (`APP-1`, `APP-2`…). In **Board settings**, maintainers and admins change the columns and, while there are no cards, the key. Agents use cards through the MCP tools (scopes `cards:read` and `cards:write`).

For cards to link on their own, name branches and PRs with the card id (`feat/APP-12-retry`, or `Closes APP-12` in the PR's description). With the git webhook on (see above), the card shows the open PR and, on merge, moves to the "done" column (change it in **Board settings**). The session hooks (`fireguild setup -hooks`) send the branch: the agent knows which card it is on and is warned when the branch has no card.

The Cards board updates itself over SSE (`/panel/o/<org>/cards/live`). Behind a proxy, leave the response unbuffered (the hub already sends `X-Accel-Buffering: no` for nginx) and with a read timeout above 30 s; the hub sends a heartbeat every 25 s.

## Sessions

The **Sessions** screen shows what the agents did, from the hooks: prompts, tools and files, with secrets already masked. By default whoever sees the project sees the whole timeline (D14). On the same screen, admins change the organization's default to `summary` (no prompts or commands) or `private` (only the person and the admins), and each project's maintainers can pick another. Each person checks under "Mine, as others see them" what the team sees of their sessions.

Under **People**, each person's page shows their week: cards they acted on (they or their agents), PRs on those cards, sessions and memory written, always limited to what the viewer can see. There is no ranking and no count comparing people.

## Connectors (optional)

So the team's agents can use other systems through the hub (your tracker's MCP server, monitoring, documentation):

1. Under **Connectors**, give a short name (`tracker`), the system's MCP address and the credential:
   - **Each person signs in (OAuth):** the hub discovers the system's sign-in and each person clicks "Connect my account". If the system does not accept automatic registration, register an OAuth app there with the redirect address `https://<your hub>/panel/connectors/callback` and enter the client ID under "OAuth client".
   - **Each person gives a key:** each one pastes their own key on the Connectors screen.
   - **Organization account:** the header (`Authorization`, `X-API-Key`) and the token. Only an owner sets this credential.

   Credentials need `FIREGUILD_SECRET_KEY` in `.env`, and OAuth needs `FIREGUILD_PUBLIC_URL` (or `public_url`) with the hub's address.
2. On the connector's page, turn on the tools agents may call. Start with the read-only ones.
3. Grant the connector to a project, a team or a person.

On the connector's page, each tool is **Off**, **On** or **On, asks first**. With "asks first", each call waits for the person's OK: in the client itself, when it knows how to ask, or on the Connectors screen, under "Waiting for your approval". Tools that can write start that way.

With many tools, create **profiles** on the Connectors screen (for example `dev` with `tracker__*`) and set up agents with `fireguild setup -profile dev`. The session lists only the profile's tools, and the agent finds the others with `tools_search`.

For an HTTP API without an MCP server, pick **HTTP API (OpenAPI)** and give the address of the OpenAPI 3 document or paste it. Each operation becomes a tool, and calls only go to the base address (the document's first `servers` entry, or the one you give). From the command line: `fireguild connectors add -org acme -name status -kind openapi -spec openapi.yaml -base-url https://api.example.com/v1`.

For a local MCP server that runs from the command line (stdio), use the bridge. `docker-compose.yml` has an example with the files server reading `./shared`:

1. In `.env`, set `FILES_BRIDGE_TOKEN` with `openssl rand -hex 32`.
2. `docker compose --profile bridge up -d`
3. Under **Connectors**, add an MCP connector with the address `http://files:8790/mcp` and, as the organization account, the same token.

For another server, change the `files` service's `command` (and the base image in `deploy/bridge/Dockerfile`, if it is not Node). The hub never starts processes: the bridge's container is the server's isolation.

**Code Mode** (off by default): with `FIREGUILD_CODE_MODE=true` in `.env`, agents get `code_run`, which runs TypeScript calling the granted tools in an isolated process, without files, network or variables, with limits of 30 s, 128 MB and 100 calls (change them under `code_mode.limits` in `fireguild.yaml`). "Asks first" tools do not run from code. Admins see each run, with its code, under **Connectors**, in "Code runs".

Agents see the tools as `tracker__name` in their next session. Each call shows up on the connector's page. From the command line: `fireguild connectors add -org acme -name tracker -url https://... -key-env TRACKER_TOKEN`, then `connectors enable` and `connectors grant`. With `-auth user` (OAuth) or `-auth user_key`, each person connects their account in the panel; `connectors accounts` lists who connected.

## Advanced configuration

For memory (time zone, CPF and email redaction, search weights), default models shared by every organization, and skills repositories on GitHub, GitLab or Azure Repos, create a `fireguild.yaml` next to the compose file from [examples/fireguild.yaml](../examples/fireguild.yaml) and uncomment this line in `docker-compose.yml`:

```yaml
      - ./fireguild.yaml:/srv/fireguild.yaml:ro
```

Keys for providers defined in the file come from variables, which you put in `.env` (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY` and the others listed in `.env.example`).

### Internal addresses

Connectors, model providers, embeddings and git provider APIs that organizations set up may only reach public addresses. A server on your own network (a GitLab, a model server, an internal API) needs to be listed by you, the operator, in `FIREGUILD_EGRESS_ALLOW` in `.env` or in `egress.allow` in `fireguild.yaml`: addresses (`10.0.0.5`), ranges (`10.0.0.0/8`) or host names (`gitlab.internal`). The compose file allows the `ollama` and `files` services. The addresses of models and embeddings configured in `fireguild.yaml` are allowed without listing them. A refused call says `egress: refusing to connect to <address>`.

### Managed Postgres

The hub also isolates organizations in the database, with Row-Level Security. On startup it logs how that is in effect (`row-level security on: …`).

- With the compose file's Postgres, the user is a superuser. The hub creates the `fireguild_app` role on its own and runs queries with it. Nothing to do.
- On a managed Postgres (RDS, Cloud SQL, Azure), use a user that owns the database and does **not** have `BYPASSRLS`, and create the `vector` extension beforehand with the administrator user (`CREATE EXTENSION vector;`). If the user has `BYPASSRLS`, the hub does not start and explains why.

## Exporting and erasing data (LGPD, GDPR)

To take everything of an organization with you (leaving FireGuild, archiving or auditing), run on the server:

```sh
docker compose exec fireguild fireguild export -org acme -out /srv/data/backups/acme.tar.gz
```

The file has:

- each of the organization's tables in JSON Lines;
- memory in markdown;
- the audit events;
- the skills repository with its history (`git clone skills.bundle`);
- the proposal records.

Tokens, credentials (of connectors, models and webhooks) and each person's private memory are left out: the export carries what an organization admin sees. Even so, the file holds the team's personal data: keep it as you would a backup.

When a person asks for their data to be erased:

```sh
docker compose exec fireguild fireguild users erase -user ana -confirm ana
```

It is final, and the erasure is recorded in the audit log.

- **What is deleted:**
  - the account, memberships and tokens;
  - the raw session events (with the prompts);
  - their working notes, session summaries and private memory;
  - feedback, connector credentials, approvals and code runs;
  - personal skills, which leave the repository's `main`.
- **What gets a random pseudonym** (`erased-…`), as team work: shared decisions and facts, cards, runs and calls.
- **What stays as it was:**
  - text they wrote inside shared items; edit the item if it mentions the person;
  - the skills' git history; rewriting history, if the request requires it, is manual (`git filter-repo`);
  - old audit events, kept as a legal record.
- **What blocks erasure:** the command refuses to delete an organization's last owner or the last superadmin.

## Monitoring

- `GET /healthz` answers `ok` while the process is alive. It is what the image's `HEALTHCHECK` uses.
- `GET /readyz` answers `ready` when the database answers, and `503` when it does not. Use it in the load balancer or Kubernetes' `readinessProbe`, so traffic does not go to a hub without a database.
- `GET /metrics` is off by default. Turn it on with `metrics: {enabled: true}` in `fireguild.yaml` or `FIREGUILD_METRICS=true`, and set `FIREGUILD_METRICS_TOKEN` to a random token of at least 16 characters (`openssl rand -hex 24`). Without the token the hub does not start. Prometheus sends the token as a bearer:

```yaml
scrape_configs:
  - job_name: fireguild
    scheme: https
    authorization:
      credentials_file: /etc/prometheus/fireguild-token
    static_configs:
      - targets: ["guild.example.com"]
```

Metrics say nothing about people, they only count; the finest label is the organization (decision D18):

| Metric | What it measures |
|---|---|
| `fireguild_http_requests_total{route,code}` and `fireguild_http_request_duration_seconds{route}` | Requests by route (the pattern, like `GET /panel/o/{org}/cards`) and status class (`2xx`, `5xx`) |
| `fireguild_gateway_calls_total{org,connector,status}` and `fireguild_gateway_call_duration_seconds{org,connector}` | Calls to connector tools: `ok`, `tool_error`, `failed`, `denied`, `no_account`, `needs_approval`, `declined` |
| `fireguild_code_runs_total{result}` and `fireguild_code_run_duration_seconds` | Code Mode runs: `ok`, `error`, `failed`, `busy` |
| `fireguild_queue_depth{queue,org,state}` | What waits in the queues: `git_deliveries` (`pending`, `failed`) and `embeddings` (`pending`) |
| `fireguild_hook_events_total{org,event}` | Hook events received from agents |
| `fireguild_build_info{version}`, `process_start_time_seconds`, `go_goroutines`, `go_memstats_heap_alloc_bytes` | Version and process health |

Alerts worth having: `5xx` rising in `fireguild_http_requests_total`; `fireguild_queue_depth{state="failed"}` above zero (webhooks that gave up, see the Git webhooks screen); `embeddings` growing without stopping (the embedding provider is down); `busy` in Code Mode (raise the concurrent run limit or the machine).

## Backup

```sh
docker compose exec fireguild fireguild backup -out /srv/data/backups/fireguild-$(date +%F).tar.gz
docker compose cp fireguild:/srv/data/backups/fireguild-$(date +%F).tar.gz ./
```

The file carries the database, the skills repositories, the proposals and the audit log. Copy it off the server and treat it as a secret (it has password and token hashes and the sealed keys). Schedule it with the server's `cron`.

To restore on a new server: start only Postgres (`docker compose up -d postgres`), copy the file into the volume and run `docker compose run --rm fireguild restore -in /srv/data/backups/<file>`. Restoring only writes to an empty database. Use the same `FIREGUILD_SECRET_KEY` as the old server.

## Upgrading

```sh
docker compose pull
docker compose up -d
```

Read the release notes. To see beforehand what the new version changes in the database:

```sh
docker compose run --rm fireguild fireguild migrate -check
```

When the new version needs to migrate the database, `serve` does this on startup, before touching anything:

1. Writes a full backup to `data/backups/before-schema-<n>-<date>.tar.gz`.
2. Restores that backup into a throwaway database next to yours, runs the new migrations on it and deletes the copy.
3. Only then migrates the real database.

If the backup or the test fails, the hub does not start and nothing is migrated. The log says why.

- If the database user cannot create databases (common on managed Postgres), the hub reads the whole backup but does not restore it, and says so in the log.
- If you already back up elsewhere, start with `fireguild serve -skip-backup`.
- Backups stay in `data/backups`: delete old ones when you no longer need them.

One database serves one hub. A second `fireguild serve` on the same database refuses to start ("another FireGuild server is running on this database"). Stop the old one first, which `docker compose up -d` already does when it replaces the container. `fireguild migrate` also waits for the server to stop.

## Building the image yourself

```sh
git clone https://github.com/phmotad/fireguild && cd fireguild/deploy
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build
```

## Common problems

| Symptom | Likely cause |
|---|---|
| `set FIREGUILD_SECRET_KEY in .env` on startup | `.env` was not filled in or is not in the same folder as the compose file |
| FireGuild restarts in a loop with a master key error | `FIREGUILD_SECRET_KEY` has fewer than 16 characters |
| The certificate is not issued | DNS does not point at the server yet, or port 80 is closed |
| The agent does not finish signing in | The public address differs from `FIREGUILD_DOMAIN`; OAuth uses that address |
| "Too many failed attempts" at sign-in | The account got the password wrong 5 times in a row (or the address, 20): the wait starts at 1 minute and doubles up to 1 hour. Wait the time shown; the audit log shows where the attempts came from |
| Everyone locked out at once | The hub is behind a proxy without `FIREGUILD_TRUST_PROXY=true` and sees the proxy's address for everyone. The compose file already turns it on |
| `pull access denied` on the image | The package has not been published yet or is private; use the local build above |
| Models: "no master key" in the panel | The container started without `FIREGUILD_SECRET_KEY` |
