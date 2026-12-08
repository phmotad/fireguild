# 02: Arquitetura

## Visão geral

```mermaid
flowchart TB
  subgraph Clients["Clientes MCP"]
    CC[Claude Code]
    CU[Cursor]
    CX[Codex CLI]
    HE[Hermes / agentes pessoais]
  end

  subgraph Hub["FireGuild (servidor)"]
    MCP[Endpoint MCP<br/>Streamable HTTP + OAuth 2.1]
    SK[Hub de skills]
    MEM[Serviço de memória]
    GW[Gateway de conectores]
    CM[Code Mode<br/>processo sandbox]
    CUR[Curadoria e consolidação<br/>jobs agendados e por evento]
    ING[Ingestão<br/>hooks e webhooks]
    UI[Painel web]
  end

  subgraph Data["Armazenamento"]
    PG[(Postgres<br/>busca textual + pgvector)]
    GIT[(Repositório git de skills<br/>fonte da verdade)]
  end

  subgraph External["Sistemas do time"]
    VCS[Git: GitHub, GitLab, Azure Repos]
    OUT[Outros servidores MCP e APIs]
  end

  CC & CU & CX & HE -->|MCP| MCP
  CC & CU & CX -->|hooks de ciclo de vida| ING
  MCP --> SK & MEM & GW & CM
  CM --> GW
  GW --> OUT
  SK <--> GIT
  MEM <--> PG
  CUR <--> PG
  ING --> PG
  VCS -->|webhooks| ING
  UI --> PG
```

## Componentes

| Componente | Responsabilidade | Depende de |
|---|---|---|
| Endpoint MCP | Um transporte Streamable HTTP. Expõe ferramentas e recursos `skill://`. Confere o token OAuth e aplica o escopo dele | Auth |
| Hub de skills | Catálogo por camada (organização, time, projeto, pessoa), propostas, publicação e versões | Git, Postgres |
| Serviço de memória | Memória de trabalho, episódica e semântica, com busca híbrida e montagem de contexto | Postgres |
| Gateway | Conectores (servidores MCP remotos e APIs OpenAPI) expostos sob um namespace, com credenciais por pessoa, políticas de aprovação e auditoria | Auth, segredos selados |
| Code Mode | Recebe código do agente e o roda num processo separado que só alcança as ferramentas do gateway (D7) | Gateway |
| Ingestão | Recebe eventos dos hooks dos agentes e webhooks de git. Normaliza e grava | Postgres |
| Curadoria e consolidação | Jobs que transformam episódios em conhecimento, deduplicam, verificam e criam propostas | Postgres, os modelos de linguagem da organização (D13) |
| Painel web | Board, sessões, memória, skills, fila de revisão e administração | Postgres |

## Fluxos principais

### A. Um agente usa uma skill
1. O cliente conecta ao endpoint e entra com OAuth.
2. Chama a ferramenta `skills_list` (a extensão Skills do MCP, `skills/list`, quando o SDK de Go a suportar).
3. Para usar uma skill, lê o `SKILL.md` e os arquivos dela por `resources/read` (ou `skills_read`) e confere o SHA-256.
4. O hub registra o uso, que alimenta a curadoria e o painel.

### B. Um agente propõe uma skill
1. O agente chama `skills_propose` com o conteúdo.
2. O hub confere o formato, procura segredos e calcula o risco.
3. Se o risco é baixo e a política permite, publica na camada pessoal. Senão, abre uma proposta (um pull request no remoto do repositório de skills, ou um item na fila do painel).
4. Depois de aprovada, a skill é publicada e o digest dela muda. Os clientes veem a versão nova na próxima listagem.

### C. A memória de um dia de trabalho
1. Durante o dia, o agente escreve notas de trabalho (`working_note_append`), e os hooks mandam os eventos da sessão.
2. Quando um PR é mergeado, o webhook gera um resumo dele, ligado ao commit, ao card e ao autor (episódico).
3. À noite, a consolidação transforma episódios em conhecimento semântico (decisões, armadilhas, regras) como rascunhos, que passam pela curadoria (ver 06).
4. No dia seguinte, `session_context` entrega ao agente o que importa naquele projeto.

## Stack

| Camada | Escolha | Motivo |
|---|---|---|
| Servidor | Go | Binário único, SDK oficial de MCP em Go, a experiência do autor. *Decidido (D4)* |
| Banco | Postgres 17 com `pgvector` e a busca textual nativa (`tsvector`, `unaccent`) | Texto, vetores, filtros e transações num só lugar, com a imagem oficial `pgvector/pgvector`, sem extensões de terceiros. Segurança por linha por organização (D16). *Decidido (D5, D12)* |
| Skills | Um repositório git por organização, com o Postgres como índice | Revisão por PR, histórico e exportação de graça |
| Sandbox do Code Mode | goja (JavaScript em Go), iniciado como processo separado (`fireguild sandbox`) a cada execução | O código do agente nunca roda no processo do hub e não tem API de arquivo, rede ou processo. *Decidido (D7)* |
| Painel | HTML renderizado no servidor (`html/template` do Go) servido pelo mesmo binário, CSS e ícones próprios, board ao vivo por SSE | Um artefato para implantar, CSP rígida, sem build de JavaScript |
| Jobs | Filas no Postgres (`SKIP LOCKED`) | Nenhuma dependência extra |
| Embeddings | API compatível com a da OpenAI (OpenAI, Azure OpenAI, Ollama, vLLM) | Hub leve; para manter o texto em casa, aponte para um servidor local. Cada organização pode ter o seu. *Decidido (D6)* |
| Modelos de linguagem (resumos, extração, contradições) | Provedores por organização: OpenAI, Claude, Gemini, OpenRouter, Ollama ou qualquer servidor compatível, com modelos em ordem de preferência por tarefa | Quem paga escolhe; custo contado por chamada, orçamento mensal, opção só local. *Decidido (D13)* |
| Implantação | `docker compose` (hub e Postgres) e um chart Helm | Self-host em minutos |
| Observabilidade | `/healthz`, `/readyz` e `/metrics` opcional no formato do Prometheus | *Decidido (D18)* |

## Implantação típica: uma VPS para o time

```
Internet ──HTTPS──> Caddy/Traefik (TLS automático)
                       │
                       ├── fireguild      :8080  (MCP em /mcp, painel em /panel, hooks em /hooks, webhooks de git em /webhooks)
                       │     └── fireguild sandbox (um processo por execução do Code Mode, sem arquivos nem rede)
                       └── postgres       (volume persistente, só na rede interna)
```

- **Uma URL para o time:** `https://hub.suaempresa.com/mcp`. Cada pessoa adiciona essa URL ao cliente MCP e entra com OAuth no primeiro uso.
- **Máquina de cada pessoa:** só a configuração MCP e, opcionalmente, os hooks do agente de código, instalados por `fireguild setup` (ver 03, onboarding).
- **Dimensionamento:** uma VPS de 2 vCPU e 4 GB atende um time pequeno, desde que os embeddings venham de uma API ou de um modelo local pequeno.
- **Uma instância por banco:** o hub pega um lock no Postgres ao iniciar; um segundo hub no mesmo banco se recusa a iniciar (D15).
- **Backup:** `fireguild backup` grava um `.tar.gz` com um `pg_dump` do banco, um `git bundle` de cada repositório de skills (com as branches de proposta), os registros de proposta e a auditoria, com o servidor rodando. `fireguild restore` carrega o banco com `pg_restore` numa única transação, sempre num banco vazio (restaurar nunca apaga dados), e desempacota os arquivos numa pasta temporária dentro do `data_dir`, só trocando no fim e guardando os anteriores em `.before-restore-<hora>` quando há `-force`. Um repositório de skills com remoto git é uma segunda cópia. Antes de migrar, `serve` e `migrate` fazem um backup e conferem que ele restaura.
- **Uma ou várias organizações:** o mesmo servidor pode hospedar várias organizações (multi-tenant), por exemplo uma consultoria com um hub por cliente.
