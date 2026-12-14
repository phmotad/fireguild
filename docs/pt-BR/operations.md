# Operação

Como instalar, conferir, atualizar, guardar e monitorar um FireGuild em produção. Para a primeira instalação com `docker compose`, comece pelo [self-host](self-host.md). Para endurecer a instalação e saber o que cada papel vê, leia o [guia de segurança](security.md).

## Uma instância por banco

O hub pega uma trava no Postgres ao subir (decisão D15). Um segundo hub no mesmo banco se recusa a subir e diz por quê. Isso vale para o `docker compose`, para o Kubernetes e para qualquer outro jeito de rodar:

- no Kubernetes, `replicas: 1` com `strategy: Recreate` (o chart já faz assim);
- para trocar de máquina, pare o hub antigo antes de subir o novo.

Se o hub perder a conexão da trava e outro hub a pegar nesse meio tempo, ele para sozinho.

## Conferir o que você instala

Releases e imagens são assinadas com cosign keyless (decisão D17): a assinatura prova que vieram do workflow do repositório no GitHub Actions, sem nenhuma chave guardada pelo autor. Instale o [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) e confira antes de usar.

**Imagem:**

```sh
cosign verify ghcr.io/phmotad/fireguild:0.9.1 \
  --certificate-identity-regexp '^https://github.com/phmotad/fireguild/\.github/workflows/image\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

A imagem também carrega o SBOM (SPDX) e a proveniência do build. Para ler: `docker buildx imagetools inspect ghcr.io/phmotad/fireguild:0.9.1 --format '{{ json .SBOM }}'`.

**Binários, chart e SBOM da release:** baixe da página da release os arquivos que vai usar, mais `SHA256SUMS` e `SHA256SUMS.sigstore.json`, e confira:

```sh
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity-regexp '^https://github.com/phmotad/fireguild/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing SHA256SUMS
```

O `fireguild.spdx.json` lista os módulos Go do binário. Quando sair uma CVE, ele responde "usa a biblioteca X?".

## Instalar no Kubernetes (Helm)

O chart está em `deploy/helm/fireguild` e vai junto de cada release (`fireguild-<versão>.tgz`). Ele não sobe Postgres: use um gerenciado ou um operador (CloudNativePG, por exemplo) com a extensão `pgvector`.

1. Crie o Secret, fora do Git:

   ```sh
   kubectl create secret generic fireguild \
     --from-literal=FIREGUILD_DATABASE_URL='postgres://fireguild:SENHA@db:5432/fireguild?sslmode=require' \
     --from-literal=FIREGUILD_SECRET_KEY="$(openssl rand -base64 32)"
   ```

   Guarde uma cópia da `FIREGUILD_SECRET_KEY` num cofre. Sem ela, as chaves de API guardadas no hub não abrem mais.

2. Instale:

   ```sh
   helm install fireguild ./fireguild-0.9.1.tgz \
     --set publicURL=https://guild.example.com \
     --set existingSecret=fireguild \
     --set ingress.enabled=true --set ingress.host=guild.example.com
   ```

3. Crie o primeiro administrador: `kubectl exec -it deploy/fireguild -- fireguild init -user voce`.

O que o chart faz por você:

- **Contêiner fechado:** roda sem root, com o sistema de arquivos só de leitura, sem capacidades e sem token da API do Kubernetes.
- **Probes:** `/healthz` na liveness, `/readyz` na readiness (o pod só recebe tráfego com o banco no ar), e uma startup probe longa para as migrações.
- **Dados:** um volume persistente em `/srv/data`, com as skills, as propostas, a auditoria e os backups. Ele fica guardado mesmo depois de um `helm uninstall`.
- **Configuração:** `config:` nos values entra no `fireguild.yaml` (memória, modelos, remotes, limites do Code Mode).

## Atualizar

1. Leia o [CHANGELOG](../../CHANGELOG.md) da versão nova: as seções `Changed`, `Deprecated` e `Removed`. No beta uma versão menor pode quebrar algo, e então diz o que fazer ([política de versões](versioning.md)); uma de correção nunca quebra.
2. Veja o que vai migrar, com o hub novo apontado para o banco:

   ```sh
   fireguild migrate -check
   ```

3. Troque a imagem ou o binário e suba. Antes de migrar, o `serve` faz um backup em `data/backups/` e confere que ele restaura num banco temporário. Se algo falhar, nada é migrado e o erro diz o que fazer.
   - Quem já faz backup do Postgres por fora pode pular esse passo com `fireguild serve -skip-backup`.
   - No Kubernetes: `helm upgrade fireguild ./fireguild-<versão>.tgz --reuse-values`. O pod antigo sai antes de o novo subir.
4. Confira `GET /readyz` e a versão em `fireguild_build_info` (se as métricas estiverem ligadas) ou na saída de `fireguild version`.

Voltar uma versão depois de migrar não é suportado: restaure o backup tirado antes da migração (abaixo) e rode a versão antiga.

## Backup e restauração

`fireguild backup -out fireguild.tar.gz` guarda o banco (`pg_dump`) e a pasta de dados (repositórios de skills, propostas, auditoria). Precisa do `pg_dump` da mesma versão maior do Postgres, que a imagem já traz.

- **Agende** um backup diário, fora da máquina do hub: um `CronJob` no Kubernetes ou um cron com `docker compose exec`.
- **Teste a restauração** de vez em quando, num banco de teste. Um backup que nunca foi restaurado é uma esperança.
- **A chave não vai no backup.** A `FIREGUILD_SECRET_KEY` fica fora dele de propósito. Guarde-a separada: sem ela, o backup restaura, mas as chaves de API guardadas não abrem.

Para restaurar, pare o hub, aponte `FIREGUILD_DATABASE_URL` para um banco **vazio** (o restore nunca apaga dados) e rode:

```sh
fireguild restore -in fireguild.tar.gz
```

O banco é carregado numa transação só, e os arquivos passam antes por uma pasta temporária: um restore que falha deixa tudo como estava. Se a pasta de dados não estiver vazia, o comando pede `-force`; aí o conteúdo anterior fica guardado dentro dela, em `.before-restore-<data>`. Depois, suba o hub com a mesma `FIREGUILD_SECRET_KEY` de quando o backup foi feito.

## Trocar a `FIREGUILD_SECRET_KEY`

Troque quando alguém que a conhecia sair, quando ela tiver vazado, ou por rotina. O hub fica parado por alguns segundos.

1. Gere a nova: `openssl rand -base64 32`. Guarde-a no cofre antes de seguir.
2. Pare o hub.
3. Rode, com as duas chaves no ambiente:

   ```sh
   FIREGUILD_SECRET_KEY_PREVIOUS='a atual' FIREGUILD_SECRET_KEY='a nova' fireguild secrets rekey
   ```

   O comando abre cada segredo guardado com a chave antiga e o sela com a nova: chaves de modelos, segredos e tokens de webhooks, credenciais de conectores e as contas de cada pessoa. É uma transação só: ou troca tudo, ou nada. Ele se recusa a rodar com o hub no ar e registra a troca na auditoria. Se parar no meio, pode rodar de novo, porque pula o que já está com a chave nova.

4. Suba o hub com a nova `FIREGUILD_SECRET_KEY` e apague a anterior do ambiente.

No Kubernetes: escale para zero (`kubectl scale deploy/fireguild --replicas=0`), rode o comando num `kubectl run` com o mesmo Secret mais a variável `FIREGUILD_SECRET_KEY_PREVIOUS`, atualize o Secret e volte para uma réplica.

## Monitorar

- `/healthz`: o processo vive.
- `/readyz`: o banco responde.
- `/metrics`: formato do Prometheus, desligado por padrão e protegido por token.

As métricas, os alertas que valem a pena e a configuração do Prometheus estão em [self-host, Monitoramento](self-host.md#monitoramento). No chart, ligue `metrics.enabled` e, com o Prometheus Operator, `metrics.serviceMonitor.enabled`.

Além das métricas:

- **Logs:** o hub escreve em texto no stderr. Erros de fundo (webhooks, consolidação, embeddings) saem como `level=ERROR`.
- **Auditoria:** tudo o que muda permissões, segredos ou dados fica em `data/audit.log`, e no painel em Auditoria, para donos e admins.
- **Filas:** a tela Git webhooks mostra as entregas que falharam, com o botão de tentar de novo.
