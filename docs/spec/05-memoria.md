# 05: Memória

## Três camadas

| Camada | O que guarda | Vida útil | Quem escreve |
|---|---|---|---|
| **Trabalho** (curto prazo) | O que a pessoa está fazendo agora: notas da sessão, tarefa atual, próximos passos | Dia ou semana, depois é consolidada | O agente, durante a sessão (`working_note_append`), e os hooks |
| **Episódica** | O que aconteceu: sessões, commits, PRs, cards, conversas, ligados por hash e id | Longa, com resumo e arquivamento progressivos | Ingestão (hooks e webhooks) e o resumidor de PR |
| **Semântica e procedural** | O que o time sabe: decisões, gotchas, regras, fatos do domínio, conhecimento sobre módulos | Longa, enquanto for válido | Consolidação (como proposta) e agentes (`memory_record`), sempre passando pela curadoria (06) |

A memória de trabalho é um **documento markdown por pessoa, por projeto e por dia**, guardado no hub. Ela é privada para a pessoa por padrão, e o time vê um resumo. Na consolidação, o que importa sobe para a memória episódica e para a semântica.

## O que **não** é indexado

**O código-fonte não é indexado como RAG.** Ele muda o tempo todo, e um índice noturno já está desatualizado de manhã. Agentes de código leem o repositório ao vivo, com grep, LSP e leitura de arquivos. O hub guarda **conhecimento sobre o código**:

- o resumo de cada PR mergeado (o que mudou e por quê), ligado ao commit, aos arquivos tocados, ao card e ao autor;
- as decisões e os gotchas ligados a caminhos e símbolos;
- um **mapa estrutural** opcional por repositório (módulos, símbolos públicos e dependências entre pacotes), gerado com tree-sitter a cada merge na branch principal. *Item para a v0.4 ou depois.*

## Modelo de dados (Postgres)

```
orgs, teams, projects, users, memberships(role)

memory_items
  id, org_id, project_id?, team_id?, owner_user_id?
  layer        -- working | episodic | semantic
  kind         -- note | session | pr_summary | decision | gotcha | rule | fact | module_note
  status       -- draft | active | needs_review | archived
  visibility   -- private | team | org
  title, body_md
  provenance   -- jsonb: actor, client, session_id, commit_sha, pr_url, card_id, source_url
  confidence   -- 0..1
  valid_from, last_verified_at, created_at, updated_at
  retrieved_count, useful_count
  version, superseded_by?

memory_versions   (item_id, version, body_md, changed_by, changed_at, reason)

chunks
  id, item_id, org_id, ord, title, text, tsv (gerado), embedding vector, dims, model
  -- índice GIN em tsv (título com peso A, texto com peso B); um índice HNSW parcial por
  -- tamanho de vetor, então trocar de modelo não pede migração: o backfill reembeda

edges
  org_id, src_type, src_id, rel, dst_type, dst_id, created_by, created_at
  -- rel: supersedes | contradicts | confirms | touches_file | from_commit
  --      | about_card | authored_by | mentions_entity | depends_on

events  (bruto, append-only, com retenção configurável)
  id, org_id, user_id, client, session_id, type, payload jsonb, ts
```

*Implementado na v0.2 (`internal/memory`): as tabelas se chamam `memory_items`, `memory_versions`, `memory_chunks` e `memory_edges`; os eventos dos hooks ficam em `memory_events`. A busca textual usa uma configuração neutra de idioma (`simple` + `unaccent`), porque o time escreve em mais de uma língua e procura nomes exatos, ids de card e mensagens de erro.*

### Status na gravação

| Gravação | Status inicial |
|---|---|
| Nota de trabalho, episódio | `active` |
| Item semântico com evidência (commit, PR, card, arquivo, URL ou uma justificativa; a sessão e o cliente dizem de onde veio, não por que é verdade, e não contam) | `active` |
| Item semântico sem evidência | `draft`, fora da busca padrão |
| Regra gravada por quem não mantém o escopo (mantenedor do projeto ou do time, admin da org) | `draft` |
| Quase-duplicata | `draft`, com aresta `near_duplicate_of` |

Assim uma decisão com evidência aparece no contexto do time no mesmo dia, e a curadoria (06) corrige depois, em vez de cada gravação esperar revisão.

### Visibilidade

Um item é `private` (só o dono), `team` (membros do time) ou `org` (quem vê o projeto do item, ou toda a org se ele não tem projeto). Convidados (`guest`) só veem itens dos projetos concedidos a eles. Um token preso a um projeto vê esse projeto e os itens sem projeto. O filtro entra em toda consulta, inclusive na deduplicação: uma duplicata de um item que a pessoa não vê não é dobrada nele.

## Ingestão

| Fonte | Como chega | O que vira |
|---|---|---|
| Hooks do agente de código: início de sessão, prompt, uso de ferramenta, compactação, fim de sessão | POST "dispare e esqueça" para `/hooks`, com token de serviço por usuário | `events`. No fim da sessão, um item `session` (episódico) com um resumo |
| Ferramentas MCP de memória | Chamadas do agente | Notas de trabalho, e propostas semânticas como `draft` |
| Webhook de git (PR mergeado) | GitHub, GitLab ou Azure Repos | Item `pr_summary` no merge, com arestas para commit, arquivos e card. *Feito na v0.3* |
| Webhook de tracker (card criado ou movido) | Azure Boards, Linear, Jira, GitHub Issues | Arestas card ↔ branch ↔ PR, usadas pelo painel e pela busca |

Regras de ingestão:
- **Idempotência:** uma chave natural por evento (por exemplo, `commit_sha` + tipo). Reprocessar não duplica.
- **Redação antes de gravar:** segredos (tokens, chaves, senhas) e dados pessoais configuráveis são mascarados **antes** de chegar ao banco (ver 08).
- **Hooks nunca bloqueiam o agente:** timeout curto. Se falhar, o evento é perdido e um contador registra a perda.

### Hooks do Claude Code (v0.2)

*Implementado em `internal/memory/events.go`, `internal/server/hooks.go` e `fireguild setup -hooks`.*

- **Endpoint:** `POST /hooks/{cliente}` com `Authorization: Bearer <token>` e o projeto em `Fireguild-Project` ou `Fireguild-Repo`. Exige `memory:write`. Eventos desconhecidos recebem 204 e são ignorados.
- **Eventos gravados:** `SessionStart`, `UserPromptSubmit`, `PostToolUse` (só `Write`, `Edit`, `MultiEdit`, `NotebookEdit` e `Bash`), `PreCompact` e `SessionEnd`.
- **Como chegam:** os quatro últimos são hooks HTTP do próprio Claude Code, sem processo novo a cada chamada de ferramenta. O `SessionStart` só aceita hooks de comando, então roda `fireguild hook`, que posta o evento e imprime o contexto que o hub devolve (`additionalContext` com as regras, notas de trabalho e conhecimento do projeto, o mesmo pacote de `session_context`). O comando sempre sai com 0: hub fora do ar ou token ausente nunca travam o agente.
- **Onde ficam:** `.claude/settings.local.json`, o arquivo pessoal que não vai para o git. Cada pessoa entra com o próprio token, lido de `$FIREGUILD_TOKEN` (ou da variável de `-token-env`). Rodar o setup de novo troca os hooks do FireGuild e mantém os outros.
- **Limpeza antes de gravar:** `transcript_path` e a resposta das ferramentas são descartados. De campos grandes da entrada (`content`, `new_string`, `old_string`, `edits`) fica só o tamanho. Toda string passa pela redação e é cortada em 4 KiB; de uma chamada que falhou fica a mensagem de erro (500 caracteres).
- **Resumo da sessão:** no `SessionEnd` o hub monta um item `session` (episódico, `private`, no projeto da sessão) com o que foi pedido, os arquivos alterados, os comandos, as falhas e as ferramentas usadas. O resumo é determinístico, sem modelo. Uma sessão retomada é resumida de novo só com os eventos novos. Sessões sem `SessionEnd` (terminal fechado) são resumidas pela varredura depois de 2 horas paradas.
- **Retenção:** os eventos brutos são apagados depois de `memory.events_retention` (padrão 90 dias). Os resumos ficam.

### Hooks de Cursor e Codex (v0.4)

*Implementado em `internal/memory/clients.go`, `internal/setup/hooks_more.go` e `fireguild hook`.*

- **Só hooks de comando:** os dois clientes rodam um comando por evento, então todos passam por `fireguild hook -client cursor|codex`, que posta em `/hooks/cursor` ou `/hooks/codex` e sai antes do tempo limite do cliente. Hub fora do ar ou token ausente nunca travam o agente.
- **Onde ficam:** no arquivo pessoal de cada cliente, nunca no repositório: `~/.cursor/hooks.json` e `hooks.json` na pasta do Codex (`$CODEX_HOME`, senão `~/.codex`). Um arquivo serve todas as pastas, então o comando não leva o repositório: ele lê a pasta do evento (`cwd` no Codex, a primeira de `workspace_roots` no Cursor) e manda o `git remote` dela como `Fireguild-Repo`. Com `setup -project`, toda sessão vai para esse projeto. Rodar o setup de novo troca os hooks do FireGuild e mantém os outros.
- **Cursor:** `sessionStart`, `beforeSubmitPrompt`, `afterFileEdit`, `afterShellExecution`, `preCompact` e `sessionEnd` viram os eventos de sempre (`afterFileEdit` como `Edit`, `afterShellExecution` como `Bash`), com a conversa como sessão. O e-mail do usuário, a saída do terminal e os anexos são descartados antes de gravar. No `sessionStart` o hub responde `additional_context` com o contexto do projeto.
- **Codex:** `SessionStart`, `UserPromptSubmit`, `PostToolUse` (só `Bash` e `apply_patch`) e `PreCompact`, já no formato do Claude Code. A saída das ferramentas não é gravada (o Codex manda texto mesmo quando deu certo), e do `apply_patch` ficam só os arquivos do patch. O Codex não tem fim de sessão: a sessão é resumida pela varredura depois de 2 horas parada. O `SessionStart` também dispara depois de uma compactação, e o contexto volta.
- **Branch (v0.5):** o `fireguild hook` acrescenta ao evento a branch da pasta (`git_branch`), para a sessão herdar o card que a branch nomeia (07).
- **Token:** o mesmo `$FIREGUILD_TOKEN` (ou `-token-env`). O cliente precisa enxergar a variável: num app aberto pelo menu, ela vem do ambiente do sistema, não do perfil do shell.

### Consolidação diária (v0.3)

*Implementado em `internal/consolidate`, `internal/memory/consolidation.go`, no painel em Memória → Revisão e em `fireguild consolidate`.*

- **Quando:** todo dia, depois de `memory.consolidation_hour` (padrão 3h, no fuso `memory.timezone`), o hub consolida o dia anterior de cada organização, uma vez por dia. `-1` desliga. Owners e admins rodam um dia à mão no painel ou com `fireguild consolidate run`, e `-force` roda de novo um dia já consolidado.
- **O que lê:** as notas de trabalho do dia e os episódios escritos nele (resumos de sessão e de PR), só os `active`.
- **Modelo:** a tarefa `extract` da organização (D13). Sem modelo, a execução fica `skipped` e nada mais muda. Com o orçamento esgotado, para e registra o motivo. Cada execução guarda quantos itens leu, os lotes, as propostas e o custo.
- **Lotes e privacidade:** nenhum lote mistura o que pessoas diferentes podem ver. As notas e sessões privadas de uma pessoa são lidas sozinhas, e o que sai delas é um rascunho **privado dessa pessoa**, que aparece para ela em "Sugerido das suas notas". Ela compartilha (com o projeto ou um time) ou arquiva. Compartilhado, o rascunho vai para a fila dos curadores do escopo. Material que o projeto já vê (resumos de PR) gera rascunhos direto para os curadores, escritos pelo ator `consolidation`.
- **O que propõe:** até 5 itens por lote, dos tipos `decision`, `gotcha`, `rule` e `fact`, sempre como `draft` (fora da busca padrão até alguém aprovar). O modelo recebe os títulos do que o projeto já sabe para não repetir, e o texto das fontes vai marcado como dado, não instrução. Cada proposta liga às fontes com a aresta `derived_from` e diz na evidência de que dia veio. Uma proposta igual a um item existente cai na deduplicação do portão (06).

### Webhooks de git (v0.3)

*Implementado em `internal/gitevents`, `internal/server/webhooks.go`, na tela **Git webhooks** do painel e em `fireguild webhooks`.*

- **Endpoint:** `POST /webhooks/{org}/{provedor}`, com provedor `github`, `gitlab` ou `azure`. Fica fora do OAuth: o provedor se prova com o segredo do webhook, gerado pelo hub e mostrado uma vez. O GitHub assina o corpo (HMAC-SHA256 em `X-Hub-Signature-256`), o GitLab manda o segredo em `X-Gitlab-Token`, e o Azure DevOps como senha de autenticação básica. Organização sem webhook e organização inexistente recebem o mesmo 404.
- **O que conta:** para a memória, só o merge (GitHub: `pull_request` fechado com `merged`; GitLab: merge request com `action=merge`; Azure DevOps: PR com status `completed`). Desde a v0.5, PR aberto, atualizado e fechado também chegam, mas só ligam o PR aos cards (07) e recebem 200. Ping e outros eventos recebem 200 e são ignorados.
- **Fila:** o webhook só enfileira o merge (202) e o provedor tem a resposta na hora. A chave natural é provedor + repositório + número, então reentregas viram `duplicate`. Título e descrição são mascarados antes de gravar. Um worker processa a fila, com até 5 tentativas e espera exponencial; depois disso a entrega fica `failed` e pode ser reenviada no painel.
- **Projeto:** o repositório do PR é casado com os repositórios dos projetos. Sem projeto, a entrega fica `ignored` com o motivo, e volta para a fila quando alguém liga o repositório e clica em Retry.
- **Arquivos:** com um token de API (somente leitura basta, guardado selado), o hub lista os arquivos alterados: GitHub (`/pulls/{n}/files`, que responde sem token para repositórios públicos), GitLab (`/merge_requests/{iid}/diffs`) e Azure DevOps (mudanças da última iteração). O token só vai para endereços https.
- **Resumo:** com um modelo na tarefa `summarize` da organização (D13), o resumo lê a descrição e o diff (cortado em 24 KB) e diz o que mudou, por quê e o que pede cuidado. Sem modelo, com o orçamento esgotado ou com o provedor fora do ar, o resumo é a descrição mais a lista de arquivos, e a nota da entrega diz qual caminho foi usado.
- **O item:** `pr_summary` (episódico, `active`, visibilidade `org`) no projeto do repositório, com título `repo#n: título`, ramo, autor, contagem de linhas e link. A proveniência leva a URL do PR, o commit de merge, os arquivos e o card citado no ramo, no título ou na descrição (`AB#123` do Azure Boards ou `CHAVE-123` do Jira e do Linear), o que cria as arestas do grafo para a busca. Depois do resumo, a fila guarda só os metadados.

### Hermes

`fireguild setup -clients hermes` grava o servidor em `~/.hermes/config.yaml` (ou em `$HERMES_HOME`), em `mcp_servers.fireguild`, mantendo os comentários do arquivo. O Hermes costuma rodar sem navegador, numa VPS ou atrás de um app de chat, então lê o token de `${FIREGUILD_TOKEN}` (que pode estar em `~/.hermes/.env`). Ele não trabalha numa pasta: o projeto vem de `-project` ou de um token preso a um projeto.

## Busca híbrida

```
consulta
  ├─ texto (tsvector, ts_rank)   top 50  ── nomes exatos, ids de card, mensagens de erro
  ├─ vetor (pgvector, HNSW)     top 50  ── significado
  └─ grafo (edges, 1-2 saltos)  top 50  ── vizinhos dos melhores itens das duas listas acima
        │
        ▼
  RRF: score(d) = Σ peso_lista / (60 + posição_d_na_lista)
        │
        ▼
  filtros (org, projeto, visibilidade, status=active) aplicados ANTES do ranking
        │
        ▼
  reranker opcional (cross-encoder), só se o conjunto de referência mostrar ganho
```

- **Filtros antes do ranking:** um item fora do escopo do usuário nunca entra numa lista.
- **O grafo vem de relações que o sistema já conhece** (commit, arquivo, card, PR, autor, links tipados). Não há extração de entidades por LLM na v1. Ela só entra se o conjunto de referência mostrar falhas em perguntas de vários saltos que o híbrido não resolve.
- **Pesos e k** ficam configuráveis (`memory.weights`, por instância na v0.2), e o conjunto de referência decide os valores (ver 06).
- **Sem embeddings** (nenhum modelo configurado, ou a API fora do ar), a busca usa texto e grafo. O que foi gravado sem vetor é embedado depois por um backfill, a cada minuto.

## Montagem de contexto

`session_context(project)` devolve um pacote com orçamento de tokens configurável (padrão: 2.000):

1. as regras obrigatórias da organização e do time (camada `org` e `required`);
2. a memória de trabalho da pessoa das últimas 48 h nesse projeto;
3. os itens semânticos mais usados e mais recentes do projeto;
4. os cards abertos atribuídos à pessoa, com as decisões ligadas a eles.

Cada item vem com o id, para o agente citar e para o hub contar `useful_count` quando ele for citado.

## Ferramentas MCP de memória

Os nomes seguem o código (D3). Exigem os escopos `memory:read` (leitura) e `memory:write` (escrita), que fazem parte do padrão de um token pessoal.

| Ferramenta | Descrição |
|---|---|
| `session_context` | Pacote de contexto descrito acima, com as skills obrigatórias |
| `memory_search` | Busca híbrida com filtros (`tipo`, `projeto`, `desde`) |
| `memory_read` | Item completo, com origem, versões e arestas |
| `memory_record` | Grava decisão, gotcha, regra, fato ou nota de módulo, com evidência. O status inicial segue a tabela de status acima; `supersedes` arquiva o item que este substitui |
| `working_note_append` | Anexa à nota de trabalho do dia |
| `working_note_read` | Lê as notas de trabalho da pessoa (o resumo do time vem com a consolidação) |
| `memory_update` | Reescreve um item, guardando a versão anterior |
| `memory_curate` | Para quem mantém o escopo: aprova um rascunho, manda para revisão ou arquiva |
| `memory_feedback` | Marca um item como útil, errado ou desatualizado, o que alimenta a curadoria |

## Consolidação

| Gatilho | Job | Saída |
|---|---|---|
| PR mergeado | Resumir o diff e a descrição, ligar a card e arquivos | `pr_summary` (episódico, `active`) |
| Fim de sessão | Resumir a sessão a partir dos eventos | `session` (episódico, `active`) |
| Diário (horário configurável) | Ler a memória de trabalho e os episódios do dia, extrair decisões, gotchas e regras candidatas | Propostas semânticas (`draft`) que vão para a curadoria |
| Semanal | Curadoria (06, nível 3): código que mudou, envelhecimento, promoção, mesclas e contradições | Propostas de mesclar, arquivar e promover, e itens em `needs_review` |

O LLM usado na consolidação é escolhido por cada organização (D13): provedor e modelos por tarefa, em ordem, com orçamento mensal e a opção de mandar texto só para modelos locais. Cada chamada registra tokens e custo, vistos no painel em Modelos. Sem LLM configurado, a ingestão, a busca e a curadoria determinística continuam funcionando, e só a extração semântica fica desligada.
