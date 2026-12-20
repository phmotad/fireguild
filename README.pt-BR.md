# FireGuild

[English](README.md) · **Português**

**Um endpoint MCP por organização: skills padronizadas, memória compartilhada e o trabalho dos agentes visível para o time.**

Projeto open source pessoal. Ele não pertence a nenhuma empresa nem é derivado de produto de empresa.

> Estado: **beta**, 0.9.2. Ainda sem uso em produção por nenhum time: experimente, e conte com mudanças no contrato antes da 1.0 ([versões](docs/pt-BR/versioning.md)). O que já tem: skills, memória do time, painel, modelos de linguagem, conectores, cards, isolamento por RLS, métricas, chart do Helm e releases assinadas; interface e documentação também em português. Licença: [MIT](LICENSE). O que muda em cada versão está no [CHANGELOG](CHANGELOG.md), e como funcionam as versões e o contrato, em [docs/versioning.md](docs/pt-BR/versioning.md). Achou uma falha de segurança? Veja [SECURITY.md](SECURITY.md), nunca uma issue pública. Servidor em Go, imagem pública em `ghcr.io/phmotad/fireguild`.
>
> Os guias e as specs estão em português em [docs/pt-BR](docs/pt-BR) (o original em inglês fica em [docs](docs)). O painel, as telas de login e a CLI falam português: o painel segue o idioma do navegador e tem a troca na barra lateral; a CLI usa `FIREGUILD_LANG=pt-BR` ou o locale do sistema (decisão D3).

**Por que existe, para que serve e o que resolve:** [docs/why-fireguild.md](docs/pt-BR/why-fireguild.md). **Subir no seu servidor:** [docs/self-host.md](docs/pt-BR/self-host.md). **Operar em produção** (Helm, assinaturas, atualizar, backup, trocar a chave): [docs/operations.md](docs/pt-BR/operations.md). **Endurecer e saber o que cada papel vê:** [docs/security.md](docs/pt-BR/security.md).

## Subindo em 5 comandos

```sh
mkdir fireguild && cd fireguild
for f in docker-compose.yml Caddyfile .env.example; do curl -fsSLO https://raw.githubusercontent.com/phmotad/fireguild/main/deploy/$f; done
cp .env.example .env            # domínio, senha do Postgres e chave mestra (openssl rand -hex 32)
docker compose up -d            # FireGuild + Postgres/pgvector + Caddy com HTTPS
docker compose exec fireguild fireguild init -user voce -name "Seu Nome"
```

Depois, `docker compose exec fireguild fireguild users invite -user voce` gera o link para definir a senha e entrar no painel. Modelos abertos no próprio servidor: `docker compose --profile ollama up -d`. O passo a passo completo, com backup, atualização e problemas comuns, está em [docs/self-host.md](docs/pt-BR/self-host.md).

## Problema

Times que usam agentes de código (Claude Code, Cursor, Codex) e agentes pessoais (Hermes, OpenClaw) esbarram em quatro problemas:

- **Skills espalhadas.** Cada pessoa tem uma cópia na própria máquina, com versões diferentes. Ninguém sabe qual é a correta.
- **Memória isolada.** O que um agente aprende fica na sessão ou na máquina de uma pessoa. O agente do colega repete o mesmo erro no dia seguinte.
- **Integrações duplicadas.** Cada pessoa configura seus próprios MCPs, com credenciais próprias e sem auditoria.
- **Trabalho invisível.** O time não vê o que os agentes estão fazendo, em qual card, com qual resultado.

## Proposta

Um servidor que a organização hospeda (self-host):

1. **Hub de skills.** Serve as skills por MCP, por ferramentas e recursos `skill://` (a extensão oficial Skills entra quando o SDK de Go suportar). Agentes podem *propor* skills, e a publicação passa por revisão.
2. **Memória do time.** Memória de trabalho de curto prazo e memória de longo prazo com busca híbrida (BM25 + vetor + RRF, mais grafo leve). Tem consolidação automática e curadoria com revisão humana.
3. **Gateway.** Um único endpoint MCP com OAuth 2.1, que agrega os conectores da organização. Code Mode é opcional, rodando em sandbox.
4. **Painel do time.** Cards do próprio hub ligados a branches, PRs e sessões de agentes, com linha do tempo das sessões e visibilidade escolhida pelo time.

## Documentos da especificação

| # | Documento | Assunto |
|---|---|---|
| 01 | [Visão e escopo](docs/pt-BR/spec/01-vision-and-scope.md) | Problema, princípios, público, não-objetivos |
| 02 | [Arquitetura](docs/pt-BR/spec/02-architecture.md) | Componentes, fluxos, stack |
| 03 | [Hub de skills](docs/pt-BR/spec/03-skills-hub.md) | Extensão Skills do MCP, propostas, camadas, onboarding |
| 04 | [Gateway, auth e Code Mode](docs/pt-BR/spec/04-gateway-auth-code-mode.md) | OAuth 2.1, multi-tenant, conectores, sandbox |
| 05 | [Memória](docs/pt-BR/spec/05-memory.md) | Camadas, modelo de dados, ingestão, busca híbrida |
| 06 | [Curadoria](docs/pt-BR/spec/06-curation.md) | Portão de gravação, ciclo de vida, agente curador, fila de revisão |
| 07 | [Painel do time](docs/pt-BR/spec/07-team-panel.md) | Board, sessões, privacidade |
| 08 | [Segurança e privacidade](docs/pt-BR/spec/08-security-and-privacy.md) | Modelo de ameaças e controles |
| 09 | [Roadmap](docs/pt-BR/spec/09-roadmap.md) | Versões v0.1 a v1.0 e critérios de pronto |
| 10 | [Decisões](docs/pt-BR/spec/10-decisions.md) | O que foi decidido e por quê |
| 11 | [Projetos e permissões](docs/pt-BR/spec/11-projects-and-permissions.md) | Superadmin, papéis, projetos, concessões, tokens e contas de serviço |

## Onde roda

O FireGuild é um **servidor**. A organização sobe numa VPS ou num servidor próprio (`docker compose up` com a imagem pública: hub + Postgres + Caddy), e o time inteiro conecta pela URL dele. Cada pessoa autentica com a própria conta, e todos os agentes falam com o mesmo endpoint.

## Memória completa no próprio hub

O hub guarda as três camadas de memória no servidor: a de trabalho (curto prazo, por pessoa), a episódica e a semântica (longo prazo, do time). Ele não depende de nenhum motor de memória local. Ver [05-memory.md](docs/pt-BR/spec/05-memory.md).

O [FireMemory](https://github.com/phmotad/firememory), do mesmo autor, é um projeto separado e independente: uma memória local de uma pessoa, guardada em arquivo `.fbrain`.

## Rodando

O que já funciona:

- Um endpoint MCP (`/mcp`, Streamable HTTP) que atende várias organizações.
- Cadastro em Postgres: contas, **superadmin**, organizações, membros com papel (`owner`, `admin`, `member`, `guest`), times, **projetos** com repositórios e concessões, contas de serviço e tokens com escopo, validade e projeto fixo. O modelo está em [11-projects-and-permissions.md](docs/pt-BR/spec/11-projects-and-permissions.md).
- Skills em camadas org → time → projeto → pessoa num repositório git, com busca BM25.
- Propostas feitas pelos próprios agentes (cada uma vira um branch; aprovar faz merge), com revisão por quem mantém a camada.
- Login por **OAuth 2.1** embutido: o agente abre o navegador no primeiro uso, a pessoa entra e consente. Detalhes em [04](docs/pt-BR/spec/04-gateway-auth-code-mode.md).
- `fireguild setup`, que configura Claude Code, Cursor, Codex e Hermes na máquina do dev, e opcionalmente os hooks de Claude Code, Cursor e Codex.
- **Painel** em `/panel/`: catálogo, fila de propostas com aprovação, memória (busca, curadoria e avaliação), projetos, times, membros, convites, tokens e auditoria, cada um com as permissões do [11](docs/pt-BR/spec/11-projects-and-permissions.md).
- **Propostas como PR** no GitHub, GitLab ou Azure Repos, quando a org tem remoto: aprovar faz o merge lá, e o que é mergeado direto no forge chega ao hub sozinho.
- **Backup e restauração** de tudo (banco, repositórios de skills, propostas e auditoria) com o servidor rodando.
- Auditoria de tudo o que é administrativo.
- **Memória do time** (v0.2): notas de trabalho, decisões, gotchas, regras e fatos, com versões, redação de segredos e busca híbrida (texto, vetor e grafo, fundidos por RRF). Embeddings por qualquer API compatível com a da OpenAI (bloco `memory:` em [examples/fireguild.yaml](examples/fireguild.yaml)).

**Modelos de linguagem** (v0.3): cada organização escolhe os provedores (OpenAI, Claude, Gemini, OpenRouter, Ollama com Llama ou Qwen, ou qualquer servidor compatível) e os modelos de cada tarefa, em ordem de preferência, na tela **Modelos** do painel ou com `fireguild llm`. As chaves ficam seladas com `FIREGUILD_SECRET_KEY`, o texto passa pela redação antes de sair, e há orçamento mensal e a opção de usar só modelos locais. Detalhes na decisão D13 de [10](docs/pt-BR/spec/10-decisions.md).

**Consolidação diária** (v0.3): toda madrugada, o modelo da organização lê as notas de trabalho, sessões e PRs do dia anterior e propõe decisões, armadilhas, regras e fatos como rascunhos. O que vem das notas privadas de uma pessoa aparece primeiro só para ela, que decide compartilhar; o resto vai para a fila dos curadores em Memória → Revisão. Detalhes em [05](docs/pt-BR/spec/05-memory.md).

**Curadoria semanal** (v0.3): uma vez por semana, o hub põe em revisão o que fala de arquivos que os PRs removeram ou mudaram muito, arquiva o que ninguém usa há 90 dias e tem baixa confiança (com desfazer), propõe regras a partir do que o time esbarra repetidas vezes e pede ao modelo da organização para mesclar itens repetidos e apontar contradições, sem escolher quem está certo. Os curadores decidem em Memória → Curadoria, com o diff de cada proposta, aprovação em lote para o que é de risco baixo ou médio, métricas da memória e o custo de modelos por semana. Detalhes em [06](docs/pt-BR/spec/06-curation.md).

**Webhooks de git** (v0.3): quando um PR é mergeado no GitHub, GitLab ou Azure DevOps, o hub escreve um resumo dele (`pr_summary`) na memória do projeto do repositório, ligado aos arquivos, ao commit e ao card. Ligue na tela **Git webhooks** do painel ou com `fireguild webhooks enable -org acme -provider github`. Detalhes em [05](docs/pt-BR/spec/05-memory.md).

**Cards** (v0.5): cada projeto tem os próprios cards (`APP-12`), em colunas, com responsável e etiquetas. As pessoas usam a tela **Cards** ou `fireguild cards`; os agentes abrem, movem e leem cards pelas ferramentas `cards_list`, `card_get`, `card_create` e `card_update`, com as permissões do projeto. Branch, PR e sessão de agente que nomeiam o card (`feat/APP-12-retry`) se ligam a ele sozinhos, e o merge leva o card para Done. O board mostra branch, PR e quem tem agente trabalhando em cada card, aceita arrastar e se atualiza sozinho. A tela **Sessions** mostra a linha do tempo de cada sessão de agente, com a visibilidade que a organização e o projeto escolherem (completa, resumo ou privada), e cada pessoa vê o que os outros veem das suas sessões. A tela **People** mostra a semana de cada pessoa (cards, PRs, sessões e memória), sem ranking. Detalhes em [07](docs/pt-BR/spec/07-team-panel.md).

**Conectores** (v0.4): owners e admins cadastram outros servidores MCP (tracker, monitoramento, documentação) e APIs HTTP descritas por OpenAPI, cujas operações viram ferramentas, na tela **Conectores** ou com `fireguild connectors`, ligam as ferramentas que os agentes podem chamar e as concedem a projetos, times ou pessoas. O hub chama o servidor com a conta de cada pessoa ("Conectar minha conta" por OAuth, ou uma chave pessoal) ou com a credencial da organização, sempre guardadas seladas e nunca com o token do agente, retém uma ferramenta se o servidor mudar a descrição dela, pede a aprovação da pessoa antes de ferramentas que escrevem e registra cada chamada. Perfis e `tools_search` evitam despejar centenas de ferramentas no agente. Servidores MCP locais (stdio) entram pelo `fireguild bridge`, que roda num container ao lado do hub. Com **Code Mode** (`FIREGUILD_CODE_MODE=true`), o agente escreve TypeScript que encadeia as ferramentas num sandbox (`code_run`) e recebe só o resultado. Detalhes em [04](docs/pt-BR/spec/04-gateway-auth-code-mode.md).

Os agentes usam a memória pelas ferramentas `session_context`, `memory_search`, `memory_record`, `working_note_append` e outras (lista em [05](docs/pt-BR/spec/05-memory.md)). Com os **hooks** do Claude Code, do Cursor ou do Codex (`fireguild setup -hooks`), o hub grava os eventos da sessão, já sem segredos, e no fim dela um resumo privado (o que foi pedido, arquivos, comandos, falhas). No início de cada sessão o agente recebe o contexto do projeto.

No painel, **Memória** mostra o que o time sabe, com busca, histórico, feedback e a fila de revisão de quem cura. A qualidade da busca é medida por um **conjunto de referência**: perguntas reais e os itens que deveriam responder, que entram sozinhas quando alguém marca um item como útil para uma pergunta. `fireguild eval run -org acme` mede hit@5 e MRR e compara com a rodada anterior (detalhes em [06](docs/pt-BR/spec/06-curation.md)).

### Primeiros passos (compilando)

Para desenvolver ou testar sem Docker para o hub, ele precisa de um Postgres 17 com `pgvector`:

```sh
docker run -d --name fireguild-pg -p 127.0.0.1:5432:5432 \
  -e POSTGRES_USER=fireguild -e POSTGRES_PASSWORD=fireguild pgvector/pgvector:pg17
export FIREGUILD_DATABASE_URL='postgres://fireguild:fireguild@127.0.0.1:5432/fireguild?sslmode=disable'
```

```sh
go build -o fireguild ./cmd/fireguild
./fireguild init -user paulo -name "Paulo"            # primeiro superadmin
./fireguild orgs add -org acme -name Acme -owner paulo
./fireguild users add -user ana -name Ana
./fireguild members set -org acme -user ana -role member
./fireguild teams add -org acme -team backend
./fireguild teams member -org acme -team backend -user ana -role maintainer
./fireguild projects add -org acme -project site -repo git@github.com:acme/site.git -visibility private
./fireguild projects grant -org acme -project site -subject team:backend -role maintainer
./fireguild users invite -user paulo                 # link para você definir a senha
./fireguild serve                                    # painel em http://localhost:8080/panel/
```

Atrás de um proxy, defina `public_url` (ou `FIREGUILD_PUBLIC_URL=https://guild.exemplo.com`) para o issuer e o recurso do OAuth saírem com o endereço público. `fireguild help` lista todos os comandos. Numa VPS, use [deploy/](deploy) com a imagem pública (guia em [docs/self-host.md](docs/pt-BR/self-host.md)) e administre com `docker compose exec fireguild fireguild <comando>`.

### Conectando um agente

Na máquina do dev, dentro do repositório:

```sh
fireguild setup -server https://guild.exemplo.com              # Claude Code e Cursor
fireguild setup -server https://guild.exemplo.com -clients codex -project site
fireguild setup -server https://guild.exemplo.com -dry-run     # só mostra
fireguild setup -server https://guild.exemplo.com -clients claude-code,cursor,codex -hooks   # com hooks
fireguild setup -server https://guild.exemplo.com -clients hermes -project site # Hermes
```

Hooks e Hermes não fazem login pelo navegador: leem o token de `$FIREGUILD_TOKEN`. Crie um no painel (Tokens) com `memory:write` e defina a variável no seu perfil de shell (ou em `~/.hermes/.env`). Os hooks ficam em arquivos pessoais, fora do git: `.claude/settings.local.json` no projeto, `~/.cursor/hooks.json` e `~/.codex/hooks.json`. Os dois últimos servem todas as pastas: o projeto sai do `git remote` de cada uma.

O setup grava o endpoint e o header `Fireguild-Repo` (tirado do `git remote`); o hub acha o projeto pelo repositório. Nenhum token vai para arquivo: o agente faz login OAuth no primeiro uso. Para hooks, CI ou clientes sem OAuth, crie um token (`fireguild tokens new -org acme -user ana -name ci -ttl 90d`) e use `-token-env FIREGUILD_TOKEN`, que faz a config ler o token da variável.

Sem o setup: endpoint `https://<host>/mcp`, OAuth ou `Authorization: Bearer <token>`, e `Fireguild-Project: <slug>` ou `Fireguild-Repo: <url>` para escolher o projeto. Um token criado com `-project` já fica preso a ele.

| Ferramenta | Faz | Escopo |
|---|---|---|
| `whoami` | Seu papel, times, projetos, escopos e o projeto da sessão | — |
| `projects_list` | Projetos que você pode usar, com seu papel e os repositórios | — |
| `skills_list` | Skills que valem pra você, já resolvidas entre as camadas | `skills:read` |
| `skills_search` | As skills mais relevantes pra uma tarefa | `skills:read` |
| `skills_read` | Um arquivo de skill pela URI `skill://`; no `SKILL.md` devolve o manifesto | `skills:read` |
| `skills_propose` | Skill nova ou nova versão; baixo risco na camada pessoal publica na hora | `skills:propose` |
| `skills_remove` | Propõe remover uma skill publicada, revisada como qualquer proposta | `skills:propose` |
| `skills_proposals` | Suas propostas e as que você pode revisar | — |
| `skills_review` | Aprova ou rejeita uma proposta numa camada que você pode revisar, inclusive as suas | `skills:review` |

O token pessoal padrão tem todos os escopos menos `skills:review` e `admin`. Revisar exige pedir `skills:review` ao criar o token, de propósito: dar a um agente o poder de publicar skills é uma decisão explícita.

Skills de partida estão em [examples/skills](examples/skills).

### Skills num repositório do GitHub, GitLab ou Azure Repos

No `fireguild.yaml` (exemplo em [examples/fireguild.yaml](examples/fireguild.yaml)):

```yaml
remotes:
  acme:
    provider: github            # github | gitlab | azure
    url: https://github.com/acme/skills.git
    token_env: FIREGUILD_ACME_GIT_TOKEN
```

O token precisa escrever no repositório e nos PRs. Ao subir, o hub liga o repositório local ao remoto; se as histórias divergirem, ele avisa e você decide com `fireguild remote attach -org acme -adopt`. Quem pode mergear no forge também publica skills: use `CODEOWNERS` e revisão obrigatória lá. Detalhes em [03](docs/pt-BR/spec/03-skills-hub.md).

### Backup

```sh
fireguild backup -out /backups/fireguild-$(date +%F).tar.gz     # com o servidor rodando
fireguild restore -in /backups/fireguild-2026-12-06.tar.gz        # com o servidor parado
```

O backup leva um `pg_dump` do banco, então `pg_dump` e `pg_restore` precisam estar instalados (a imagem Docker já traz). A restauração só escreve num banco **vazio**: crie um banco novo, ou apague e recrie o antigo, e aponte `database_url` para ele.

No Docker: `docker compose exec fireguild fireguild backup -out /srv/data/backups/fg.tar.gz` (a pasta `backups/` do `data_dir` nunca entra no próprio backup) e copie o arquivo para fora da VPS. O arquivo tem os hashes de senhas e tokens: guarde como segredo.

### Testes

Os testes usam um Postgres de verdade, com um banco novo por teste:

```sh
docker run -d --name fireguild-pg -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=fireguild -e POSTGRES_PASSWORD=fireguild pgvector/pgvector:pg17
export FIREGUILD_TEST_DATABASE_URL='postgres://fireguild:fireguild@127.0.0.1:55432/fireguild?sslmode=disable'
export FIREGUILD_TEST_PG_CONTAINER=fireguild-pg   # só se pg_dump não estiver instalado
go test ./...
```
