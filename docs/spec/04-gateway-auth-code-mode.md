# 04: Gateway, autenticação e Code Mode

## Autenticação (OAuth 2.1)

O hub segue a especificação de autorização do MCP (revisão 2026-07-28).

- **O hub é o servidor de recurso.** Ele publica os metadados do recurso protegido, que indicam qual servidor de autorização usar.
- **O servidor de autorização** pode ser o embutido no hub (padrão, para self-host simples) ou um provedor externo via OIDC: Keycloak, Entra ID, Google Workspace, GitHub.
- **O fluxo** é Authorization Code com PKCE. Clientes MCP fazem login no navegador no primeiro uso.
- **Os tokens** são emitidos para o hub (audience) e têm escopos. O hub **nunca repassa o token do cliente** para sistemas externos (ver Gateway).
- **Tokens de serviço** existem para hooks, webhooks e jobs. Têm escopo mínimo, são revogáveis e listados no painel.

### Como a v0.1 implementa (fatia 3)

| Peça | Detalhe |
|---|---|
| Descoberta | `401` com `WWW-Authenticate: Bearer resource_metadata=...`; metadados do recurso (RFC 9728) em `/.well-known/oauth-protected-resource[/mcp]`; metadados do servidor (RFC 8414) em `/.well-known/oauth-authorization-server` |
| Registro do cliente | Client ID Metadata Document (o `client_id` é uma URL https; o hub busca o documento com proteção contra SSRF e cache de 1 h) e, para clientes antigos, registro dinâmico (RFC 7591), que pode ser desligado |
| Redirect | https, loopback http (qualquer porta) ou esquema próprio do app; nunca fragmento |
| Fluxo | Authorization Code com PKCE `S256` obrigatório; `resource` (RFC 8707) obrigatório e igual a `<public_url>/mcp`; `iss` na resposta (RFC 9207) |
| Login | Conta convidada por `fireguild users invite` define a senha no link (mínimo 12 caracteres, bcrypt); limite de tentativas por IP e por conta |
| Consentimento | Tela mostra cliente, destino do redirect, organização, projeto e escopos; `admin` vem desmarcado e só aparece para `owner`/`admin` |
| Tokens | Acesso de 1 h, preso ao recurso; refresh de 30 dias que gira a cada uso. Reusar um refresh ou um código revoga a família inteira. Revogação (RFC 7009) em `/oauth/revoke` |
| Atrás de proxy | `public_url` (ou `FIREGUILD_PUBLIC_URL`) define issuer e recurso; `FIREGUILD_TRUST_PROXY` faz o hub ler `X-Forwarded-For` |

Tokens pessoais (`fireguild tokens new`) continuam valendo para hooks, CI e clientes sem OAuth.

### Configurar os agentes: `fireguild setup`

Roda na máquina do dev, dentro do repositório. Escreve a entrada `fireguild` em `.mcp.json` (Claude Code) e `.cursor/mcp.json` (Cursor), com o header `Fireguild-Repo` vindo do `git remote`, e em `~/.codex/config.toml` (Codex; global, então só com `-project`). Nunca grava token: ou o agente faz login OAuth no primeiro uso, ou a config referencia uma variável de ambiente (`-token-env`). Guarda `.bak` do arquivo anterior e tem `-dry-run`.

### Papéis e escopos

Papéis, projetos, concessões, escopos de token e contas de serviço estão em [11-projetos-e-permissoes.md](11-projetos-e-permissoes.md).

## Multi-tenant

- Toda linha do banco carrega `org_id`. O isolamento é aplicado por Row-Level Security no Postgres **e** checado na aplicação.
- Projetos ficam dentro da organização. A memória e as skills podem ter escopo de projeto.
- Um usuário pode pertencer a várias organizações, e o token é emitido para uma de cada vez.

## Gateway de conectores

Um único endpoint MCP que agrega as ferramentas da organização.

| Tipo de conector | Como funciona |
|---|---|
| MCP remoto | O hub faz proxy para outro servidor MCP (por exemplo, Azure DevOps, Linear ou Sentry) |
| MCP local (stdio) | O hub roda o servidor num container isolado e fala por stdio |
| API HTTP | Descrita por OpenAPI. O hub gera as ferramentas a partir das operações escolhidas |

### Regras

- **Namespace:** as ferramentas aparecem como `<conector>__<ferramenta>`, por exemplo `azuredevops__wit_create_work_item`.
- **Credenciais:**
  - Por padrão, **em nome do usuário**: cada pessoa conecta a própria conta no sistema externo uma vez, e o hub guarda o token criptografado.
  - Credencial compartilhada só se o `org_owner` marcar explicitamente, e ela aparece na auditoria como "credencial da organização".
- **Perfis de ferramentas:** conjuntos nomeados (`dev`, `produto`, `suporte`) para não expor centenas de ferramentas de uma vez. O cliente recebe só o perfil dele, e o resto fica acessível pela busca de ferramentas.
- **Busca de ferramentas:** `ferramentas_buscar(consulta)` retorna as ferramentas relevantes com esquema, para carregar sob demanda.
- **Política por ferramenta:** `permitida`, `requer_aprovacao` (o hub devolve um pedido de confirmação, via elicitation quando o cliente suportar) ou `bloqueada`. Ferramentas que escrevem em sistemas externos começam como `requer_aprovacao`.
- **Auditoria:** toda chamada registra quem fez, por qual cliente, qual ferramenta, o hash dos argumentos, o status, a duração e o custo estimado. A auditoria não pode ser desligada por quem é auditado.

## Code Mode

O agente escreve **código** que chama as ferramentas, em vez de pedir uma ferramenta por vez. Os dados intermediários ficam no sandbox, e só o resultado volta para o modelo, o que economiza tokens quando há muitas ferramentas ou muitos dados. É o padrão descrito pela Cloudflare (Code Mode) e pela Anthropic (code execution with MCP).

### Ferramentas expostas

| Ferramenta | O que faz |
|---|---|
| `ferramentas_buscar` | Retorna as definições tipadas (TypeScript) das ferramentas relevantes |
| `codigo_executar` | Recebe código TypeScript ou JavaScript, executa no sandbox e devolve o valor final, os logs e as chamadas feitas |

Code Mode é **opcional**: as ferramentas normais do gateway continuam disponíveis. Para uma chamada simples, a chamada direta é mais rápida e mais fácil de auditar.

### Sandbox: requisitos obrigatórios

- Roda num **processo separado** do hub, nunca dentro dele. Opções a avaliar: workerd, Deno com permissões zeradas, isolates V8 ou container com gVisor. Ver 10.
- Sem sistema de arquivos, sem rede e sem variáveis de ambiente. O **único** canal é uma chamada interna ao gateway, com o escopo do token do usuário.
- Limites por execução (configuráveis): 30 s de tempo total, 128 MB de memória, 100 chamadas de ferramenta e 1 MB de saída.
- Ferramentas com política `requer_aprovacao` **não** ficam disponíveis no Code Mode, porque não há como pedir confirmação no meio do código. O agente precisa chamá-las direto.
- O código executado e cada chamada interna vão para a auditoria, ligados à mesma sessão.
