# 02: Arquitetura

## Visão geral

```mermaid
flowchart TB
  subgraph Clientes["Clientes MCP"]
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
    CM[Code Mode<br/>sandbox]
    CUR[Curadoria e consolidação<br/>jobs agendados e por evento]
    ING[Ingestão<br/>hooks e webhooks]
    UI[Painel web]
  end

  subgraph Dados["Persistência"]
    PG[(Postgres<br/>busca textual + pgvector)]
    GIT[(Repositório git de skills<br/>fonte da verdade)]
  end

  subgraph Externos["Sistemas do time"]
    TR[Tracker: Azure Boards, Linear, Jira, GitHub Issues]
    VCS[Git: GitHub, GitLab, Azure Repos]
    OUT[Outros MCPs e APIs]
  end

  CC & CU & CX & HE -->|MCP| MCP
  CC & CU & CX -->|hooks de ciclo de vida| ING
  MCP --> SK & MEM & GW & CM
  CM --> GW
  GW --> OUT & TR
  SK <--> GIT
  MEM <--> PG
  CUR <--> PG
  ING --> PG
  VCS & TR -->|webhooks| ING
  UI --> PG
```

## Componentes

| Componente | Responsabilidade | Depende de |
|---|---|---|
| Endpoint MCP | Um transporte Streamable HTTP. Expõe ferramentas, recursos `skill://` e a extensão Skills. Valida o token OAuth e aplica o escopo | Auth |
| Hub de skills | Catálogo por camada (organização, time, pessoa), propostas, publicação e versões | Git, Postgres |
| Serviço de memória | Memória de trabalho, episódica e semântica, com busca híbrida e montagem de contexto | Postgres |
| Gateway | Conectores (MCPs externos e APIs) expostos com namespace, credenciais por usuário e auditoria | Auth, cofre de segredos |
| Code Mode | Recebe código do agente e o executa em sandbox com acesso só às ferramentas do gateway | Gateway, runtime de sandbox |
| Ingestão | Recebe eventos de hooks dos agentes e webhooks de git e tracker. Normaliza e grava | Postgres |
| Curadoria e consolidação | Jobs que transformam episódios em conhecimento, deduplicam, validam e geram propostas | Postgres, LLM configurável |
| Painel web | Board, sessões, memória, skills, fila de revisão e administração | API interna |

## Fluxos principais

### A. Agente usa uma skill
1. O cliente conecta ao endpoint e autentica por OAuth.
2. Se suportar a extensão Skills, chama `skills/list`. Se não, usa a ferramenta `skills_list`.
3. Para usar uma skill, lê o `SKILL.md` e os arquivos dela por `resources/read` (ou `skills_read`) e verifica o SHA-256.
4. O hub registra o uso, que vira sinal de curadoria e de painel.

### B. Agente propõe uma skill
1. O agente chama `skills_propose` com o conteúdo.
2. O hub valida o formato, procura segredos e calcula o risco.
3. Se o risco for baixo e a política permitir, publica na camada pessoal. Se não, cria uma proposta (PR no repositório de skills, ou um item na fila do painel).
4. Depois da aprovação, a skill é publicada e o digest muda. Os clientes veem a versão nova na próxima listagem (`ttlMs`).

### C. Memória de um dia de trabalho
1. Durante o dia, o agente anota a memória de trabalho (`working_note_append`), e os hooks enviam eventos da sessão.
2. Quando um PR é mergeado, o webhook dispara um resumo do diff, ligado ao commit, ao card e ao autor (episódico).
3. À noite, a consolidação transforma episódios em conhecimento semântico (decisões, gotchas, regras) como propostas, que passam pela curadoria (ver 06).
4. No dia seguinte, `session_context` entrega ao agente o que importa para aquele projeto.

## Stack proposta

| Camada | Escolha | Motivo |
|---|---|---|
| Servidor | Go | Binário único, SDK oficial de MCP em Go e experiência do autor com Go. *Decidido (D4)* |
| Banco | Postgres 17 com `pgvector` e a busca textual nativa (`tsvector`, `unaccent`) | Texto, vetor, filtros e transações num só lugar, com a imagem oficial `pgvector/pgvector`, sem extensões de terceiros. *Decidido (D5, D12)* |
| Skills | Repositório git (um por organização), com Postgres como índice | Revisão por PR, histórico e exportação de graça |
| Sandbox do Code Mode | Processo separado (workerd, Deno ou isolates V8) | O código do agente nunca roda no processo do hub. *Decisão em aberto* |
| Painel | SPA (React) servida pelo próprio binário, com atualizações por SSE | Um artefato só para implantar |
| Jobs | Fila em Postgres (`SKIP LOCKED`) | Nenhuma dependência extra |
| Embeddings | API compatível com a da OpenAI (OpenAI, Azure OpenAI, Ollama, vLLM) | Hub leve; para não mandar texto para fora, aponte para um servidor local. Cada organização pode ter o seu. *Decidido (D6)* |
| LLM (resumos, extração, contradições) | Provedores por organização: OpenAI, Claude, Gemini, OpenRouter, Ollama ou qualquer servidor compatível, com modelos em ordem de preferência por tarefa | Quem paga escolhe; custo contado por chamada, orçamento mensal, opção só local. *Decidido (D13)* |
| Implantação | `docker compose` (hub e Postgres); Helm depois | Self-host em minutos |

## Implantação típica: uma VPS para o time

```
Internet ──HTTPS──> Caddy/Traefik (TLS automático)
                       │
                       ├── fireguild      :8080  (MCP em /mcp, painel em /panel, hooks em /hooks, webhooks de git em /webhooks)
                       ├── sandbox        (rede interna, sem acesso externo além do gateway)
                       └── postgres       (volume persistente, só na rede interna)
```

- **Uma URL para o time:** `https://hub.suaempresa.com/mcp`. Cada pessoa adiciona essa URL ao seu cliente MCP e faz login por OAuth no primeiro uso.
- **Máquina de cada pessoa:** só a configuração MCP e, opcionalmente, os hooks do agente de código, instalados por `fireguild setup` (ver 03, onboarding).
- **Dimensionamento inicial:** uma VPS de 2 vCPU e 4 GB atende um time pequeno, desde que os embeddings sejam por API ou por um modelo local pequeno. *A validar com testes de carga na v0.2.*
- **Backup:** `fireguild backup` gera um `.tar.gz` com um `pg_dump` do banco, um `git bundle` de cada repositório de skills (com as branches de proposta), os registros de proposta e a auditoria, com o servidor rodando. `fireguild restore` carrega o banco com `pg_restore` numa única transação, sempre num banco vazio (restaurar nunca apaga dados), e desempacota os arquivos numa pasta temporária dentro do `data_dir`, só trocando no fim e guardando os anteriores em `.before-restore-<data>` quando há `-force`. O repositório de skills com remoto git é uma segunda cópia.
- **Uma ou várias organizações:** o mesmo servidor pode hospedar várias organizações (multi-tenant), por exemplo uma consultoria com um hub por cliente.
