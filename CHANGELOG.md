# Changelog

O que muda em cada versão do FireGuild. O formato segue o [Keep a Changelog](https://keepachangelog.com/pt-BR/1.1.0/) e as versões seguem o [versionamento semântico](https://semver.org/lang/pt-BR/). O que conta como contrato e como algo é depreciado está em [docs/versioning.md](docs/versioning.md).

Cada mudança entra na seção `Unreleased` no mesmo PR que a faz, numa destas seções: `Added`, `Changed`, `Deprecated`, `Removed`, `Fixed`, `Security`.

## [Unreleased]

O caminho para a 1.0.0 ([spec 09](docs/spec/09-roadmap.md#v10-estabilidade)).

### Added

- Chart do Helm em `deploy/helm/fireguild`: uma réplica com `Recreate`, contêiner sem root e só leitura, probes em `/healthz` e `/readyz`, ingress e `ServiceMonitor` opcionais. Vai junto de cada release.
- Imagem assinada com cosign keyless, com SBOM e proveniência; releases com `SHA256SUMS` assinado, SBOM SPDX e o chart (D17).
- `fireguild secrets rekey`: sela de novo todos os segredos guardados com uma nova `FIREGUILD_SECRET_KEY`, numa transação, com o hub parado.
- Guias de [operação](docs/operacao.md) (Helm, conferir assinaturas, atualizar, backup e restauração, trocar a chave, monitorar) e de [segurança](docs/seguranca.md) (endurecimento, o que cada papel vê).
- `/metrics` no formato do Prometheus, desligado por padrão e protegido por `FIREGUILD_METRICS_TOKEN`: requisições, chamadas do gateway, Code Mode, filas de webhooks e embeddings, eventos de hook. Sem dados de pessoas (D18).
- `/readyz`, que responde `503` quando o banco não responde.
- Política de versões e contrato público ([docs/versioning.md](docs/versioning.md)). Testes `TestContract*` congelam as ferramentas MCP e seus esquemas, os eventos de hook, os provedores de webhook, as rotas HTTP, os comandos e flags da CLI, as chaves da configuração e as variáveis `FIREGUILD_*`.
- `fireguild migrate` com `-check`, que diz o que vai rodar. Antes de migrar, o `serve` e o `migrate` fazem um backup e conferem que ele restaura (`-skip-backup` para quem faz backup por fora).
- Uma instância por banco, garantida por trava no Postgres (D15).
- `fireguild export`: os dados de uma organização num `.tar.gz` (skills em git, memória em markdown, tabelas em JSON Lines, auditoria) sem segredos.
- `fireguild users erase`: exclusão física de uma pessoa sob pedido (LGPD e GDPR), com o que fica anonimizado e o registro na auditoria.
- `SECURITY.md`, com o canal privado e os prazos para relatar falhas.
- `govulncheck` no CI.

### Changed

- O login volta ao endereço de onde veio com os parâmetros (`?project=`).
- Visual novo do painel e do login: barra lateral escura com ícones próprios e troca de organização, busca na memória no topo, cartões, tabelas, botões e board redesenhados, modo escuro revisto. Só CSS e SVG, sem bibliotecas nem fontes externas.

### Fixed

- A aba do Overview ficava sem título quando a organização não tinha nome.
- Fechar a trava de instância libera todas as posses da sessão, mesmo que ela tenha sido retomada duas vezes.

### Security

- Isolamento por organização no Postgres com RLS (D16). Toda tabela com `org` tem uma política `FORCE`, e o hub roda com um papel sem `BYPASSRLS`. Uma consulta que esqueça o filtro de organização não enxerga as outras.
- Limite de tentativas no login, por conta (5) e por endereço (20), com espera que dobra até 1 hora e registro na auditoria.
- Com `trust_proxy`, o endereço do cliente é o último do `X-Forwarded-For` (o que o proxy acrescentou), não o primeiro, que o cliente escolhe.

## [0.5.0]

Painel do time.

### Added

- Cards próprios por projeto, com id legível (`APP-12`), colunas, responsável e etiquetas, no painel, na CLI (`fireguild cards`) e nas ferramentas `cards_list`, `card_get`, `card_create` e `card_update`.
- Ligações automáticas: a branch `feat/APP-12-…` e o PR ligam ao card, a sessão herda o card da branch e o merge pode mover o card.
- Tela Sessão, com visibilidade por organização e projeto (D14).
- Board ao vivo por SSE, com arrastar entre colunas.
- Tela Pessoa: sessões, PRs e cards da semana, sem ranking.

## [0.4.0]

Gateway e Code Mode.

### Added

- Conectores MCP remotos, com ferramentas liberadas uma a uma e concessões por projeto, time e pessoa.
- Credencial de cada pessoa nos conectores: OAuth com o servidor remoto ou chave pessoal.
- Conectores OpenAPI.
- Política por ferramenta (permitida, com aprovação, bloqueada), perfis de ferramentas, `tools_search` e `tools_call`.
- `fireguild bridge` para servidores MCP locais (stdio).
- Code Mode: `code_run` num processo isolado, com definições TypeScript.
- Hooks do Cursor e do Codex.

## [0.3.0]

Memória episódica, consolidação e curadoria.

### Added

- Provedores e modelos de linguagem por organização (D13), com tela Modelos e `fireguild llm`.
- Imagem pública multiarquitetura e guia de self-host.
- Webhooks de git (GitHub, GitLab, Azure DevOps): o merge de um PR vira memória do time.
- Consolidação diária da memória em rascunhos para revisão.
- Curadoria semanal e a tela de curadoria com aprovação em lote.

## [0.2.0]

Memória de trabalho e semântica.

### Added

- Postgres com `pgvector` para tudo (D5, D12).
- Memória do time com busca híbrida (texto, vetor, grafo e RRF) e portão na gravação.
- Ferramentas de memória e `session_context`.
- Hooks do Claude Code e `fireguild setup` para o Hermes.
- `fireguild eval`, com um conjunto de referência.

## [0.1.0]

Hub de skills.

### Added

- Endpoint MCP com skills em camadas num repositório git, busca e propostas.
- Contas, organizações, times, projetos, concessões, papéis, tokens com escopo e contas de serviço.
- OAuth 2.1 embutido e `fireguild setup` para Claude Code, Cursor e Codex.
- Painel: catálogo, propostas, membros, projetos e auditoria.
- Propostas como pull requests (GitHub, GitLab, Azure Repos), backup e restauração.

[Unreleased]: https://github.com/phmotad/fireguild/commits/main
