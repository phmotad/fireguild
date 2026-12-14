# 09: Roadmap

Uma versão de cada vez, cada uma utilizável por si só.

## v0.1: Hub de skills

**Entrega:** um servidor numa VPS que serve as skills da organização para qualquer cliente MCP, com propostas revisadas.

| Fatia | Conteúdo | Estado |
|---|---|---|
| 1 | Endpoint MCP, skills em camadas num repositório git, busca, propostas como branches, tokens estáticos, auditoria | Feita |
| 2 | Contas no banco: contas, organizações, membros, times, **projetos**, concessões, papéis (11), tokens com escopo e validade, contas de serviço, camada de skills de projeto, revisão por MCP por quem mantém a camada | Feita |
| 3 | OAuth 2.1 (servidor de autorização embutido, PKCE, metadados do recurso protegido) e `fireguild setup` para Claude Code, Cursor, Codex e Hermes, com o projeto detectado pelo `git remote` | Feita (o Hermes entrou na v0.2) |
| 4 | Painel mínimo: login, catálogo de skills, fila de propostas, membros, projetos e auditoria | Feita (com times, tokens e a página da instância) |
| 5 | Extensão Skills (`skills/list`, `skills/get`) quando o SDK suportar, propostas como PRs (GitHub, GitLab, Azure Repos), backup e restauração | Feita, menos a extensão: o go-sdk v1.9.0 só roteia métodos da especificação. As skills vão por ferramentas e `resources` |

**Pronta quando:**
- Um time de 3 usa as mesmas skills de pelo menos 3 clientes diferentes.
- Uma skill proposta por um agente é aprovada e aparece para os outros sem passo manual nas máquinas deles.
- Um teste automático de isolamento entre organizações passa.

## v0.2: Memória de trabalho e semântica

- Postgres para tudo (D5, D12): as contas saem do SQLite, o backup usa `pg_dump`, e o `docker compose` sobe o hub e o Postgres com `pgvector`.
- Tabelas de memória, versões e arestas, com busca híbrida (texto, vetor, grafo e RRF) e filtros. Embeddings por API (D6).
- Ferramentas de memória e `session_context`.
- Hooks do Claude Code (primeiro cliente), com redação de segredos, resumos de sessão e contexto no início da sessão. `fireguild setup` também para o Hermes.
- Portão na gravação (06, nível 1).
- Primeiro conjunto de referência e o comando `fireguild eval`, com casos vindos do feedback.
- Páginas de memória no painel: navegar, buscar, item, feedback, curadoria, fila de revisão e avaliação.

**Pronta quando:** o conjunto de referência tem hit@5 medido; uma decisão registrada por uma pessoa aparece no contexto do agente de outra pessoa no dia seguinte. *Alcançado:* hit@5 0,97 e MRR 0,91 só com texto no conjunto inicial (06); a decisão de uma pessoa aparece no `session_context` e na busca de outra (`TestMemoryOverMCP`). Falta medir com um modelo de embedding real e com perguntas de um time real.

## v0.3: Memória episódica, consolidação e curadoria

- Provedores e modelos de linguagem por organização (D13): OpenAI, Claude, Gemini, OpenRouter, Ollama e servidores compatíveis; modelos por tarefa com fallback; chaves seladas; orçamento, só local e embeddings por organização; tela Modelos no painel e `fireguild llm`.
- Distribuição: uma imagem pública multi-arch em `ghcr.io/phmotad/fireguild` (o CI publica `edge` a cada push na `main` e a versão a cada tag), binários da CLI nas releases, um compose de implantação com a imagem e o Ollama opcional, o guia de self-host.
- Webhooks de git, com `pr_summary` no merge: GitHub, GitLab e Azure DevOps, fila com novas tentativas, arquivos pela API do provedor, resumo pelo modelo da organização ou sem modelo, a tela Webhooks de git e `fireguild webhooks`.
- Consolidação diária: o dia anterior vira rascunhos (`decision`, `gotcha`, `rule`, `fact`) pelo modelo `extract`, com lotes separados por privacidade, sugestões privadas que o dono compartilha, rodadas registradas com custo, Memória → Revisão no painel e `fireguild consolidate`.
- Curadoria semanal (06, nível 3): itens sobre arquivos removidos, renomeados ou muito alterados por PRs vão para revisão; arquivamento do que ninguém usa (reversível por 30 dias); regras propostas a partir do que aparece em 3 ou mais sessões ou PRs; mesclas e contradições pelo modelo `contradictions`, sem pagar de novo por grupos sem mudança; propostas em Memória → Curadoria e `fireguild curate`. Ficaram de fora: verificação por símbolo e contra o HEAD (só arquivos, pelos webhooks) e promoção para skill.
- Tela de curadoria com aprovação em lote: diff antes e depois, evidência, filtros, aprovação e descarte em lote para risco baixo e médio, propostas atrasadas destacadas depois de 14 dias, métricas da memória e custo de modelos por semana. Ficou de fora: o resumo semanal do time.

## v0.4: Gateway e Code Mode

| Fatia | Conteúdo | Estado |
|---|---|---|
| 1 | Conectores MCP remotos com credencial da organização, ferramentas ligadas uma a uma, concessões por projeto, time e pessoa (11), ferramentas `conector__ferramenta` no endpoint MCP, chamadas na auditoria, tela Conectores e `fireguild connectors` | Feita |
| 2 | A credencial de cada pessoa: OAuth com o servidor MCP remoto ("Conectar minha conta") ou uma chave pessoal, guardada selada e renovada pelo hub | Feita |
| 3 | Conectores OpenAPI: as operações escolhidas viram ferramentas | Feita |
| 4 | Política por ferramenta (allowed, approve, blocked), perfis de ferramentas e `tools_search` | Feita |
| 5 | MCP local (stdio) por `fireguild bridge`, que roda ao lado do hub e o expõe por HTTP | Feita |
| 6 | Code Mode: um protótipo para escolher o runtime (D7), `code_run` e definições em TypeScript | Feita |
| 7 | Hooks do Cursor e do Codex | Feita |

## v0.5: Painel do time

Cards próprios do FireGuild em vez de integrar um tracker (D8), com um visual inspirado no Vibe Kanban (D9).

| Fatia | Conteúdo | Estado |
|---|---|---|
| 1 | Cards próprios: colunas por projeto, cards com id legível (`APP-12`), responsável e etiquetas, no painel, na CLI (`fireguild cards`) e nas ferramentas MCP (`cards_list`, `card_get`, `card_create`, `card_update`), com as permissões do projeto | Feita |
| 2 | Ligações automáticas: a branch `feat/APP-12-…` e o PR (aberto e mergeado) se ligam ao card; `fireguild hook` envia a branch e a sessão herda o card; o merge pode mover o card; aviso para branch sem card | Feita |
| 3 | Tela de sessões: linha do tempo, visibilidade por organização e projeto (D14) e a visão "como os outros me veem" | Feita |
| 4 | Board ao vivo: cards com branch, PR e sessões ativas, arrastar entre colunas, atualizações por SSE | Feita |
| 5 | Tela Pessoas: as sessões, PRs e cards da semana, sem ranking | Feita |

## v0.9: Estabilidade

Publicada primeiro como 1.0.0 e 1.1.0 e renumerada 0.9.0 antes de alguém usar (D19).

O que já funciona fica confiável de operar e de atualizar, e entra o que a spec de segurança (08) exigia e ainda faltava. Decisões: uma instância por banco (D15), RLS (D16), releases assinadas (D17) e métricas (D18).

| Fatia | Conteúdo | Estado |
|---|---|---|
| 1 | Segurança que faltava: `SECURITY.md` (canal privado, prazos), limite de tentativas de login (por conta e por endereço, com esperas crescentes e auditoria), `govulncheck` no CI, login que volta ao endereço com os parâmetros (`?project=`), spec 08 coerente com D14 | Feita |
| 2 | RLS no Postgres (D16): uma política por organização em toda tabela com `org`, um papel de aplicação sem `BYPASSRLS`, a organização definida a cada transação, caminhos explícitos para o que cruza organizações; os testes de isolamento rodam com o RLS ligado | Feita |
| 3 | Dados da organização: `fireguild export` (skills em git, memória em markdown e JSON, cards, sessões e auditoria em JSON) e exclusão de uma pessoa a pedido (LGPD e GDPR: eventos, notas, sessões e contas, com o que é anonimizado e o registro na auditoria) | Feita |
| 4 | Atualizações seguras: antes de migrar, `serve` faz um backup e confere que ele restaura (`-skip-backup` para quem faz backup de outro jeito); `fireguild migrate -check` diz o que vai rodar; uma instância por banco garantida por lock (D15) | Feita |
| 5 | Contrato estável: política de versões (o que é API: ferramentas MCP e esquemas, hooks, webhooks, CLI e configuração), testes que congelam os esquemas e falham numa mudança incompatível, `CHANGELOG.md` e uma regra de depreciação | Feita: [versões](../versioning.md), testes `TestContract*` (também CLI, configuração, hooks, webhooks, rotas e métricas) e o [CHANGELOG](../../../CHANGELOG.md) |
| 6 | Observabilidade (D18): `/metrics` opcional e protegido (pedidos, chamadas do gateway, filas de webhook e de embeddings, Code Mode, erros) e `/readyz` | Feita: pacote próprio no formato do Prometheus (sem dependência nova), token obrigatório, `/readyz` confere o banco; guia em [self-host](../self-host.md#monitoramento) |
| 7 | Entrega: chart Helm, releases e imagem assinadas com cosign keyless com SBOM (D17), e os guias de operação (atualizar, backup e restauração, trocar a `FIREGUILD_SECRET_KEY`, monitoramento) e de segurança (endurecimento, o que cada papel vê) | Feita: chart em `deploy/helm/fireguild`, imagem e `SHA256SUMS` assinados no CI com SBOM, `fireguild secrets rekey`, guias de [operação](../operations.md) e [segurança](../security.md) |
| 8 | Primeira versão: revisão final das specs (e a tradução prometida em D3), checklist de release e a tag. Publicar o repositório e a tag fica com o autor | Feita: specs e docs em inglês, README também em português ([README.pt-BR.md](../../../README.pt-BR.md)), [checklist de release](../../release-checklist.md) |

## v0.9: Português

O painel, as telas de login e a CLI em português do Brasil, com o idioma escolhido pelo navegador (ou pelo locale, na CLI) e trocado por pessoa no painel; guias e specs em português em `docs/pt-BR`. Nomes que precisam bater com a CLI e a documentação (papéis, tipos, ferramentas, comandos) ficam em inglês.

## Até a 1.0

Uso real: times rodando o FireGuild em produção, e o que eles aprenderem virando correções no contrato enquanto ele ainda pode mudar. A 1.0.0 vem quando o contrato se sustentar.

## Depois da 1.0

- Várias instâncias num banco (D15).
- Status do CI no card e espelhamento de trackers externos (Jira, Linear, Azure Boards, GitHub Issues).
- A extensão Skills do MCP, quando o SDK de Go a rotear, e `fireguild skills sync`.
- Um provedor OIDC externo para o login.
- Entrevista de onboarding e skill de perfil pessoal; promover memória para skill; o resumo semanal do time.
- Verificação contra o código por símbolo; o mapa estrutural por repositório.
