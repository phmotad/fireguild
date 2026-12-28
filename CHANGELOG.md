# Changelog

What changes in each FireGuild version. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow [semantic versioning](https://semver.org/). What counts as contract and how something is deprecated is in [docs/versioning.md](docs/versioning.md).

Each change goes into the `Unreleased` section in the same PR that makes it, under one of: `Added`, `Changed`, `Deprecated`, `Removed`, `Fixed`, `Security`.

## [Unreleased]

## [0.9.3] - 2026-12-28

### Fixed

- **Consent page for cards.** Signing in a client that asks for `cards:read` or `cards:write` showed those scopes with no description. They now say what they allow, in English and Portuguese, and a test fails when a scope has no description.
- **README status.** The status line still said 0.9.0.
- **Card permissions for members' tokens.** On the Tokens page, only owners and admins could choose `cards:read` and `cards:write`, although a member's sign-in through the browser gets them. Members can now choose them too.
- **Admin permission offered to members.** The consent page listed `admin` for people who cannot grant it, and refused it after the fact. It now shows only to owners and admins.
- **Form checks in the browser.** The fields for names and slugs had a pattern current browsers reject, so they checked nothing before sending the form. The server always checked.
- **Theme button.** With the theme set to "same as the system" on a dark system, the button offered the dark theme and the first click changed nothing. It now offers the theme you are not seeing.
- **Time of received merges.** The git webhooks page showed it in UTC. It now follows your time zone and language, like the other pages.
- **Menu on phones.** The full menu took most of the first screen of every page. On narrow screens it is now one bar, with the pages under "Go to…".
- **Portuguese panel.** Messages from curation, consolidation, connectors and cards no longer show in English, the proposal tabs, roles and session details are translated, and several wrong translations are fixed.
- **Sign-ins on the Tokens page.** They show the application's name instead of its internal id.
- **Published proposals.** The page of a proposal that was already published called a new skill "New version" and its files "Unchanged". It no longer compares the files with themselves.
- **Small costs.** Model costs under half a cent showed as 0.00. They now show four decimals.

## [0.9.2] - 2026-12-14

### Added

- **Removing a skill.** A published skill can now be removed, as a proposal reviewed like any other: the new MCP tool `skills_remove`, or "Propose removal" on the skill's page in the panel. Its branch (or pull request, with a remote) deletes the skill's directory; approving it takes the skill off the catalog. Risk follows the layer: low in your personal layer (published at once under the auto-publish policy), medium in a team, high in `org` or for a required skill. Proposals carry a new `remove` field, and the audit log records an approved removal as `skill.remove`. The files stay in the repository's history.

### Fixed

- **README on reviewing.** The `skills_review` row still said you never approve your own proposal.
- **Docs on own proposals.** The Portuguese docs and README still said nobody approves their own proposal, which stopped being true for skills in 0.9.1. They now match the English ones, and the curation spec says a curator approves their own memory drafts too (it always worked that way; a test now covers it).
- **"Arquivados" on a memory item.** In Portuguese, an archived item showed its status in the plural, because the status shared its text with the memory filter tab. Both now say "Arquivado", and the drafts tab says "Rascunho", like the other statuses.

## [0.9.1] - 2026-12-14

### Added

- **Markdown in the panel.** Card details, memory and a skill's `SKILL.md` render as markdown (GitHub flavor: task lists, tables, links). Raw HTML is dropped and dangerous link schemes (`javascript:`, `data:`) lose their address; links open in a new tab. Proposals still show the source, which is what a reviewer approves.

### Changed

- **Own skill proposals.** Whoever may review a layer (`skills:review` and maintaining the layer; owners and admins for high risk) may approve their own proposal to it. Before, nobody could, so the only maintainer of a layer, or an organization of one person, could never publish a skill it proposed. The audit log still records who proposed and who decided; a team that wants a second reviewer sets it on the forge (`CODEOWNERS` and required reviews).
- The people page, a person's week and a session page list with the panel's list component; tables of members, projects and accounts show the name over the id.

### Fixed

- Creating a token in the panel failed in Portuguese: the expiry options sent their translated text ("30 dias"). They carry values now.
- The sidebar went back to the top on every click; it keeps its place from page to page.
- After an upgrade, browsers kept the old `panel.js` for up to an hour; its address now changes with its content.
- Texts the panel still showed in English in Portuguese: models and their tasks, git webhook providers and setup steps, the board's columns and card activity, the curation schedule, project roles and visibility, proposal pages, and labels read by screen readers.

## [0.9.0] - 2026-12-13

FireGuild goes back to beta.

### Added

- **Panel redesign.** A design system in plain CSS (tokens, light, dark and system themes, comfortable and compact density, our own icons, no libraries or web fonts), a grouped menu, an organization switcher and a "Go to" palette (`Ctrl K`). Every menu works without JavaScript.
- **Profile page** (`/panel/me`): each person picks their theme, density, language and time zone, stored on the server (schema 19 adds `users.prefs`; `fireguild migrate` applies it).
- **Review inbox**: skill proposals, memory to review, a person's own suggestions and curation in one list.
- Audit filters by area, in the organization and the instance.

### Security

- An organization's admin could point a connector (MCP or OpenAPI, including its OAuth discovery), a model provider or embeddings at the hub's own network (cloud metadata at `169.254.169.254`, the database, other internal services) and read the answer through the tools, breaking the isolation between organizations. Every outbound client of the hub now checks the address on the connection, after DNS, so names that resolve inside, DNS rebinding and redirects are covered too. Git provider APIs are checked the same way. Thanks to the external review that reported it.

### Changed

- **Back to beta (D19).** 1.0.0 and 1.1.0 were withdrawn before anyone used them: their releases, tags and images are gone, `go.mod` retracts v1.0.0 to v1.1.1, and their content ships as 0.9.0. Until 1.0 a minor version may break the contract, always listed here ([versioning](docs/versioning.md)).
- Internal addresses are refused unless the operator lists them in `egress.allow` (`fireguild.yaml`) or `FIREGUILD_EGRESS_ALLOW`; the Helm chart takes `egress.allow`. The compose file allows `ollama` and `files`, and the model and embedding addresses in `fireguild.yaml` are allowed without listing them. **Upgrading:** list any internal GitLab, model server or API that organizations use, or their calls fail with `egress: refusing to connect`.
- These clients no longer use `HTTP_PROXY` and `HTTPS_PROXY`, and follow redirects only on the same origin (a model provider's key no longer follows a redirect to another host).
- The panel's language is the person's choice in their profile, then the cookie, then the browser. Roles, kinds, statuses, risks and layers show as translated labels, and dates follow the person's language and time zone, so a panel in Portuguese no longer shows English values.
- Plain `http` for a connector's authorization server is accepted on the connector's own host or a host the operator allowed, no longer on any loopback address.

### Fixed

- The hub builds on 32-bit targets again (`GOARCH=386`): two advisory lock ids overflowed `int`. CI now vets the module for 386. Releases stay 64-bit.

## [1.1.0] - 2026-12-08 [YANKED]

Withdrawn: part of 0.9.0 (D19).

The interface and the docs in Brazilian Portuguese. No change to the contract or the database schema: upgrading from 1.0.0 is replacing the image.

### Added

- The panel and the sign-in, consent and invite pages speak Brazilian Portuguese. The language follows the browser (`Accept-Language`); each person can switch it in the panel's sidebar, and the choice is kept in a cookie. Names that must match the CLI and the docs (roles, kinds, tools, commands) stay in English.
- The CLI's help and messages in Brazilian Portuguese, chosen by `FIREGUILD_LANG` (`en` or `pt-BR`) or the system locale (`LANG=pt_BR.UTF-8`). Output that scripts read (ids, tables, JSON) does not change with the language.
- Guides and specs in Portuguese under [`docs/pt-BR`](docs/pt-BR), linked from `README.pt-BR.md`.
- `internal/i18n`: translations live in `internal/i18n/catalog/pt-BR.txt`, one line per text. Tests fail when a text of the panel or the sign-in pages has no translation.

## [1.0.0] - 2026-12-08 [YANKED]

Withdrawn: part of 0.9.0 (D19).

Stability: what already worked becomes reliable to run and to upgrade ([spec 09](docs/spec/09-roadmap.md#v09-stability)).

### Added

- Helm chart in `deploy/helm/fireguild`: one replica with `Recreate`, non-root read-only container, probes on `/healthz` and `/readyz`, optional ingress and `ServiceMonitor`. Ships with each release.
- Image signed with cosign keyless, with SBOM and provenance; releases with a signed `SHA256SUMS`, an SPDX SBOM and the chart (D17).
- `fireguild secrets rekey`: seals every stored secret again with a new `FIREGUILD_SECRET_KEY`, in one transaction, with the hub stopped.
- [Operations](docs/operations.md) guide (Helm, verifying signatures, upgrading, backup and restore, rotating the key, monitoring) and [security](docs/security.md) guide (hardening, what each role sees).
- `/metrics` in the Prometheus format, off by default and protected by `FIREGUILD_METRICS_TOKEN`: requests, gateway calls, Code Mode, webhook and embedding queues, hook events. No data about people (D18).
- `/readyz`, which answers `503` when the database does not answer.
- Versioning policy and public contract ([docs/versioning.md](docs/versioning.md)). `TestContract*` tests freeze the MCP tools and their schemas, hook events, webhook providers, HTTP routes, metrics, CLI commands and flags, configuration keys and the `FIREGUILD_*` variables.
- `fireguild migrate` with `-check`, which says what will run. Before migrating, `serve` and `migrate` take a backup and check it restores (`-skip-backup` for whoever backs up elsewhere).
- One instance per database, enforced by a lock in Postgres (D15).
- `fireguild export`: an organization's data in a `.tar.gz` (skills in git, memory in markdown, tables in JSON Lines, audit log) without secrets.
- `fireguild users erase`: erasure of a person on request (LGPD and GDPR), with what is anonymized and the audit entry.
- `SECURITY.md`, with the private channel and deadlines for reporting vulnerabilities.
- `govulncheck` in CI.

### Changed

- Documentation and specification in English, with the README also in Portuguese ([README.pt-BR.md](README.pt-BR.md)), as decided in D3. Docs were renamed: `docs/why-fireguild.md`, `docs/operations.md`, `docs/security.md` and English names for the specs.
- Sign-in returns to the address it came from, with its parameters (`?project=`).
- New look for the panel and sign-in: dark sidebar with its own icons and organization switcher, memory search at the top, redesigned cards, tables, buttons and board, revised dark mode. CSS and SVG only, no libraries or external fonts.

### Fixed

- The Overview tab had no title when the organization had no name.
- Closing the instance lock releases every hold of the session, even if it was taken twice.

### Security

- Per-organization isolation in Postgres with RLS (D16). Every table with `org` has a `FORCE` policy, and the hub runs with a role without `BYPASSRLS`. A query that forgets the organization filter cannot see the others.
- Sign-in throttling, per account (5) and per address (20), with a wait that doubles up to 1 hour and an audit entry.
- With `trust_proxy`, the client's address is the last one in `X-Forwarded-For` (the one the proxy added), not the first, which the client chooses.

## [0.5.0]

Team panel.

### Added

- Own cards per project, with a readable id (`APP-12`), columns, assignee and labels, in the panel, the CLI (`fireguild cards`) and the `cards_list`, `card_get`, `card_create` and `card_update` tools.
- Automatic links: the `feat/APP-12-…` branch and the PR link to the card, the session inherits the branch's card and the merge can move the card.
- Session screen, with visibility by organization and project (D14).
- Live board over SSE, with drag between columns.
- People screen: the week's sessions, PRs and cards, without ranking.

## [0.4.0]

Gateway and Code Mode.

### Added

- Remote MCP connectors, with tools turned on one by one and grants by project, team and person.
- Each person's credential on connectors: OAuth with the remote server or a personal key.
- OpenAPI connectors.
- Policy per tool (allowed, approve, blocked), tool profiles, `tools_search` and `tools_call`.
- `fireguild bridge` for local MCP servers (stdio).
- Code Mode: `code_run` in an isolated process, with TypeScript definitions.
- Cursor and Codex hooks.

## [0.3.0]

Episodic memory, consolidation and curation.

### Added

- Language model providers and models per organization (D13), with the Models screen and `fireguild llm`.
- Public multi-arch image and self-host guide.
- Git webhooks (GitHub, GitLab, Azure DevOps): a merged PR becomes team memory.
- Daily memory consolidation into drafts for review.
- Weekly curation and the curation screen with batch approval.

## [0.2.0]

Working and semantic memory.

### Added

- Postgres with `pgvector` for everything (D5, D12).
- Team memory with hybrid search (text, vector, graph and RRF) and a write gate.
- Memory tools and `session_context`.
- Claude Code hooks and `fireguild setup` for Hermes.
- `fireguild eval`, with a reference set.

## [0.1.0]

Skills hub.

### Added

- MCP endpoint with layered skills in a git repository, search and proposals.
- Accounts, organizations, teams, projects, grants, roles, scoped tokens and service accounts.
- Built-in OAuth 2.1 and `fireguild setup` for Claude Code, Cursor and Codex.
- Panel: catalog, proposals, members, projects and audit log.
- Proposals as pull requests (GitHub, GitLab, Azure Repos), backup and restore.

[Unreleased]: https://github.com/phmotad/fireguild/compare/v0.9.3...main
[0.9.3]: https://github.com/phmotad/fireguild/compare/v0.9.2...v0.9.3
[0.9.2]: https://github.com/phmotad/fireguild/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/phmotad/fireguild/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/phmotad/fireguild/releases/tag/v0.9.0
