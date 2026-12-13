# Subindo o FireGuild no seu servidor

Este guia sobe o FireGuild numa VPS ou num servidor próprio com a imagem pública `ghcr.io/phmotad/fireguild`, Postgres com pgvector e Caddy com HTTPS automático. Não é preciso compilar nada.

## O que você precisa

- Um servidor Linux com Docker e o plugin Compose (`docker compose version`). Para um time pequeno, 2 vCPU e 4 GB de RAM bastam. Com modelos locais (Ollama), conte com 8 GB ou mais e, de preferência, GPU.
- Um domínio ou subdomínio (por exemplo `guild.suaempresa.com`) apontando para o IP do servidor.
- As portas 80 e 443 abertas (o Caddy usa a 80 para obter o certificado).

## 1. Baixe os arquivos de deploy

Você só precisa da pasta [deploy/](../../deploy):

```sh
mkdir fireguild && cd fireguild
for f in docker-compose.yml Caddyfile .env.example; do
  curl -fsSLO https://raw.githubusercontent.com/phmotad/fireguild/main/deploy/$f
done
cp .env.example .env
```

(Ou clone o repositório e entre em `deploy/`.)

## 2. Preencha o `.env`

```sh
FIREGUILD_DOMAIN=guild.suaempresa.com
POSTGRES_PASSWORD=$(openssl rand -hex 24)
FIREGUILD_SECRET_KEY=$(openssl rand -hex 32)
FIREGUILD_VERSION=latest
```

Gere os dois segredos com o `openssl` e cole os valores no arquivo. O compose se recusa a subir sem eles.

- **`POSTGRES_PASSWORD`**: senha do banco, usada pelos dois containers. O banco não é exposto para fora.
- **`FIREGUILD_SECRET_KEY`**: chave mestra que sela as chaves de API que as organizações cadastram no painel (AES-256-GCM). **Guarde uma cópia fora do servidor e longe dos backups.** Sem ela, as chaves gravadas não abrem e precisam ser cadastradas de novo.
- **`FIREGUILD_VERSION`**: `latest` é a última versão publicada, `edge` acompanha o branch `main`, e `1.1.0` fixa uma versão. Em produção, prefira fixar.

## 3. Suba

```sh
docker compose up -d
docker compose ps                      # os três serviços "running" / "healthy"
docker compose logs -f fireguild       # "fireguild listening"
```

Abra `https://guild.suaempresa.com/healthz`: a resposta deve ser `ok`.

## 4. Crie o primeiro administrador

```sh
docker compose exec fireguild fireguild init -user paulo -name "Paulo Silva"
docker compose exec fireguild fireguild users invite -user paulo
```

O segundo comando imprime um link de uso único. Abra-o, defina a sua senha e entre no painel em `https://guild.suaempresa.com/panel/`.

Como superadmin, no painel você cria a organização, convida as pessoas, monta times e projetos e cria tokens. Tudo também existe na CLI: `docker compose exec fireguild fireguild help`.

## 5. Conecte os agentes do time

Cada pessoa instala o binário `fireguild` na própria máquina (baixe da [página de releases](https://github.com/phmotad/fireguild/releases) ou rode `go install github.com/phmotad/fireguild/cmd/fireguild@latest`) e, dentro do repositório do projeto:

```sh
fireguild setup -server https://guild.suaempresa.com
```

Isso configura Claude Code e Cursor (use `-clients codex` ou `-clients hermes` para os outros, e `-hooks` para os hooks de Claude Code, Cursor e Codex, que gravam as sessões na memória). Nenhum token vai para arquivo: o agente faz login pelo navegador no primeiro uso.

Sem o binário, configure o cliente MCP à mão: endpoint `https://guild.suaempresa.com/mcp`, com OAuth.

## 6. Modelos de linguagem (opcional)

Sem nenhum modelo configurado, skills, memória e busca por texto já funcionam. Os modelos entram para resumos, extração de conhecimento e busca por vetores.

No painel, em **Modelos** (owners e admins da organização):

1. Adicione um provedor: OpenAI, Anthropic (Claude), Gemini, OpenRouter, Ollama ou qualquer servidor compatível com a API da OpenAI. A chave fica selada com a `FIREGUILD_SECRET_KEY`.
2. Clique em **Testar** para ver os modelos que ele oferece.
3. Escolha os modelos de cada tarefa, em ordem de preferência.
4. Em **Política**, defina o orçamento mensal, se o texto só pode ir para modelos locais e o modelo de embeddings da organização.

### Modelos abertos no próprio servidor

```sh
docker compose --profile ollama up -d
docker compose exec ollama ollama pull llama3.1:8b
docker compose exec ollama ollama pull nomic-embed-text
```

No painel, adicione o provedor **Ollama** com o endereço `http://ollama:11434/v1`. O texto nunca sai do servidor.

Com um modelo na tarefa **extract**, a consolidação diária passa a propor conhecimento a partir das notas, sessões e PRs do dia anterior (depois das 3h no fuso da memória; mude com `memory.consolidation_hour`). As propostas aparecem em Memória → Revisão.

Toda segunda-feira (mude com `memory.curation_weekday`), a curadoria semanal revisa o conhecimento. Com um modelo na tarefa **contradictions**, ela também propõe mesclas e aponta contradições; sem modelo, faz só as verificações sem LLM (código que mudou, itens sem uso, regras a promover). Ligue os webhooks de git para que ela saiba quais arquivos mudaram. As propostas ficam em Memória → Curadoria.

## Webhooks de git (opcional)

Para que cada PR mergeado vire memória do projeto:

1. Em **Projetos**, confira que o repositório está ligado ao projeto (`https://github.com/acme/site`, por exemplo).
2. Em **Git webhooks**, clique em **Turn on** no provedor. A página mostra o endereço (`https://guild.suaempresa.com/webhooks/<org>/github`) e o segredo, **uma vez só**.
3. No provedor, crie o webhook com esse endereço e esse segredo:
   - **GitHub:** Settings › Webhooks, tipo `application/json`, evento *Pull requests*.
   - **GitLab:** Settings › Webhooks, o segredo como *Secret token*, gatilho *Merge request events*.
   - **Azure DevOps:** Project settings › Service hooks › Web Hooks, eventos *Pull request created* e *Pull request updated* (qualquer mudança), autenticação básica com o segredo como senha.
4. Opcional: um token de API somente leitura, para o resumo listar os arquivos alterados e ler o diff.

Os merges recebidos aparecem na mesma tela, com o status e um link para o resumo.

## Cards

Cada projeto tem os próprios cards, sem precisar de outro sistema. Abra **Cards** no painel: o projeto começa com as colunas Backlog, To do, In progress, Review e Done, e os cards se chamam pela chave do projeto (`APP-1`, `APP-2`…). Em **Board settings**, maintainers e admins mudam as colunas e, enquanto não houver cards, a chave. Os agentes usam os cards pelas ferramentas MCP; tokens criados antes desta versão não têm os escopos `cards:read` e `cards:write` e precisam ser recriados (as sessões por OAuth recebem na próxima autorização).

Para os cards se ligarem sozinhos, nomeie branches e PRs com o id do card (`feat/APP-12-retry`, ou `Closes APP-12` na descrição do PR). Com o webhook de git ligado (veja acima), o card mostra o PR aberto e, no merge, vai para a coluna "feito" (mude em **Board settings**). No GitHub e no GitLab o webhook já manda tudo; no Azure DevOps, assine também "Pull request created" e deixe o "Pull request updated" para qualquer mudança. Os hooks de sessão (`fireguild setup -hooks`) mandam a branch: o agente sabe em qual card está e é avisado quando a branch não tem card.

O board de Cards se atualiza sozinho por SSE (`/panel/o/<org>/cards/live`). Atrás de um proxy, deixe a resposta sem buffer (o hub já manda `X-Accel-Buffering: no` para o nginx) e com tempo de leitura acima de 30 s; o hub manda uma batida a cada 25 s.

## Sessões

A tela **Sessions** mostra o que os agentes fizeram, a partir dos hooks: prompts, ferramentas e arquivos, com segredos já mascarados. Por padrão quem vê o projeto vê a linha do tempo inteira (D14). Na mesma tela, os admins mudam o padrão da organização para `summary` (sem prompts nem comandos) ou `private` (só a pessoa e os admins), e os maintainers de cada projeto podem escolher outro. Cada pessoa confere em "Mine, as others see them" o que o time vê das suas sessões.

Em **People**, a página de cada pessoa mostra a semana dela: cards em que agiu (ela ou os agentes dela), PRs desses cards, sessões e memória escrita, sempre com o que quem olha pode ver. Não há ranking nem contagem comparando pessoas.

## Conectores (opcional)

Para que os agentes do time usem outros sistemas pelo hub (o MCP do seu tracker, do monitoramento, da documentação):

1. Em **Conectores**, informe um nome curto (`tracker`), o endereço MCP do sistema e a credencial:
   - **Cada pessoa entra (OAuth):** o hub descobre o login do sistema e cada pessoa clica em "Conectar minha conta". Se o sistema não aceitar registro automático, cadastre lá um app OAuth com o endereço de retorno `https://<seu hub>/panel/connectors/callback` e informe o client ID em "Cliente OAuth".
   - **Cada pessoa dá uma chave:** cada um cola a própria chave na tela Conectores.
   - **Conta da organização:** o header (`Authorization`, `X-API-Key`) e o token. Só um owner define essa credencial.

   Credenciais exigem `FIREGUILD_SECRET_KEY` no `.env`, e o OAuth exige `FIREGUILD_PUBLIC_URL` (ou `public_url`) com o endereço do hub.
2. Na página do conector, ligue as ferramentas que os agentes podem chamar. Comece pelas que só leem.
3. Conceda o conector a um projeto, a um time ou a uma pessoa.

Na página do conector, cada ferramenta fica **Off**, **On** ou **On, asks first**. Com "asks first", cada chamada espera o OK da pessoa: no próprio cliente, quando ele sabe perguntar, ou na tela Conectores, em "Waiting for your approval". Ferramentas que podem escrever começam assim.

Com muitas ferramentas, crie **perfis** na tela Conectores (por exemplo `dev` com `tracker__*`) e configure os agentes com `fireguild setup -profile dev`. A sessão lista só as do perfil, e o agente acha as outras com `tools_search`.

Para uma API HTTP sem servidor MCP, escolha **HTTP API (OpenAPI)** e informe o endereço do documento OpenAPI 3 ou cole o documento. Cada operação vira uma ferramenta, e as chamadas vão só para o endereço base (o primeiro `servers` do documento, ou o que você informar). Pela linha de comando: `fireguild connectors add -org acme -name status -kind openapi -spec openapi.yaml -base-url https://api.exemplo.com/v1`.

Para um servidor MCP local, que roda por linha de comando (stdio), use a ponte. O `docker-compose.yml` traz um exemplo com o servidor de arquivos lendo `./shared`:

1. No `.env`, defina `FILES_BRIDGE_TOKEN` com `openssl rand -hex 32`.
2. `docker compose --profile bridge up -d`
3. Em **Conectores**, adicione um MCP com o endereço `http://files:8790/mcp` e, como conta da organização, o mesmo token.

Para outro servidor, troque o `command` do serviço `files` (e a imagem base em `deploy/bridge/Dockerfile`, se ele não for Node). O hub nunca inicia processos: o container da ponte é o isolamento do servidor.

**Code Mode** (desligado por padrão): com `FIREGUILD_CODE_MODE=true` no `.env`, os agentes ganham `code_run`, que roda TypeScript chamando as ferramentas concedidas num processo isolado, sem arquivos, rede ou variáveis, com limites de 30 s, 128 MB e 100 chamadas (mude em `code_mode.limits` no `fireguild.yaml`). Ferramentas "asks first" não rodam em código. Admins veem cada execução, com o código, em **Conectores**, em "Code runs".

Os agentes veem as ferramentas como `tracker__nome` na próxima sessão. Cada chamada aparece na página do conector. Pela linha de comando: `fireguild connectors add -org acme -name tracker -url https://... -key-env TRACKER_TOKEN`, depois `connectors enable` e `connectors grant`. Com `-auth user` (OAuth) ou `-auth user_key`, cada pessoa conecta a conta no painel; `connectors accounts` lista quem conectou.

## Configuração avançada

Para memória (fuso, redação de CPF e e-mail, pesos da busca), modelos padrão compartilhados por todas as organizações e repositórios de skills no GitHub, GitLab ou Azure Repos, crie um `fireguild.yaml` ao lado do compose a partir de [examples/fireguild.yaml](../../examples/fireguild.yaml) e descomente esta linha do `docker-compose.yml`:

```yaml
      - ./fireguild.yaml:/srv/fireguild.yaml:ro
```

Chaves de provedores definidos no arquivo vêm de variáveis, que você coloca no `.env` (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY` e as outras listadas no `.env.example`).

### Endereços internos

Conectores, provedores de modelos, embeddings e APIs dos provedores de git configurados pelas organizações só alcançam endereços públicos. Um servidor da sua rede (um GitLab, um servidor de modelos, uma API interna) precisa ser listado por você, o operador, em `FIREGUILD_EGRESS_ALLOW` no `.env` ou em `egress.allow` no `fireguild.yaml`: endereços (`10.0.0.5`), faixas (`10.0.0.0/8`) ou nomes de host (`gitlab.interno`). O compose permite os serviços `ollama` e `files`. Os endereços de modelos e embeddings configurados no `fireguild.yaml` são permitidos sem precisar listar. Uma chamada recusada diz `egress: refusing to connect to <endereço>`.

### Postgres gerenciado

O hub isola as organizações também no banco, com Row-Level Security. Ao subir, ele escreve no log como isso está valendo (`row-level security on: …`).

- Com o Postgres do compose, o usuário é superusuário. O hub cria sozinho o papel `fireguild_app` e roda as consultas com ele. Não há nada a fazer.
- Num Postgres gerenciado (RDS, Cloud SQL, Azure), use um usuário dono do banco que **não** tenha `BYPASSRLS`, e crie antes a extensão `vector` com o usuário administrador (`CREATE EXTENSION vector;`). Se o usuário tiver `BYPASSRLS`, o hub não sobe e explica o motivo.

## Exportar e apagar dados (LGPD)

Para levar tudo de uma organização (sair do FireGuild, guardar ou auditar), rode no servidor:

```sh
docker compose exec fireguild fireguild export -org acme -out /srv/data/backups/acme.tar.gz
```

O arquivo traz:

- cada tabela da organização em JSON Lines;
- a memória em markdown;
- os eventos de auditoria;
- o repositório de skills com o histórico (`git clone skills.bundle`);
- os registros de propostas.

Ficam de fora tokens, credenciais (de conectores, modelos e webhooks) e a memória privada de cada pessoa: a exportação leva o que um admin da organização vê. Mesmo assim, o arquivo tem dados pessoais do time: guarde-o como guardaria o backup.

Quando uma pessoa pede a exclusão dos dados dela:

```sh
docker compose exec fireguild fireguild users erase -user ana -confirm ana
```

É definitivo, e a exclusão fica registrada na auditoria.

- **O que é apagado:**
  - a conta, os vínculos e os tokens;
  - os eventos brutos das sessões (com os prompts);
  - as notas de trabalho, os resumos de sessão e a memória privada dela;
  - os feedbacks, as credenciais de conectores, as aprovações e as execuções de código;
  - as skills pessoais, que saem do `main` do repositório.
- **O que fica com um pseudônimo aleatório** (`erased-…`), por ser trabalho do time: decisões e fatos compartilhados, cards, execuções e chamadas.
- **O que fica como estava:**
  - o texto que ela escreveu dentro de itens compartilhados; edite o item se ele citar a pessoa;
  - o histórico do git das skills; reescrever o histórico, se o pedido exigir, é manual (`git filter-repo`);
  - os eventos antigos da auditoria, mantidos como registro legal.
- **O que impede a exclusão:** o comando recusa apagar o último dono de uma organização ou o último superadmin.

## Monitoramento

- `GET /healthz` responde `ok` enquanto o processo vive. É o que o `HEALTHCHECK` da imagem usa.
- `GET /readyz` responde `ready` quando o banco responde, e `503` quando não. Use no balanceador ou no `readinessProbe` do Kubernetes, para não mandar tráfego a um hub sem banco.
- `GET /metrics` fica desligado por padrão. Ligue com `metrics: {enabled: true}` no `fireguild.yaml` ou `FIREGUILD_METRICS=true`, e defina `FIREGUILD_METRICS_TOKEN` com um token aleatório de pelo menos 16 caracteres (`openssl rand -hex 24`). Sem o token, o hub não sobe. O Prometheus manda o token como bearer:

```yaml
scrape_configs:
  - job_name: fireguild
    scheme: https
    authorization:
      credentials_file: /etc/prometheus/fireguild-token
    static_configs:
      - targets: ["guild.example.com"]
```

As métricas não falam de pessoas, só contam; o rótulo mais fino é a organização (decisão D18):

| Métrica | O que mede |
|---|---|
| `fireguild_http_requests_total{route,code}` e `fireguild_http_request_duration_seconds{route}` | Requisições por rota (o padrão, como `GET /panel/o/{org}/cards`) e classe de status (`2xx`, `5xx`) |
| `fireguild_gateway_calls_total{org,connector,status}` e `fireguild_gateway_call_duration_seconds{org,connector}` | Chamadas às ferramentas dos conectores: `ok`, `tool_error`, `failed`, `denied`, `no_account`, `needs_approval`, `declined` |
| `fireguild_code_runs_total{result}` e `fireguild_code_run_duration_seconds` | Execuções do Code Mode: `ok`, `error`, `failed`, `busy` |
| `fireguild_queue_depth{queue,org,state}` | O que espera nas filas: `git_deliveries` (`pending`, `failed`) e `embeddings` (`pending`) |
| `fireguild_hook_events_total{org,event}` | Eventos de hook recebidos dos agentes |
| `fireguild_build_info{version}`, `process_start_time_seconds`, `go_goroutines`, `go_memstats_heap_alloc_bytes` | Versão e saúde do processo |

Alertas que valem a pena: `5xx` subindo em `fireguild_http_requests_total`; `fireguild_queue_depth{state="failed"}` acima de zero (webhooks que desistiram, veja a tela Git webhooks); `embeddings` crescendo sem parar (o provedor de embeddings está fora); `busy` no Code Mode (aumente o limite de execuções simultâneas ou a máquina).

## Backup

```sh
docker compose exec fireguild fireguild backup -out /srv/data/backups/fireguild-$(date +%F).tar.gz
docker compose cp fireguild:/srv/data/backups/fireguild-$(date +%F).tar.gz ./
```

O arquivo leva o banco, os repositórios de skills, as propostas e a auditoria. Copie-o para fora do servidor e trate-o como segredo (tem hashes de senhas e tokens e as chaves seladas). Agende com o `cron` do servidor.

Para restaurar num servidor novo: suba só o Postgres (`docker compose up -d postgres`), copie o arquivo para dentro do volume e rode `docker compose run --rm fireguild restore -in /srv/data/backups/<arquivo>`. A restauração só escreve num banco vazio. Use a mesma `FIREGUILD_SECRET_KEY` do servidor antigo.

## Atualizando

```sh
docker compose pull
docker compose up -d
```

Leia as notas da release. Para ver antes o que a versão nova muda no banco:

```sh
docker compose run --rm fireguild fireguild migrate -check
```

Quando a versão nova precisa migrar o banco, o `serve` faz isto na partida, antes de mexer em qualquer coisa:

1. Grava um backup completo em `data/backups/before-schema-<n>-<data>.tar.gz`.
2. Restaura esse backup num banco descartável ao lado do seu, roda nele as migrações novas e apaga a cópia.
3. Só então migra o banco de verdade.

Se o backup ou o teste falhar, o hub não sobe e nada é migrado. O log diz o motivo.

- Se o usuário do banco não puder criar bancos (comum em Postgres gerenciado), o hub lê o backup inteiro mas não o restaura, e avisa no log.
- Se você já faz backup por fora, suba com `fireguild serve -skip-backup`.
- Os backups ficam em `data/backups`: apague os antigos quando não precisar mais deles.

Um banco serve um hub só. Um segundo `fireguild serve` no mesmo banco recusa subir ("another FireGuild server is running on this database"). Pare o antigo antes, o que o `docker compose up -d` já faz ao trocar o container. O `fireguild migrate` também espera o servidor parar.

## Compilando a imagem você mesmo

```sh
git clone https://github.com/phmotad/fireguild && cd fireguild/deploy
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build
```

## Problemas comuns

| Sintoma | Causa provável |
|---|---|
| `set FIREGUILD_SECRET_KEY in .env` ao subir | O `.env` não foi preenchido ou não está na mesma pasta do compose |
| O FireGuild reinicia em loop com erro da chave mestra | A `FIREGUILD_SECRET_KEY` tem menos de 16 caracteres |
| Certificado não é emitido | O DNS ainda não aponta para o servidor, ou a porta 80 está fechada |
| O agente não completa o login | O endereço público difere de `FIREGUILD_DOMAIN`; o OAuth usa esse endereço |
| "Too many failed attempts" no login | A conta errou a senha 5 vezes seguidas (ou o endereço, 20): a espera começa em 1 minuto e dobra até 1 hora. Espere o tempo indicado; a auditoria mostra de onde vieram as tentativas |
| Todo mundo bloqueado ao mesmo tempo | O hub está atrás de um proxy sem `FIREGUILD_TRUST_PROXY=true` e vê o endereço do proxy para todos. O compose já liga essa opção |
| `pull access denied` na imagem | O pacote ainda não foi publicado ou está privado; use o build local acima |
| Modelos: "no master key" no painel | O container subiu sem `FIREGUILD_SECRET_KEY` |
