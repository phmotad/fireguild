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

## v0.5: Painel do time

- Adaptadores de tracker (começando por Azure Boards e Linear), ligação branch ↔ card ↔ PR ↔ sessão.
- Telas Board, Sessão e Pessoa, com atualização ao vivo, e as opções de visibilidade.

## v1.0: Estabilidade

- API e ferramentas MCP com contrato estável (SemVer).
- Migrações automáticas com backup verificado.
- Documentação de self-host, de operação e de segurança.
- Chart Helm, releases assinadas e SBOM.
