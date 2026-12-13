# Release checklist

What to do before tagging a version. The CI publishes everything from the tag (images, binaries, chart, SBOM, signatures); the author pushes the tag.

## Every release

1. **Main is green.** `go vet ./...`, `go test ./...` (with `FIREGUILD_TEST_DATABASE_URL` set, so the database tests run), `govulncheck ./...` and the `helm` CI job.
2. **Contract.** `git diff <previous tag> -- '**/testdata/contract/'` shows only additions for a minor or patch version. Anything removed or changed needs a major version and a past deprecation ([versioning](versioning.md)).
3. **CHANGELOG.** Move `Unreleased` into a new `## [x.y.z] - YYYY-MM-DD` section, keep an empty `Unreleased` on top, and update the compare links at the bottom. Every `Deprecated` entry says what to use instead.
4. **Chart.** Set `version` and `appVersion` in `deploy/helm/fireguild/Chart.yaml` to the new version. A chart change that is not backward compatible for its values also needs a major chart version.
5. **Docs.** The version in the examples (`FIREGUILD_VERSION` in [self-host](self-host.md), image tags and `fireguild-<version>.tgz` in [operations](operations.md)) matches. New configuration keys, variables, commands and metrics are documented.
6. **Upgrade test.** Restore a backup of the previous version into an empty database, start the new version on it and check that the pre-migration backup and migration pass (`fireguild migrate -check`, then `serve`).
7. **Tag.** `git tag -s vX.Y.Z -m "FireGuild X.Y.Z"` and `git push origin vX.Y.Z`.
8. **After the CI.** On the release page: binaries, `fireguild-X.Y.Z.tgz`, `fireguild.spdx.json`, `SHA256SUMS` and `SHA256SUMS.sigstore.json` are there. Run the `cosign verify` and `cosign verify-blob` commands from [operations](operations.md#verifying-what-you-install) against the published artifacts. Paste the CHANGELOG section into the release notes.
9. **Security fixes.** If the release fixes a reported vulnerability, publish the GitHub Security Advisory with it ([SECURITY.md](../SECURITY.md)).

## Before the first public release

Only once, before the repository is opened:

- [x] **Name (D1):** checked on 2026-12-08 (GitHub, Go module path, npm, container names, domains, and no INPI registration).
- [x] **Repository:** create `github.com/phmotad/fireguild`, push `main`, protect the branch (required PR review, required CI checks, no force pushes). Public since 2026-12-08; `main` requires one review and the `test`, `vulncheck` and `helm` checks, with no force pushes or deletion. Admins can still push directly.
- [x] **Security:** turn on private vulnerability reporting (Settings › Security), Dependabot alerts and secret scanning. Done on 2026-12-08, with Dependabot security updates and secret-scanning push protection.
- [x] **Packages:** after the first image build, make `ghcr.io/phmotad/fireguild` public and link it to the repository. Public since 2026-12-08, and anonymous pulls work.
- [x] **History:** look over the history for secrets and personal data (`git log -p`, a secret scanner) before pushing; the history becomes public.
- [x] **README:** the links in [README.md](../README.md) and [README.pt-BR.md](../README.pt-BR.md) work on GitHub.
- [x] **First tag** following the steps above: `v1.0.0` and `v1.1.0`, later withdrawn; the line restarts at `v0.9.0` (D19).
