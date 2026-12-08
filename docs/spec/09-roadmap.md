# 09: Roadmap

Uma versão de cada vez, cada uma utilizável por si só. Antes de abrir o repositório, a ideia é usar o hub num time real por 2 a 3 meses.

## v0.1: Hub de skills

**Entrega:** um servidor numa VPS que serve as skills da organização a qualquer cliente MCP, com propostas revisadas.

A v0.1 sai em fatias, cada uma testada de ponta a ponta:

| Fatia | Conteúdo | Estado |
|---|---|---|
| 1 | Endpoint MCP, skills em camadas num repositório git, busca, propostas como branch, tokens estáticos, auditoria | Feita |
| 2 | Cadastro em banco: contas, organizações, membros, times, **projetos**, concessões, papéis (11), tokens com escopo e validade, contas de serviço, camada de skills de projeto, revisão por MCP com quatro olhos | Feita |
| 3 | OAuth 2.1 (servidor de autorização embutido, PKCE, metadados do recurso protegido) e `fireguild setup` para Claude Code, Cursor, Codex e Hermes, com detecção do projeto pelo `git remote` | Feita (Hermes entrou na v0.2) |
| 4 | Painel mínimo: login, catálogo de skills, fila de propostas, membros, projetos e auditoria | Feita (com times, tokens e página da instância) |
| 5 | Extensão Skills (`skills/list`, `skills/get`) quando o SDK suportar, propostas como PR (GitHub, GitLab, Azure Repos), backup e restauração | Feita, menos a extensão: o go-sdk v1.9.0 só roteia métodos da especificação. As skills seguem por ferramentas e `resources` |

As ferramentas MCP têm nomes em inglês (`skills_list`, `skills_search`, `skills_read`, `skills_propose`, `skills_proposals`, `skills_review`, `projects_list`, `whoami`).

**Critério de pronto:**
- Um time de 3 pessoas usa as mesmas skills em pelo menos 3 clientes diferentes.
- Uma skill proposta por agente é aprovada e aparece para os outros sem nenhuma ação manual na máquina deles.
- Teste automático de isolamento entre organizações passando.

## v0.2: Memória de trabalho e semântica

- Postgres para tudo (D5, D12): o cadastro sai do SQLite, o backup usa `pg_dump`, e o `docker compose` sobe hub e Postgres com `pgvector`. *Feito.*
- Tabelas de memória, versões e arestas, com busca híbrida (texto, vetor, grafo e RRF) e filtros. Embeddings por API (D6). *Feito.*
- Ferramentas de memória e `session_context`. *Feito.*
- Hooks do Claude Code (primeiro cliente), com redação de segredos, resumo da sessão e contexto no início da sessão. `fireguild setup` também para o Hermes. *Feito.*
- Portão na gravação (06, nível 1). *Feito.*
- Primeiro conjunto de referência e o comando `fireguild eval`, com casos vindos do feedback. *Feito.*
- Páginas de memória no painel: navegar, buscar, item, feedback, curadoria, fila de revisão e avaliação. *Feito.*

**Critério de pronto:** o conjunto de referência com hit@5 medido; uma decisão registrada por uma pessoa aparece no contexto do agente de outra pessoa no dia seguinte. *Atingido:* hit@5 0,97 e MRR 0,91 só com texto no conjunto inicial (06); a decisão de uma pessoa aparece no `session_context` e na busca de outra (teste `TestMemoryOverMCP`). Falta medir com um modelo de embedding real e com perguntas de um time de verdade.

## v0.3: Episódica, consolidação e curadoria

- Provedores e modelos de linguagem por organização (D13). *Feito:* OpenAI, Claude, Gemini, OpenRouter, Ollama e servidores compatíveis; modelos por tarefa com fallback; chaves seladas; orçamento, só local e embeddings por organização; tela Modelos no painel e `fireguild llm`.
- Distribuição: imagem pública multi-arquitetura em `ghcr.io/phmotad/fireguild` (CI publica `edge` a cada push no `main` e a versão a cada tag), binários do CLI nas releases, compose de deploy com a imagem e Ollama opcional, guia de self-host. *Feito, falta o primeiro push ao GitHub.*
- Webhooks de git, com `pr_summary` no merge. *Feito:* GitHub, GitLab e Azure DevOps, fila com novas tentativas, arquivos pela API do provedor, resumo pelo modelo da organização ou sem modelo, tela Git webhooks e `fireguild webhooks`.
- Consolidação diária. *Feito:* o dia anterior vira rascunhos (`decision`, `gotcha`, `rule`, `fact`) pelo modelo `extract`, com lotes separados por privacidade, sugestões privadas que o dono compartilha, execuções registradas com custo, painel em Memória → Revisão e `fireguild consolidate`.
- Curadoria semanal (06, nível 3). *Feito:* itens sobre arquivos removidos, renomeados ou muito alterados por PRs vão para revisão; arquivamento do que ninguém usa (reversível por 30 dias); regras propostas a partir do que aparece em 3 ou mais sessões ou PRs; mesclas e contradições pelo modelo `contradictions`, sem pagar de novo por grupos que não mudaram; propostas no painel em Memória → Curadoria e `fireguild curate`. Ficou de fora: validação por símbolo e contra o HEAD (só arquivos, pelos webhooks) e promoção para skill.
- Tela de curadoria com aprovação em lote. *Feito:* Memória → Curadoria, com diff antes e depois, evidências, filtros, aprovação e descarte em lote para risco baixo e médio, destaque das propostas paradas há mais de 14 dias, métricas da memória e custo de modelos por semana. Ficou de fora: o resumo semanal do time.

## v0.4: Gateway e Code Mode

Sai em fatias, como a v0.3:

| Fatia | Conteúdo | Estado |
|---|---|---|
| 1 | Cadastro de conectores MCP remotos com credencial da organização, ferramentas liberadas uma a uma, concessões por projeto, time e pessoa (11), ferramentas `conector__ferramenta` no endpoint MCP, chamadas na auditoria, tela Conectores e `fireguild connectors` | Feita |
| 2 | Credencial de cada pessoa: OAuth com o servidor MCP remoto ("Conectar minha conta") ou chave pessoal, guardada selada e renovada pelo hub | Feita |
| 3 | Conectores OpenAPI: as operações escolhidas viram ferramentas | Feita |
| 4 | Política por ferramenta (permitida, com aprovação, bloqueada), perfis de ferramentas e `tools_search` | Feita |
| 5 | MCP local (stdio) pelo `fireguild bridge`, que roda ao lado do hub e o expõe por HTTP | Feita |
| 6 | Code Mode: protótipo para decidir o runtime (D7), `code_run` e definições TypeScript | Feita |
| 7 | Hooks de Cursor e Codex | Feita |

## v0.5: Painel do time (concluída)

Cards próprios do FireGuild em vez de integrar um tracker (D8), com o visual inspirado no Vibe Kanban (D9). Sai em fatias:

| Fatia | Conteúdo | Estado |
|---|---|---|
| 1 | Cards próprios: colunas por projeto, cards com id legível (`APP-12`), responsável e etiquetas, no painel, na CLI (`fireguild cards`) e nas ferramentas MCP (`cards_list`, `card_get`, `card_create`, `card_update`), com as permissões do projeto | Feita |
| 2 | Ligações automáticas: branch `feat/APP-12-…` e PR (aberto e mergeado) ligam ao card; o `fireguild hook` envia a branch e a sessão herda o card; o merge pode mover o card; aviso de branch sem card | Feita |
| 3 | Tela Sessão: linha do tempo, visibilidade por organização e projeto (D14) e a tela "como os outros me veem" | Feita |
| 4 | Board ao vivo: cards com branch, PR e sessões ativas, arrastar entre colunas, atualização por SSE | Feita |
| 5 | Tela Pessoa: sessões, PRs e cards da semana, sem ranking | Feita |

Fica para depois: status de CI no card e espelhar um tracker externo (Jira, Linear, Azure Boards, GitHub Issues) no mesmo modelo.

## v1.0: Estabilidade

O que já funciona fica confiável de operar e de atualizar, e o que a spec de segurança (08) exigia e ainda faltava entra. Decisões: uma instância por banco (D15), RLS (D16), releases assinadas (D17) e métricas (D18). Sai em fatias:

| Fatia | Conteúdo | Estado |
|---|---|---|
| 1 | Segurança que faltava: `SECURITY.md` (canal privado, prazos), limite de tentativas no login (por conta e por endereço, com espera crescente e auditoria), `govulncheck` no CI, o login que volta ao endereço com os parâmetros (`?project=`) e a spec 08 coerente com D14 | Feita |
| 2 | RLS no Postgres (D16): política por organização em toda tabela que tem `org`, papel da aplicação sem `BYPASSRLS`, a organização dita em cada transação, caminhos explícitos para o que cruza organizações; os testes de isolamento rodam com RLS ligado. A maior fatia: pode sair em duas (store e serviços) || Feita |
| 3 | Dados da organização: `fireguild export` (skills em git, memória em markdown e JSON, cards, sessões e auditoria em JSON) e exclusão física de uma pessoa sob pedido (LGPD e GDPR: eventos, notas, sessões e contas, com o que fica anonimizado e o registro na auditoria) | Feita |
| 4 | Atualizar com segurança: antes de migrar, o `serve` faz um backup e confere que ele restaura (`-skip-backup` para quem já faz por fora); `fireguild migrate -check` diz o que vai rodar; uma instância por banco garantida por trava (D15) | Feita |
| 5 | Contrato estável: política de versões (o que é API: ferramentas MCP e seus esquemas, hooks, webhooks, CLI e configuração), teste que congela os esquemas das ferramentas e falha numa mudança incompatível, `CHANGELOG.md` e regra de depreciação | Feita: [docs/versioning.md](../versioning.md), testes `TestContract*` (também CLI, configuração, hooks, webhooks e rotas) e [CHANGELOG](../../CHANGELOG.md) |
| 6 | Observabilidade (D18): `/metrics` opcional e protegido (requisições, chamadas do gateway, filas de webhooks e embeddings, Code Mode, erros) e `/readyz` | Feita: pacote próprio no formato do Prometheus (sem dependência nova), token obrigatório, `/readyz` confere o banco; guia em [self-host](../self-host.md#monitoramento) |
| 7 | Entrega: chart Helm, releases e imagem assinadas com cosign keyless e SBOM (D17), e os guias de operação (atualizar, backup e restauração, trocar a `FIREGUILD_SECRET_KEY`, monitorar) e de segurança (endurecimento, o que cada papel vê) | Feita: chart em `deploy/helm/fireguild`, imagem e `SHA256SUMS` assinados no CI com SBOM, `fireguild secrets rekey`, guias de [operação](../operacao.md) e [segurança](../seguranca.md) |
| 8 | 1.0.0: revisão final das specs (e a tradução prometida em D3), checklist de release e a tag. Publicar o repositório e a tag fica com o autor | |

Fica para depois da v1.0: várias instâncias (D15), status de CI no card e espelhar trackers externos.
