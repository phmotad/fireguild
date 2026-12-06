---
name: review-pr
description: Review a pull request against its card - correctness, tests, security and scope - and report findings ranked by severity.
tags: [code-review, quality]
---

# Review a pull request

1. Read the linked card first; the PR must do what it asks and nothing more.
2. Check correctness: edge cases, error paths, concurrency, data migrations.
3. Check tests: new behaviour is covered and the tests would fail without the change.
4. Check security: input validation, secrets, authorization on every new endpoint.
5. Report findings most severe first, each with file:line and a concrete failure scenario.
6. Approve only when nothing blocking is left; list nits separately.
