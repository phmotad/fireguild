# Operations

How to install, verify, upgrade, back up and monitor FireGuild in production. For a first install with `docker compose`, start with [self-host](self-host.md). To harden the installation and learn what each role sees, read the [security guide](security.md).

## One instance per database

The hub takes a lock in Postgres when it starts (decision D15). A second hub on the same database refuses to start and says why. That holds for `docker compose`, Kubernetes and any other way of running it:

- on Kubernetes, `replicas: 1` with `strategy: Recreate` (the chart already does that);
- to move to another machine, stop the old hub before starting the new one.

If the hub loses the lock's connection and another hub takes it in the meantime, it stops on its own.

## Verifying what you install

Releases and images are signed with cosign keyless (decision D17): the signature proves they came from the repository's workflow on GitHub Actions, without any key held by the author. Install [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) and check before using.

**Image:**

```sh
cosign verify ghcr.io/phmotad/fireguild:0.9.0 \
  --certificate-identity-regexp '^https://github.com/phmotad/fireguild/\.github/workflows/image\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The image also carries its SBOM (SPDX) and build provenance. To read them: `docker buildx imagetools inspect ghcr.io/phmotad/fireguild:0.9.0 --format '{{ json .SBOM }}'`.

**Release binaries, chart and SBOM:** download from the release page the files you will use, plus `SHA256SUMS` and `SHA256SUMS.sigstore.json`, and check:

```sh
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity-regexp '^https://github.com/phmotad/fireguild/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing SHA256SUMS
```

`fireguild.spdx.json` lists the binary's Go modules. When a CVE comes out, it answers "does it use library X?".

## Installing on Kubernetes (Helm)

The chart lives in `deploy/helm/fireguild` and ships with each release (`fireguild-<version>.tgz`). It does not run Postgres: use a managed one or an operator (CloudNativePG, for example) with the `pgvector` extension.

1. Create the Secret, outside git:

   ```sh
   kubectl create secret generic fireguild \
     --from-literal=FIREGUILD_DATABASE_URL='postgres://fireguild:PASSWORD@db:5432/fireguild?sslmode=require' \
     --from-literal=FIREGUILD_SECRET_KEY="$(openssl rand -base64 32)"
   ```

   Keep a copy of `FIREGUILD_SECRET_KEY` in a vault. Without it, the API keys stored in the hub no longer open.

2. Install:

   ```sh
   helm install fireguild ./fireguild-0.9.0.tgz \
     --set publicURL=https://guild.example.com \
     --set existingSecret=fireguild \
     --set ingress.enabled=true --set ingress.host=guild.example.com
   ```

3. Create the first administrator: `kubectl exec -it deploy/fireguild -- fireguild init -user you`.

What the chart does for you:

- **Locked-down container:** runs as non-root, with a read-only file system, no capabilities and no Kubernetes API token.
- **Probes:** `/healthz` for liveness, `/readyz` for readiness (the pod only gets traffic with the database up), and a long startup probe for migrations.
- **Data:** a persistent volume at `/srv/data`, with the skills, proposals, audit log and backups. It is kept even after `helm uninstall`.
- **Configuration:** `config:` in the values goes into `fireguild.yaml` (memory, models, remotes, Code Mode limits).

## Upgrading

1. Read the [CHANGELOG](../CHANGELOG.md) for the new version: the `Changed`, `Deprecated` and `Removed` sections. In beta a minor version may break something, and then says what to do ([versioning policy](versioning.md)); a patch version never does.
2. See what will migrate, with the new hub pointed at the database:

   ```sh
   fireguild migrate -check
   ```

3. Swap the image or binary and start it. Before migrating, `serve` takes a backup into `data/backups/` and checks it restores into a temporary database. If anything fails, nothing is migrated and the error says what to do.
   - If you already back up Postgres elsewhere, skip that step with `fireguild serve -skip-backup`.
   - On Kubernetes: `helm upgrade fireguild ./fireguild-<version>.tgz --reuse-values`. The old pod goes away before the new one starts.
4. Check `GET /readyz` and the version in `fireguild_build_info` (if metrics are on) or in the output of `fireguild version`.

Going back a version after migrating is not supported: restore the backup taken before the migration (below) and run the old version.

## Backup and restore

`fireguild backup -out fireguild.tar.gz` saves the database (`pg_dump`) and the data folder (skills repositories, proposals, audit log). It needs a `pg_dump` of the same major version as Postgres, which the image already has.

- **Schedule** a daily backup, off the hub's machine: a `CronJob` on Kubernetes or a cron with `docker compose exec`.
- **Test restoring** now and then, into a test database. A backup that was never restored is a hope.
- **The key is not in the backup.** `FIREGUILD_SECRET_KEY` is left out on purpose. Keep it separately: without it, the backup restores but the stored API keys do not open.

To restore, stop the hub, point `FIREGUILD_DATABASE_URL` at an **empty** database (restore never deletes data) and run:

```sh
fireguild restore -in fireguild.tar.gz
```

The database is loaded in a single transaction, and the files go through a staging folder first: a failed restore leaves everything as it was. If the data folder is not empty, the command asks for `-force`; then the previous content is kept inside it, in `.before-restore-<time>`. Then start the hub with the same `FIREGUILD_SECRET_KEY` as when the backup was taken.

## Rotating `FIREGUILD_SECRET_KEY`

Rotate it when someone who knew it leaves, when it leaked, or as routine. The hub is down for a few seconds.

1. Generate the new one: `openssl rand -base64 32`. Store it in the vault before going on.
2. Stop the hub.
3. Run, with both keys in the environment:

   ```sh
   FIREGUILD_SECRET_KEY_PREVIOUS='the current one' FIREGUILD_SECRET_KEY='the new one' fireguild secrets rekey
   ```

   The command opens each stored secret with the old key and seals it with the new one: model keys, webhook secrets and tokens, connector credentials and each person's accounts. It is a single transaction: it swaps everything or nothing. It refuses to run with the hub up and records the rotation in the audit log. If it stops halfway, run it again: it skips what is already on the new key.

4. Start the hub with the new `FIREGUILD_SECRET_KEY` and remove the previous one from the environment.

On Kubernetes: scale to zero (`kubectl scale deploy/fireguild --replicas=0`), run the command in a `kubectl run` with the same Secret plus the `FIREGUILD_SECRET_KEY_PREVIOUS` variable, update the Secret and go back to one replica.

## Monitoring

- `/healthz`: the process is alive.
- `/readyz`: the database answers.
- `/metrics`: Prometheus format, off by default and protected by a token.

The metrics, the alerts worth having and the Prometheus configuration are in [self-host, Monitoring](self-host.md#monitoring). In the chart, turn on `metrics.enabled` and, with the Prometheus Operator, `metrics.serviceMonitor.enabled`.

Besides metrics:

- **Logs:** the hub writes text to stderr. Background errors (webhooks, consolidation, embeddings) come out as `level=ERROR`.
- **Audit log:** everything that changes permissions, secrets or data goes to `data/audit.log`, and to the panel under Audit, for owners and admins.
- **Queues:** the Git webhooks screen shows deliveries that failed, with a button to retry.
