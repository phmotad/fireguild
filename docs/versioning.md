# Versions and public contract

FireGuild is in **beta**: the versions are 0.x, following [semantic versioning](https://semver.org/) for that phase (D19).

- **PATCH** (0.9.1): fixes a bug without changing the contract.
- **MINOR** (0.10.0): adds something, and may break the contract when real use shows it is wrong. Each break is listed in the CHANGELOG under `Changed` or `Removed`, with what to do.
- **1.0.0** comes once teams have used FireGuild in production and the contract held. From then on, only a major version (2.0.0) breaks it.

1.0.0 and 1.1.0 were published on 2026-12-08, before anyone used FireGuild, and withdrawn: their content is in 0.9.0, and `go.mod` retracts them.

The contract below is frozen by tests even in beta, so that a break is always a decision and never an accident.

## What the contract is

Everything an agent, a script or an operator uses from outside. A minor or patch version breaks none of it.

| Part | What stays stable | Where it is frozen |
|---|---|---|
| MCP tools | Names; argument schemas (fields, types, required, accepted values); result schemas (fields, types, what always comes) | `internal/server/testdata/contract/tools.json` |
| Hooks | `POST /hooks/{client}` and the accepted events (`SessionStart`, `UserPromptSubmit`, `PostToolUse`, `PreCompact`, `SessionEnd`) | `internal/server/testdata/contract/hook_events.json` |
| Git webhooks | `POST /webhooks/{org}/{provider}` and the providers (`github`, `gitlab`, `azure`) | `internal/server/testdata/contract/webhook_providers.json` |
| HTTP endpoints | `/mcp`, `/healthz`, `/readyz`, `/metrics` (metric names and labels too), OAuth (`/oauth/*`, `/.well-known/*`), invitations (`/invite/{code}`) and the connectors' client document | `internal/server/testdata/contract/routes.json` and `metrics.json` |
| CLI | Commands (`fireguild users add`…) and flags | `cmd/fireguild/testdata/contract/commands.json` and `flags.json` |
| Configuration | `fireguild.yaml` keys and their types; the `FIREGUILD_*` variables | `internal/config/testdata/contract/config.json` and `env.json` |
| Files | The backup and export formats (the `format` field of `manifest.json`): a version restores the backup of any earlier version from 0.9.0 on | `backup.Format`, `datarights.Format` |
| Helm chart | The values documented in `values.yaml` | Reviewed by hand |

In a tool result, an **extra** field may start coming in a minor version. Consumers must ignore fields they do not know. By the same rule, the list of possible values (`enum`) of an argument may grow, but not that of a result: an agent that handles `status` with three values cannot get a fourth without notice.

### What is not contract

- The panel: pages, HTML, CSS and the `/panel/*` routes. They change as the screens improve. To automate, use the CLI or the MCP tools.
- The Go packages in `internal/`. FireGuild is not a library.
- The Postgres schema. It changes through migrations, which `serve` applies after a backup (`fireguild migrate -check` shows what will run). Do not write to the database from outside.
- Texts, in any language: tool descriptions, error messages and the sentences the CLI prints (`FIREGUILD_LANG` changes them, never the output scripts read). Commands that print JSON (`users list`, `cards show`…) follow the rule for results: they only gain fields. That part has no test freezing it yet.
- The `fireguild sandbox` command, which the hub itself uses for Code Mode.
- Connectors: the `connector__tool` tools come from third-party servers and change with them.

## Deprecation

To remove or incompatibly change something in the contract:

1. In a **minor** version, mark it deprecated and offer the new path alongside:
   - in the `Deprecated` section of the [CHANGELOG](../CHANGELOG.md), saying what to use instead;
   - in the tool's description, starting with `Deprecated:` and the replacement, for the agent to read;
   - in the CLI's help and error output, for commands and flags;
   - in `serve`'s log on load, for configuration keys.
2. Keep it working for at least **one minor version and six months**, whichever is longer.
3. Remove it only in a **major** version, in the CHANGELOG's `Removed` section.

A security flaw can shorten that period. In that case the security note explains why ([SECURITY.md](../SECURITY.md)).

## Contract tests

The `TestContract*` tests compare the current contract with the one frozen in `testdata/contract/` and fail if something breaks: a tool, command, flag, key or route that disappeared; a new required argument field; a result field that stopped coming; a changed type; one fewer accepted value or one more returned value.

```sh
go test ./... -run Contract
```

After a **compatible** change, like a new tool, optional field or command, update the frozen files and include them in the same commit:

```sh
go test ./internal/server ./internal/config ./cmd/fireguild -run Contract -update
```

`-update` writes anything, including a break. That is why reviewing the diff in `testdata/contract/` is part of reviewing the PR. Removing something there is only valid in a major version, after deprecation.
