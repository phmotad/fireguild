# Security policy

FireGuild holds credentials (connector secrets, OAuth tokens, API keys) and
team memory, so we take reports seriously and answer them first.

## Supported versions

| Version            | Security fixes                         |
|--------------------|----------------------------------------|
| latest minor (1.x) | yes                                    |
| previous minor     | critical and high, for 3 months        |
| 0.x                | no: upgrade to 1.x                     |

## Reporting a vulnerability

**Do not open a public issue, discussion or pull request.**

Report it privately through GitHub: on the repository, open
**Security → Report a vulnerability** (private vulnerability reporting).
Only the maintainers see the report.

Please include:

- the version (`fireguild version`) and how it is deployed;
- what an attacker can do, and what they need first (an account, a role, a
  token with which scopes, network access);
- steps or a proof of concept against your own instance;
- whether you want to be credited, and how.

Never test against an instance you do not run, and do not read, change or
keep other people's data beyond what proves the issue.

## What happens next

| Step                                       | Deadline                  |
|--------------------------------------------|---------------------------|
| We confirm we received it                  | 3 business days           |
| First assessment (valid? severity?)        | 10 business days          |
| Fix released, critical or high             | 30 days after assessment  |
| Fix released, medium or low                | next minor release        |
| Public advisory (GitHub Security Advisory, CVE when it applies) | with the fix, at most 90 days after the report |

We keep you informed at each step, agree the disclosure date with you, and
credit you in the advisory unless you prefer not to be named. If a deadline
slips, we tell you why and the new date.

## What is in scope

The `fireguild` binary and container image, the MCP server, the OAuth
authorization server, the panel, webhooks and hooks, the CLI, and the
release artifacts (signatures, SBOM). Reports about a dependency are
welcome when FireGuild reaches the vulnerable code.

Out of scope: findings that need an already compromised host or database,
an admin acting within their role, denial of service by sheer volume, and
missing hardening that the deployment guide asks the operator to add (for
example TLS in front of the hub).

## How we keep it safe

- `govulncheck` runs on every change and weekly in CI.
- Failed sign-ins lock the account and the address for a growing wait,
  and every failure and lock is in the audit log.
- The threat model is in [`docs/spec/08-security-and-privacy.md`](docs/spec/08-security-and-privacy.md),
  and the hardening guide in [`docs/security.md`](docs/security.md).
