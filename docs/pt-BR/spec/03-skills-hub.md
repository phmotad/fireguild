# 03: Hub de skills

## Objetivo

Uma fonte única de skills por organização, servida por MCP a qualquer agente compatível. Os agentes podem propor skills novas, e a publicação é controlada.

## Formato

- O padrão é o **Agent Skills**: um diretório por skill, com o `SKILL.md` na raiz. O frontmatter YAML tem pelo menos `name` e `description`. Arquivos de apoio são opcionais (`references/`, `scripts/`, `templates/`, `assets/`).
- Limites, seguindo a extensão: no máximo 512 arquivos e 16 MiB por skill.
- Campos extras de frontmatter que o hub entende (os outros ficam como estão):

| Campo | Uso |
|---|---|
| `owner` | A pessoa ou o time responsável |
| `layer` | `org`, `team:<slug>`, `project:<slug>` ou `user:<id>` |
| `required` | `true` = uma camada mais baixa não pode desligá-la nem sobrescrevê-la |
| `risk` | `low`, `medium` ou `high`, para a política de publicação |
| `tags` | Busca e agrupamento |

## Como as skills chegam ao agente

### 1. Ferramentas (todo cliente)

| Ferramenta | Entrada | Saída |
|---|---|---|
| `skills_list` | `filter?`, `layer?` | nome, descrição, uri e digest |
| `skills_search` | `query` | skills ordenadas (BM25 sobre nome, descrição e corpo) |
| `skills_read` | `uri` | conteúdo e manifesto |
| `skills_propose` | `name`, `files[]`, `layer`, `reason` | id e status da proposta |
| `skills_remove` | `name`, `layer`, `reason?` | a proposta de remoção (`remove: true`), id e status |
| `skills_proposals` | `status?` | as suas propostas e as que você pode revisar |
| `skills_review` | `id`, `decision`, `note?` | aprova ou rejeita; exige o escopo `skills:review` e nunca vale para a própria proposta (11) |

Os esquemas de entrada exatos fazem parte do contrato público e são congelados pelos testes `TestContract*` ([versões](../versioning.md)).

### 2. Recursos

Cada arquivo é exposto como `skill://<org>/<layer>/<skill>/<arquivo>` e lido com `resources/read`, com um digest SHA-256 por arquivo.

### 3. A extensão Skills do MCP (`io.modelcontextprotocol/skills`): depois da 1.0

A extensão (`skills/list`, `skills/get`, `resources/directory/read`, `ttlMs`) ainda está em **beta**, e o SDK de Go (v1.9.0) só roteia métodos da especificação. O hub vai adicioná-la quando o SDK souber rotear; até lá, as ferramentas acima atendem todo cliente.

### 4. Sincronização local: depois da 1.0

Um `fireguild skills sync` que copia as skills efetivas para `.claude/skills/` ou `.agents/skills/`, para agentes que só leem skills do disco, está planejado, mas não entra na 1.0.

## Camadas e resolução

```
org (obrigatórias e padrão) → team:<slug> → project:<slug> → user:<id>
```

- Skills com o mesmo `name` se resolvem da camada mais específica para a mais geral, **menos** as marcadas com `required: true`, que não podem ser sobrescritas.
- Cada skill é identificada pelo par (hub, uri), nunca só pelo nome. Isso impede que uma skill de outro servidor MCP substitua uma do hub em silêncio.
- `skills_list` devolve o conjunto **efetivo** para quem chama, com a camada de onde cada skill vem.

## Ciclo de vida e publicação

`rascunho → em revisão → publicada → obsoleta`

| Risco | Exemplos | Política padrão (configurável) |
|---|---|---|
| Baixo | Skill pessoal, só texto, sem `scripts/` | Publicada direto na camada `user` |
| Médio | Skill de time ou de projeto, ou edição de uma skill existente | 1 aprovação de quem mantém a camada (11) |
| Alto | Camada `org`, `required: true`, skill com `scripts/` ou `allowed-tools` | Aprovação de um dono ou admin da organização, por PR no repositório |

- **Remover uma skill** também é uma proposta (`skills_remove`, ou "Propor remoção" na página da skill no painel): a branch apaga a pasta da skill, e aprovar tira a skill do catálogo. Segue a mesma revisão: baixo risco na camada pessoal, médio num time, alto em `org` ou quando a skill é `required`. Os arquivos ficam no histórico do repositório, então uma remoção se desfaz propondo a skill de novo.
- **Fonte da verdade:** um repositório git por organização. Uma proposta vira uma branch e um PR quando há remoto configurado (GitHub, GitLab ou Azure Repos), ou uma proposta interna aprovada no painel, que faz um commit.

### Com remoto

- O remoto de cada org fica em `remotes:` no `fireguild.yaml`: provedor, a URL https do repositório e a variável de ambiente com o token. O token chega ao git pelo ambiente, nunca pela linha de comando.
- Ao abrir a org, o hub liga o repositório local ao remoto: um remoto vazio recebe a `main` local; um hub sem skills adota a `main` do remoto; históricos divergentes param a org até alguém rodar `fireguild remote attach -org <o> -adopt`, que guarda a `main` local numa branch.
- **Propor** empurra a branch e abre o PR (título `[FireGuild] <skill> in <layer>`, ou `[FireGuild] remove <skill> from <layer>` numa remoção, com autor, risco, motivo e link para o painel).
- **Aprovar** (painel, MCP ou CLI) faz o merge pela API do forge, com o commit esperado; se o forge recusar (conflito, checks, proteção de branch), a proposta continua pendente com o motivo. A nota de quem revisou vira comentário no PR. **Rejeitar** fecha o PR com a nota.
- **Sincronização:** a cada `sync_interval` (2 min por padrão) e em `fireguild proposals sync`, o hub puxa a `main` do remoto (inclusive mudanças mergeadas direto no forge) e fecha as propostas cujos PRs foram mergeados ou fechados lá, com `forge:<login>` como quem decidiu. No Azure, que completa PRs em segundo plano, a proposta fica "merge pedido" até o merge aparecer na `main`.
- **Quem pode fazer merge no forge também publica.** As regras de risco e de revisão do FireGuild valem para o que é decidido no FireGuild; no forge, valem as permissões e a proteção de branch dele. Configure `CODEOWNERS` e revisões obrigatórias no repositório de skills para manter a mesma política.
- **Verificações automáticas em toda proposta:** frontmatter válido, limites de tamanho, varredura de segredos e detecção de prompt injection óbvio.
- Publicar muda o digest. Clientes que guardaram uma aprovação da versão antiga precisam aprovar de novo.

## Onboarding

`fireguild setup` faz três coisas:

1. Entra com OAuth (ou recebe um token) e escolhe a organização.
2. Escreve a entrada MCP do cliente: Claude Code, Cursor, Codex ou Hermes.
3. Instala os hooks de ciclo de vida se a pessoa concordar (`-hooks`, ver 05): Claude Code, Cursor e Codex.

Depois da 1.0: uma entrevista curta (pelo `setup` ou por uma skill `onboarding`) que escreve uma skill de perfil pessoal na camada `user` (stack preferida, estilo de commit, idioma, autonomia, o que sempre perguntar antes) e mostra as regras obrigatórias da organização.

## Skills de exemplo

`examples/skills/org` tem skills para começar o repositório de uma organização:

| Skill | Para |
|---|---|
| `write-card` | Um card com contexto, critérios de aceite testáveis e o que fica fora do escopo |
| `review-pr` | Revisão contra os critérios do card, os padrões do repositório e segurança |
