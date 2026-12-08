# 04: Gateway, authentication and Code Mode

## Authentication (OAuth 2.1)

The hub follows the MCP authorization specification (revision 2026-07-28).

- **The hub is the resource server.** It publishes protected resource metadata, which says which authorization server to use.
- **The authorization server** is built into the hub, for simple self-hosting. An external OIDC provider (Keycloak, Entra ID, Google Workspace, GitHub) is planned after 1.0.
- **The flow** is Authorization Code with PKCE. MCP clients sign in through the browser on first use.
- **Tokens** are issued for the hub (audience) and carry scopes. The hub **never passes the client's token on** to external systems (see Gateway).
- **Service tokens** exist for hooks, webhooks and jobs. They have minimal scopes, can be revoked and are listed in the panel.

### Implementation

| Piece | Detail |
|---|---|
| Discovery | `401` with `WWW-Authenticate: Bearer resource_metadata=...`; resource metadata (RFC 9728) at `/.well-known/oauth-protected-resource[/mcp]`; server metadata (RFC 8414) at `/.well-known/oauth-authorization-server` |
| Client registration | Client ID Metadata Document (the `client_id` is an https URL; the hub fetches the document with SSRF protection and a 1 h cache) and, for older clients, dynamic registration (RFC 7591), which can be turned off |
| Redirect | https, http loopback (any port) or the app's own scheme; never a fragment |
| Flow | Authorization Code with PKCE `S256` required; `resource` (RFC 8707) required and equal to `<public_url>/mcp`; `iss` in the response (RFC 9207) |
| Sign-in | An account invited with `fireguild users invite` sets its password from the link (at least 12 characters, bcrypt). After 5 failures in a row an account waits 1 minute, doubling up to 1 hour; an address after 20. Failures and lockouts go to the audit log |
| Consent | The screen shows the client, where it redirects, the organization, project and scopes; `admin` starts unchecked and only appears for `owner`/`admin` |
| Tokens | 1 h access tokens bound to the resource; 30-day refresh tokens rotated on every use. Reusing a refresh token or a code revokes the whole family. Revocation (RFC 7009) at `/oauth/revoke` |
| Behind a proxy | `public_url` (or `FIREGUILD_PUBLIC_URL`) sets the issuer and resource; `trust_proxy` (`FIREGUILD_TRUST_PROXY`) makes the hub take the client's address from the last `X-Forwarded-For` entry, the one the proxy added |

Personal tokens (`fireguild tokens new`) keep working for hooks, CI and clients without OAuth.

### Setting up agents: `fireguild setup`

Runs on the developer's machine, inside the repository. Writes the `fireguild` entry to `.mcp.json` (Claude Code) and `.cursor/mcp.json` (Cursor), with the `Fireguild-Repo` header taken from `git remote`, and to `~/.codex/config.toml` (Codex; global, so only with `-project`). It never writes a token: either the agent signs in with OAuth on first use, or the configuration references an environment variable (`-token-env`). It keeps a `.bak` of the previous file and has `-dry-run`.

### Roles and scopes

Roles, projects, grants, token scopes and service accounts are in [11-projects-and-permissions.md](11-projects-and-permissions.md).

## Multi-tenant

- Every row of organization data carries the `org` column. Isolation is checked in the application **and** enforced by Row-Level Security in Postgres (D16):
  - each table with `org` has the `org_isolation` policy, with `FORCE ROW LEVEL SECURITY`. A row only shows up, and can only be written, when its `org` is the connection's `fireguild.org` setting; the value `*` covers every organization;
  - the code names the organization through the `context` (the `tenant` package). The connection passes that value to Postgres before each statement, only when it changes. A rolled-back transaction rolls the value back too;
  - with no organization in the `context`, no row of those tables shows up (fails closed);
  - the paths that cross organizations use `tenant.All` with a reason from a closed list: `auth` (finding a token, code or sign-in state by its secret), `instance` (superadmin), `person` (a person's organizations), `worker` (background jobs), `admin` (command line and tests);
  - when the hub connects as a superuser, as in the compose file, it creates the `fireguild_app` role (no `BYPASSRLS`, no login), grants it the tables and runs `SET ROLE` on each connection. Migrations and indexes created on demand run on a separate connection, with the owner role;
  - connected as a plain owner (managed Postgres), the forced policy already applies; a non-superuser role with `BYPASSRLS` is refused at startup.
- Projects live inside the organization. Memory and skills can be scoped to a project.
- A person can belong to many organizations, and a token is issued for one at a time.

## Connector gateway

A single MCP endpoint that gathers the organization's tools.

| Connector type | How it works |
|---|---|
| Remote MCP | The hub proxies to another MCP server (for example Azure DevOps, Linear or Sentry) |
| Local MCP (stdio) | The server runs next to the hub, through `fireguild bridge -- <command>`, which exposes it over HTTP; the hub treats it as a remote MCP. The hub never gets the Docker socket, which would give it control of the machine, and the operator decides how the container is isolated (unprivileged user, no network, gVisor) |
| HTTP API | Described by OpenAPI. The hub generates tools from the chosen operations |

### Rules

- **Namespace:** tools show up as `<connector>__<tool>`, for example `azuredevops__wit_create_work_item`.
- **Credentials:**
  - By default, **on behalf of the person**: each person connects their own account on the external system once, and the hub keeps the token sealed.
  - A shared credential only when an organization owner explicitly sets one, and it shows up in the audit log as "organization credential".
- **Tool profiles:** named sets (`dev`, `product`, `support`) so hundreds of tools are not exposed at once. The client gets its profile only, and the rest is reachable through tool search.
- **Tool search:** `tools_search(query)` returns the relevant tools with their schemas, to load on demand.
- **Policy per tool:** `allowed`, `approve` (asks first) or `blocked`. For approval the hub asks the person through elicitation when the client supports it; when it does not, it returns a request the person approves in the panel, and the agent calls again. Tools that write to external systems start as `approve`.
- **Audit:** every call records who made it, from which client, which tool, the hash of the arguments, the status, the duration and the estimated cost. Whoever is audited cannot turn the audit off.

### Implementation: remote MCP connectors

| Piece | Detail |
|---|---|
| Registration | `owner` and `admin` register a remote MCP server (Streamable HTTP) on the Connectors screen or with `fireguild connectors add`. The connector's name prefixes its tools: `tracker__create_issue` |
| Credential | None, or an organization credential in a header (`Authorization` by default; a token without a scheme becomes `Bearer`). Only an `owner` sets the organization credential, changes the address or header of a connector that has one, or removes it: an admin could send the team's credential to another server. The credential is sealed with `FIREGUILD_SECRET_KEY` and never comes back: the panel shows only its end. Redirects stay on the same origin, so it never follows to another host |
| Tools | The hub reads the server's tools on registration and when someone asks. New ones arrive off, and only the ones turned on are offered. If the server changes the description, schema or annotations of a tool that is on, it is held until someone turns it on again, because a new description may carry instructions for the agent. Tools that disappear from the server are marked |
| Grants | By project (in that project's sessions), team or person. They need the `connectors:use` scope on the token, which is in the default for new tokens and in the OAuth consent. Tools join the session's list when it starts, and grant, approval and connector state are checked again on every call |
| Call | The hub keeps one MCP session per connector and opens another only when the server lost the previous one (the call never reached it). 60 s per call and 1 MB per response. A tool's error goes back to the agent as a result |
| Log | Each call goes to `connector_calls`: who, token, client, project, connector, tool, credential used, SHA-256 hash of the arguments (arguments are not stored), status (`ok`, `tool_error`, `failed`, `denied`), duration and time. Removing a connector keeps the log. Registration changes go to the org's audit log |

### Implementation: each person's account

| Piece | Detail |
|---|---|
| Modes | Besides no credential and the organization credential, a connector can ask for each person's account: **OAuth** ("each person signs in") or a **personal key** in a header. In these modes the agent never uses someone else's account: with no linked account, the call returns an error with a link to the Connectors screen, and the log marks `no_account` |
| Discovery | The hub calls the server without a credential, reads `resource_metadata` and `scope` from `WWW-Authenticate` (or tries `/.well-known/oauth-protected-resource`), fetches the authorization server's metadata and checks the `issuer`. PKCE S256 is required. Addresses must be https, or http on the connector's own host or loopback |
| Client | In order: a `client_id` typed in by hand (with an optional secret, sealed), the client metadata document at `/oauth/connector-client` (only with an https `public_url` and if the server accepts it) or dynamic registration, done once per connector. The redirect address is `public_url` + `/panel/connectors/callback` |
| Flow | "Connect my account" creates a `state` and a PKCE verifier, kept for 10 minutes, bound to the person and single-use, and sends the `resource` parameter. On return the hub checks the `state`'s owner and the `iss`, exchanges the code and seals the token per person and connector |
| Refresh | The hub refreshes the token a minute before it expires, with the row locked so concurrent calls refresh only once. If the server refuses the account, it is marked with the error and the person reconnects. Disconnecting revokes the token when the server offers revocation. Changing the address or the client deletes the accounts |
| Sessions | One MCP session per person and connector, closed after 15 idle minutes. The admin syncs the tools with their own account. The connector's page lists who connected and when, without showing tokens |

### Implementation: OpenAPI connectors

| Piece | Detail |
|---|---|
| Registration | An `openapi` connector points to an OpenAPI 3 document (JSON or YAML, up to 5 MB) by address, or gets the document pasted in the panel or through `-spec`. Swagger 2.0 is refused with a hint to convert it. The document is read on save, so a broken one is refused right away |
| Call address | The base address comes from the field given or from the document's first `servers` entry (with variables at their defaults), and is stored. Reading the document again never changes it: the document does not decide where the credential goes. Changing the base address follows the rule for the MCP address (only the `owner` when there is an organization credential, which must be given again; people's accounts are deleted) |
| Tools | Each operation becomes a tool, named by its `operationId` or `method_path`. Path, query and header parameters become arguments, and the JSON body becomes `body`. Local `$ref`s are resolved, with cycles cut and a size limit; a schema over 100 KB gets a loosely described body. Operations that only accept forms or files, or that need cookies, are left out and shown as skipped. Credential headers (`Authorization`, the connector's header) do not become arguments. GET, HEAD and OPTIONS are marked read-only; DELETE destructive. Up to 500 operations |
| Approval | The method and path are part of the tool's fingerprint: if the document changes the path of an operation that is on, it is held until someone turns it on again |
| Call | The hub builds the request from the arguments: path values escaped (`.` and `..` refused), arrays repeated in the query, headers without line breaks, unknown arguments refused. The final URL is checked against the base address. Redirects only on the same origin. The response comes back as text (and as structured content when it is a JSON object); HTTP 4xx and 5xx come back as tool errors. 60 s and 1 MB |
| Credentials | None, the organization's, or each person's key, in a header. Per-person OAuth is for MCP servers: the hub does not read the document's `securitySchemes` yet. Keys in the query string are not supported |

### Implementation: policy, approval, profiles and search

| Piece | Detail |
|---|---|
| Policy | Each tool is off (blocked), on, or on and asking for approval. New tools that say they are read-only are turned on without approval when someone turns them on; the rest ask for approval. The policy is read again on every call |
| Approval in the client | When the client supports elicitation, the hub asks the person right away, showing the tool and the arguments. Declining tells the agent the person declined, and the log keeps `declined` |
| Approval in the panel | Without elicitation, the call is kept for the person and the agent gets a link to the Connectors screen. The person sees the arguments and approves or declines; an approval covers those arguments (by hash), once, for 30 minutes, and the agent calls again. Requests wait an hour, the same call is not requested twice, and stored arguments are deleted on use, on decline or after 24 hours. Only the person sees and decides their own requests: the call uses their grants and their account. The log says whether the call was approved in the client or in the panel |
| Profiles | Named sets of tools (`connector__tool` or `connector__*`), registered by `owner` and `admin`. The session picks a profile with the `Fireguild-Profile` header (or `?profile=`; `fireguild setup -profile` writes the header) and lists only its tools. Without a profile it lists every granted tool, up to 40. A profile never grants anything |
| Search | When the session does not list every granted tool, it gets `tools_search(query)`, which ranks the granted tools by words in their name, title and description, returns each one's schema and adds them to the session's list (the client gets `tools/list_changed`), and `tools_call(name, arguments)` for clients that do not refresh the list |

### Implementation: the local bridge

| Piece | Detail |
|---|---|
| Bridge | `fireguild bridge -- <command>` starts the local MCP server (stdio) and serves its tools at `http://<listen>/mcp`. In the hub it is a plain MCP connector: the bridge's address and, as the organization credential, the bridge's token. The hub does not start processes or get the Docker socket |
| Token | The bridge needs a token of at least 16 characters, read from `FIREGUILD_BRIDGE_TOKEN` (or the variable named by `-token-env`), compared in constant time. Without a token only on a loopback address, with `-insecure-no-token` |
| Process | One process serves every session. If it exits, the call in flight returns an error (not retried, since it may have run) and the next request starts it again, at most five times a minute. Its stderr goes to the bridge's log. `/healthz` says whether it is up |
| Tools | The bridge passes the tools through and reads them again when the server says they changed or when it restarts. Prompts and resources are not passed. In the hub the usual rules apply: new tools off, held if they change, policy and grants |
| Environment | The server gets the bridge's environment without the `FIREGUILD_*` variables (master key, database) and without the token. Isolation is the operator's: `docker-compose.yml` has a `bridge` profile with a read-only container, no capabilities, `no-new-privileges` and the folder mounted read-only |

## Code Mode

The agent writes **code** that calls the tools, instead of asking for one tool at a time. Intermediate data stays in the sandbox, and only the result goes back to the model, which saves tokens when there are many tools or a lot of data. It is the pattern described by Cloudflare (Code Mode) and Anthropic (code execution with MCP).

### Tools

| Tool | What it does |
|---|---|
| `tools_search` | Returns the relevant tools, each with its TypeScript definition (`typescript`) |
| `code_run` | Takes TypeScript or JavaScript code, runs it in the sandbox and returns the final value, the logs and the calls made |

Code Mode is **optional**: the gateway's plain tools stay available. For a single call, calling directly is faster and easier to audit.

### Sandbox: hard requirements

- It runs in a **separate process** from the hub, never inside it. Chosen: a JavaScript engine in Go (goja) in the same binary, started as `fireguild sandbox`. See D7 in 10.
- No file system, no network and no environment variables. The **only** channel is an internal call to the gateway, with the scope of the person's token.
- Limits per run (configurable): 30 s total, 128 MB of memory, 100 tool calls and 1 MB of output.
- Tools with the `approve` policy are **not** available in Code Mode, because there is no way to ask for confirmation in the middle of the code. The agent has to call them directly.
- The code that ran and each internal call go to the audit log, linked to the same session.

### Implementation

| Piece | Detail |
|---|---|
| Turning it on | Off by default. `FIREGUILD_CODE_MODE=true` or `code_mode.enabled: true`; `code_mode.limits` changes the limits (`timeout_ms`, `memory_mb`, `max_calls`, `max_output`) |
| Tools | With Code Mode, every session with connectors gets `code_run` and `tools_search`. The `code_run` description lists up to 30 tools; `tools_search` returns each one's TypeScript declaration (`tracker__create_issue(args: { title: string }): Promise<unknown>;`) |
| Code | The code is the body of an `async` function: `await tools.<connector>__<tool>(args)` returns the tool's structured content, or its text parsed as JSON when it is JSON; a tool error becomes an exception. The agent gets `value` (what the code returns), `logs` (`console.log`), `calls`, `error`, `duration_ms` and `run_id`. TypeScript is converted by esbuild (types stripped only) |
| Process | Each run starts `fireguild sandbox`: empty environment, empty temporary folder, and the engine offers no files, network, timers, modules or `process`. The only channel is JSON lines on stdin and stdout with the hub. Up to 8 runs at once |
| Limits | The hub checks each call (only tools from the list, at most `max_calls`) and kills the process at the time limit plus 3 s. In the sandbox: the engine is interrupted at the time limit, Go's memory limit with a watchdog that ends the process, a bounded stack and output (value and logs) up to 1 MB |
| Rules | Each call goes through the gateway like a direct call: grants, tool on, held tools and credential. `approve` tools do not even appear in the `tools` object, and the gateway refuses the call if it comes from a run |
| Log | The `code_runs` table keeps the code (up to 64 KB), who ran it, client, project, state, error, number of calls and duration; each `connector_calls` row carries the `run_id`. On the Connectors screen, admins see "Code runs" and the calls marked "from code" |
