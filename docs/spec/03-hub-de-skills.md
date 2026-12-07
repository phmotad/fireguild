# 03: Hub de skills

## Objetivo

Uma fonte única de skills por organização, servida por MCP a qualquer agente compatível. Agentes podem propor skills novas, e a publicação é controlada.

## Formato

- O padrão é **Agent Skills**: um diretório por skill, com `SKILL.md` na raiz. O frontmatter YAML tem pelo menos `name` e `description`. Arquivos de apoio são opcionais (`references/`, `scripts/`, `templates/`, `assets/`).
- Limites, seguindo a extensão: no máximo 512 arquivos e 16 MiB por skill.
- Campos extras de frontmatter que o hub entende (os demais são preservados sem alteração):

| Campo | Uso |
|---|---|
| `owner` | Pessoa ou time responsável |
| `layer` | `org`, `team:<slug>` ou `user:<id>` |
| `required` | `true` = a camada de baixo não pode desligar nem sobrescrever |
| `risk` | `low`, `medium` ou `high`, para a política de publicação |
| `tags` | Busca e agrupamento |

## Como as skills chegam ao agente

### 1. Extensão Skills do MCP (`io.modelcontextprotocol/skills`)

- O servidor declara `resources` e `"io.modelcontextprotocol/skills": {"directoryRead": true}`.
- `skills/list` é paginado. Cada entrada tem a `uri` do `SKILL.md`, o `frontmatter` e o manifesto de arquivos (`uri`, `digest: sha256:<hex>`, `size`).
- `skills/get` atualiza uma entrada.
- O conteúdo é lido por `resources/read`, e o diretório por `resources/directory/read`.
- `ttlMs` e `cacheScope` indicam por quanto tempo o cliente pode usar o cache.
- Cada arquivo é exposto como `skill://<org>/<layer>/<skill>/<arquivo>`.

> A especificação da extensão ainda é **beta**, e o suporte nos clientes está em implementação. O hub precisa acompanhar as mudanças no formato e testar contra os clientes reais (ver 09).

### 2. Alternativa por ferramentas (para clientes sem a extensão)

| Ferramenta | Entrada | Saída |
|---|---|---|
| `skills_list` | `filtro?`, `camada?` | nome, descrição, uri e digest |
| `skills_search` | `consulta` | skills ranqueadas (BM25 sobre nome, descrição e corpo) |
| `skills_read` | `uri` | conteúdo e manifesto |
| `skills_propose` | `nome`, `arquivos[]`, `camada`, `motivo` | id da proposta e status |
| `skills_proposals` | `status?` | suas propostas e as que você pode revisar |
| `skills_review` | `id`, `decisão`, `nota?` | aprova ou rejeita; exige o escopo `skills:review` e nunca vale para a própria proposta (11) |

### 3. Sincronização local (opcional)

`fireguild skills sync` copia as skills efetivas para `.claude/skills/`, `.agents/skills/` ou para o diretório que o agente lê. Serve para agentes que só leem skills do disco. A cópia é de leitura, e mudanças voltam como proposta.

## Camadas e resolução

```
org (obrigatórias e padrão) → team:<slug> → project:<slug> → user:<id>
```

- Skills com o mesmo `name` são resolvidas da camada mais específica para a mais geral, **exceto** as marcadas como `required: true`, que não podem ser sobrescritas.
- Cada skill é identificada pelo par (hub, uri), nunca só pelo nome. Isso evita que uma skill de outro servidor MCP substitua silenciosamente uma do hub.
- `skills/list` retorna o conjunto **efetivo** para quem fez a chamada, com a camada de origem de cada skill.

## Ciclo de vida e publicação

`rascunho → em revisão → publicada → obsoleta`

| Risco | Exemplos | Política padrão (configurável) |
|---|---|---|
| Baixo | Skill pessoal, só texto, sem `scripts/` | Publica direto na camada `user` |
| Médio | Skill de time ou de projeto, ou edição de skill existente | 1 aprovação de quem mantém a camada (11) |
| Alto | Camada `org`, `required: true`, skill com `scripts/` ou `allowed-tools` | Aprovação do dono da organização, por PR no repositório |

- **Fonte da verdade:** um repositório git por organização. Uma proposta vira uma branch e um PR, quando há remoto configurado (GitHub, GitLab ou Azure Repos), ou uma proposta interna aprovada pelo painel, que gera um commit.

### Com remoto (v0.1, fatia 5)

- O remoto de cada org fica em `remotes:` no `fireguild.yaml`: provedor, URL https do repositório e a variável de ambiente com o token. O token vai para o git pelo ambiente, nunca pela linha de comando.
- Ao abrir a org, o hub liga o repositório local ao remoto: remoto vazio recebe o `main` local; hub sem skills adota o `main` do remoto; histórias divergentes param a org até alguém rodar `fireguild remote attach -org <o> -adopt`, que guarda o `main` local num branch.
- **Propor** empurra a branch e abre o PR (título `[FireGuild] <skill> in <camada>`, com autor, risco, motivo e link para o painel).
- **Aprovar** (painel, MCP ou CLI) faz o merge pela API do forge, com o commit esperado; se o forge recusar (conflito, checks, proteção de branch), a proposta continua pendente com o motivo. A nota do revisor vira comentário no PR. **Rejeitar** fecha o PR com a nota.
- **Sincronização:** a cada `sync_interval` (padrão 2 min) e em `fireguild proposals sync`, o hub traz o `main` do remoto (inclusive mudanças mergeadas direto no forge) e fecha as propostas cujos PRs foram mergeados ou fechados lá, com `forge:<login>` como quem decidiu. No Azure, que completa PRs em segundo plano, a proposta fica "merge pedido" até o merge aparecer no `main`.
- **Quem pode mergear no forge também publica.** As regras de risco e de quatro olhos do FireGuild valem para o que é decidido nele; no forge, valem as permissões e a proteção de branch de lá. Configure `CODEOWNERS` e revisão obrigatória no repositório de skills para manter a mesma política.
- **Validações automáticas em toda proposta:** frontmatter válido, limites de tamanho, varredura de segredos, links quebrados e detecção de prompt injection óbvio. Se houver `tests/` na skill, os casos rodam.
- Publicar muda o digest. Clientes que guardaram aprovação para a versão antiga precisam aprovar de novo, como a extensão manda.

## Onboarding: "como você trabalha"

No primeiro uso, `fireguild setup` (ou a skill `onboarding` pelo próprio agente) faz cinco coisas:

1. Faz login por OAuth e escolhe a organização e o time.
2. Configura a entrada MCP no cliente: Claude Code, Cursor, Codex ou Hermes.
3. Instala os hooks de ciclo de vida, se a pessoa aceitar (`-hooks`, ver 05): Claude Code, Cursor e Codex.
4. Faz uma entrevista curta para gerar o perfil pessoal na camada `user`: stack preferida, estilo de commit, idioma, nível de autonomia desejado e o que o agente deve sempre perguntar antes.
5. Mostra as regras obrigatórias da organização, que não podem ser alteradas.

O perfil gerado é uma skill `perfil-<usuario>` comum, editável e versionada.

## Skills iniciais embutidas (pacote padrão)

| Skill | Para |
|---|---|
| `onboarding` | Entrevista e configuração descritas acima |
| `escrever-card` | Card com contexto, critérios de aceite testáveis e fora de escopo |
| `revisar-pr` | Revisão contra critérios do card, padrões do repositório e segurança |
| `registrar-decisao` | Gravar uma decisão técnica com contexto e alternativas na memória |
| `propor-skill` | Transformar uma solução repetida numa skill nova |
| `inicio-de-sessao` | Carregar contexto do projeto e memória de trabalho |
