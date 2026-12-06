# 09: Roadmap

Uma versão de cada vez, cada uma utilizável por si só. Antes de abrir o repositório, a ideia é usar o hub num time real por 2 a 3 meses.

## v0.1: Hub de skills

**Entrega:** um servidor numa VPS que serve as skills da organização a qualquer cliente MCP, com propostas revisadas.

- Endpoint MCP (Streamable HTTP) com OAuth 2.1 (servidor de autorização embutido), organizações, times e papéis.
- Extensão Skills (`skills/list`, `skills/get`, `skill://`, digests) e as ferramentas alternativas (`skills_listar`, `skills_buscar`, `skills_ler`, `skills_propor`).
- Camadas org → team → user, com `required`.
- Repositório git por organização como fonte da verdade, propostas como PR (GitHub, GitLab ou Azure Repos) ou aprovadas pelo painel.
- `fireguild setup` para Claude Code, Cursor, Codex e Hermes, com a skill `onboarding`.
- Painel mínimo: login, catálogo de skills, fila de propostas, usuários e auditoria.
- `docker compose` com Caddy e Postgres, backup e restauração documentados.

**Critério de pronto:**
- Um time de 3 pessoas usa as mesmas skills em pelo menos 3 clientes diferentes.
- Uma skill proposta por agente é aprovada e aparece para os outros sem nenhuma ação manual na máquina deles.
- Teste automático de isolamento entre organizações passando.

## v0.2: Memória de trabalho e semântica

- Tabelas de memória, versões e arestas, com busca híbrida (BM25, vetor e RRF) e filtros.
- Ferramentas de memória e `contexto_inicio_sessao`.
- Hooks do Claude Code (primeiro cliente), com redação de segredos.
- Portão na gravação (06, nível 1).
- Primeiro conjunto de referência e o comando `hub eval`.

**Critério de pronto:** o conjunto de referência com hit@5 medido; uma decisão registrada por uma pessoa aparece no contexto do agente de outra pessoa no dia seguinte.

## v0.3: Episódica, consolidação e curadoria

- Webhooks de git, com `pr_summary` no merge.
- Consolidação diária e curadoria semanal (06, níveis 2 a 4).
- Validação contra o código (arquivo ou símbolo removido).
- Tela de curadoria com aprovação em lote.

## v0.4: Gateway e Code Mode

- Conectores (MCP remoto, MCP local em container, OpenAPI), credenciais em nome do usuário, perfis de ferramentas e busca de ferramentas.
- Code Mode com sandbox em processo separado e seus limites.
- Hooks de Cursor e Codex.

## v0.5: Painel do time

- Adaptadores de tracker (começando por Azure Boards e Linear), ligação branch ↔ card ↔ PR ↔ sessão.
- Telas Board, Sessão e Pessoa, com atualização ao vivo, e as opções de visibilidade.

## v1.0: Estabilidade

- API e ferramentas MCP com contrato estável (SemVer).
- Migrações automáticas com backup verificado.
- Documentação de self-host, de operação e de segurança.
- Chart Helm, releases assinadas e SBOM.
