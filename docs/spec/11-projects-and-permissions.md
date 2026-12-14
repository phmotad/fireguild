# 11: Projects, roles and permissions

Who registers what, who sees what and who approves what.

## Structure

```
Instance (the server)
└── Organization
    ├── Members (people and service accounts), each with a role in the org
    ├── Teams (groups of members, with maintainers)
    ├── Projects (repositories, visibility, grants to people and teams)
    ├── Layered skills: org → team → project → person
    ├── Connectors (registered MCP servers and APIs, with grants)
    └── Policies and audit log
```

- An **account** belongs to the instance: a person has one account and can be in many organizations.
- A **project** is the unit of work: a product, a client, a repository or a set of them. Skills, memory, cards, connectors and sessions can be scoped to a project.
- A project lists its **repositories** (git URLs). `fireguild setup` and the hooks use the folder's `git remote` to find the project on their own.

## Roles

### In the instance

| Role | Can |
|---|---|
| `superadmin` | Create and archive organizations, set their owners, create accounts, see the instance audit log |

The superadmin **does not read an organization's content** (skills, memory, sessions) just by being superadmin. To do that they join as a member, and that is recorded in the organization's audit log. On a single-team server the same person is usually superadmin and org owner, and that changes nothing day to day.

The first superadmin is created by `fireguild init`, on the server's command line.

### In the organization

| Role | Can |
|---|---|
| `owner` | Everything in the organization, including policies, the organization credential on connectors, deleting the org and promoting other owners |
| `admin` | Members (except owners), teams, projects, connectors, service accounts, approving any skill, the audit log, every session |
| `member` | See the internal projects and the granted ones, read and propose skills, use the connectors granted to them |
| `guest` | Only the projects granted to them. For third parties and clients |

### In a team

| Role | Can |
|---|---|
| `maintainer` | Manage the team's members, approve the team's skills, curate the team's memory |
| `member` | Read and propose the team's skills |

### In a project

| Role | Can |
|---|---|
| `maintainer` | Edit the project (repositories, session visibility, board), grant access, approve the project's skills, curate its memory |
| `contributor` | Read and propose the project's skills, create and move cards |
| `reader` | Read only |

**How the project role is worked out:** the highest of (a) `maintainer` for the org's `owner` and `admin`, (b) the project's default role for members, if it is `internal`, (c) direct grants to the person and (d) grants to their teams. A `private` project only exists for those with a grant. A `guest` never gets the default role.

## Permission matrix

| Action | Who |
|---|---|
| Create an organization | `superadmin` |
| Members and roles | `owner`; `admin` except for owners |
| Teams | `owner`, `admin`; team members: the team's `maintainer` |
| Create a project | `owner`, `admin` |
| Edit a project and grant access | `owner`, `admin`, the project's `maintainer` |
| Register a connector | `owner`, `admin` |
| Set the organization credential on a connector | `owner` |
| Use a connector | whoever has a grant (by project, team or person) |
| Propose an `org` skill | `member` or higher |
| Propose a team skill | team members |
| Propose a project skill | `contributor` or higher on the project |
| Propose a personal skill | the person |
| Approve an `org` skill | `owner`, `admin` |
| Approve a team skill | the team's `maintainer`, `admin` |
| Approve a project skill | the project's `maintainer`, `admin` |
| Approve high risk | `owner`, `admin` |
| See the audit log | `owner`, `admin` |
| Service accounts and other people's tokens | `owner`, `admin` |
| Models, git webhooks, session visibility default | `owner`, `admin` |

**Own proposals:** whoever may review a layer may approve their own proposal to it; the audit log records who proposed and who decided. A team that wants a second reviewer sets it on the forge (`CODEOWNERS` and required reviews on the skills repository). Low-risk proposals to the personal layer can also publish on their own, an org policy that can be turned off.

What each role sees in memory, sessions and the audit log is summed up in the [security guide](../security.md#what-each-role-sees).

## Skill precedence

`person > project > team > org`. Within a project, the project's version beats the team's. A `required` org skill still beats everything.

The session's project comes, in this order, from: the project bound to the token; the `Fireguild-Project` header (or `?project=` in the URL), or the `Fireguild-Repo` header matched against the projects' repositories, written by `fireguild setup` from `git remote`. Without a project, the session sees only org, teams and personal.

## Tokens and service accounts

- **Personal token:** belongs to a person and an organization. Has a name, scopes, expiry, last use and can be revoked. Optionally bound to a project.
- **Service account:** a member that is not a person, created by an `admin`, for agents that run on their own (PR reviewer, curator, CI). It has a role and grants like any member, and its tokens are listed in the panel. An autonomous agent never uses a person's token.
- **Scopes:** `skills:read`, `skills:propose`, `skills:review`, `memory:read`, `memory:write`, `cards:read`, `cards:write`, `connectors:use` and `admin`. What a token can do is the intersection of its scopes with its owner's role. A personal token's default is every scope except `skills:review` and `admin`, which are asked for explicitly, because they give an agent the power to publish skills or change permissions.
- Sign-in through the browser (OAuth) issues tokens with the same scope model. Service tokens keep existing.

## People leaving

Disabling an account revokes its tokens right away. Personal skills are archived, not deleted. Their pending proposals show up in the queue for an admin to decide. Erasing a person's data on request is a separate step (`fireguild users erase`, spec 08).

## Connectors

Registering MCP servers and APIs follows the same model:

- `owner` and `admin` register the connector: address, credential mode (the organization's shared credential, or each person's account through OAuth or a personal key) and which tools are on. Only the `owner` sets, changes or removes the organization credential.
- Access is granted by project, team or person. A grant to a project applies in that project's sessions. Whoever does not administer sees on the Connectors screen what was granted to them and why.
- `owner` and `admin` pick each tool's policy (off, on, on and asking for approval) and register profiles. Approving a call belongs to whoever made it, never to an admin on their behalf.
- HTTP APIs described by OpenAPI follow the same registration, grants and credential rule; the address calls go to is part of the registration, not of the document.
- On a connector with each person's account, each one connects their own account on the Connectors screen and only that account is used in their calls. Admins see who connected, never the token.
- The credential stays in the hub, sealed. The agent never sees it (see 04).

## Where it is administered

| Where | What |
|---|---|
| CLI on the server | `fireguild orgs`, `members`, `teams`, `projects`, `tokens`, `users` (invite, disable, erase), `connectors`, `llm`, `webhooks`, `cards` |
| Panel at `/panel/` | With the OAuth sign-in: catalog, proposal queue, projects, teams, members, invitations, service accounts, tokens, connectors, models, git webhooks and the org's audit log. The superadmin has the instance page (organizations and accounts) |
| MCP tools | Reading (`whoami`, `projects_list`) and review (`skills_review`) |

Every administrative operation goes to the audit log with who, when and what. Those made in the panel carry `via: panel`.

**Invitations in the panel.** `owner` and `admin` invite people to their own org. If the account does not exist, the invitation creates it and produces the link to set the password; if it exists, the person just joins the org. It is an exception to the rule that accounts are created by the superadmin, so day-to-day work does not depend on them.

**The panel follows the matrix above.** An org's pages require being a member; a superadmin who is not a member sees only the instance page. Personal skills show up only for their owner. Revoking an OAuth sign-in in the panel ends the whole session (access and refresh).
