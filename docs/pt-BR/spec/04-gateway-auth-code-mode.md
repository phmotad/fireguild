# 04: Gateway, autenticação e Code Mode

## Autenticação (OAuth 2.1)

O hub segue a especificação de autorização do MCP (revisão 2026-07-28).

- **O hub é o servidor de recursos.** Ele publica os metadados do recurso protegido, que dizem qual servidor de autorização usar.
- **O servidor de autorização** vem embutido no hub, para um self-host simples. Um provedor OIDC externo (Keycloak, Entra ID, Google Workspace, GitHub) está planejado para depois da 1.0.
- **O fluxo** é Authorization Code com PKCE. Os clientes MCP entram pelo navegador no primeiro uso.
- **Tokens** são emitidos para o hub (audiência) e carregam escopos. O hub **nunca repassa o token do cliente** para sistemas externos (ver Gateway).
- **Tokens de serviço** existem para hooks, webhooks e jobs. Têm escopos mínimos, podem ser revogados e aparecem no painel.

### Implementação

| Peça | Detalhe |
|---|---|
| Descoberta | `401` com `WWW-Authenticate: Bearer resource_metadata=...`; metadados do recurso (RFC 9728) em `/.well-known/oauth-protected-resource[/mcp]`; metadados do servidor (RFC 8414) em `/.well-known/oauth-authorization-server` |
| Registro de clientes | Client ID Metadata Document (o `client_id` é uma URL https; o hub baixa o documento com proteção contra SSRF e cache de 1 h) e, para clientes mais antigos, registro dinâmico (RFC 7591), que pode ser desligado |
| Redirecionamento | https, http em loopback (qualquer porta) ou o esquema do próprio app; nunca com fragmento |
| Fluxo | Authorization Code com PKCE `S256` obrigatório; `resource` (RFC 8707) obrigatório e igual a `<public_url>/mcp`; `iss` na resposta (RFC 9207) |
| Login | Uma conta convidada com `fireguild users invite` define a senha pelo link (pelo menos 12 caracteres, bcrypt). Depois de 5 falhas seguidas a conta espera 1 minuto, dobrando até 1 hora; um endereço, depois de 20. Falhas e bloqueios vão para a auditoria |
| Consentimento | A tela mostra o cliente, para onde ele redireciona, a organização, o projeto e os escopos; `admin` começa desmarcado e só aparece para `owner`/`admin` |
| Tokens | Tokens de acesso de 1 h presos ao recurso; refresh tokens de 30 dias trocados a cada uso. Reusar um refresh token ou um código revoga a família inteira. Revogação (RFC 7009) em `/oauth/revoke` |
| Atrás de proxy | `public_url` (ou `FIREGUILD_PUBLIC_URL`) define o emissor e o recurso; `trust_proxy` (`FIREGUILD_TRUST_PROXY`) faz o hub pegar o endereço do cliente da última entrada do `X-Forwarded-For`, a que o proxy acrescentou |

Tokens pessoais (`fireguild tokens new`) continuam funcionando para hooks, CI e clientes sem OAuth.

### Configurar os agentes: `fireguild setup`

Roda na máquina do desenvolvedor, dentro do repositório. Escreve a entrada `fireguild` em `.mcp.json` (Claude Code) e `.cursor/mcp.json` (Cursor), com o header `Fireguild-Repo` tirado do `git remote`, e em `~/.codex/config.toml` (Codex; global, por isso só com `-project`). Nunca grava um token: ou o agente entra com OAuth no primeiro uso, ou a configuração referencia uma variável de ambiente (`-token-env`). Guarda um `.bak` do arquivo anterior e tem `-dry-run`.

### Papéis e escopos

Papéis, projetos, concessões, escopos de token e contas de serviço estão em [11-projects-and-permissions.md](11-projects-and-permissions.md).

## Multi-tenant

- Toda linha de dado de organização carrega a coluna `org`. O isolamento é conferido na aplicação **e** imposto pelo Row-Level Security do Postgres (D16):
  - cada tabela com `org` tem a política `org_isolation`, com `FORCE ROW LEVEL SECURITY`. Uma linha só aparece, e só pode ser gravada, quando o `org` dela é o valor `fireguild.org` da conexão; o valor `*` cobre todas as organizações;
  - o código diz a organização pelo `context` (o pacote `tenant`). A conexão passa esse valor ao Postgres antes de cada comando, só quando ele muda. Uma transação desfeita desfaz o valor também;
  - sem organização no `context`, nenhuma linha dessas tabelas aparece (falha fechada);
  - os caminhos que cruzam organizações usam `tenant.All` com um motivo de uma lista fechada: `auth` (achar um token, código ou estado de login pelo segredo), `instance` (superadmin), `person` (as organizações de uma pessoa), `worker` (jobs em segundo plano), `admin` (linha de comando e testes);
  - quando o hub conecta como superusuário, como no compose, ele cria o papel `fireguild_app` (sem `BYPASSRLS`, sem login), concede a ele as tabelas e roda `SET ROLE` em cada conexão. Migrações e índices criados sob demanda rodam numa conexão separada, com o papel dono;
  - conectado como um dono comum (Postgres gerenciado), a política forçada já vale; um papel não superusuário com `BYPASSRLS` é recusado na inicialização.
- Projetos ficam dentro da organização. Memória e skills podem ter escopo de projeto.
- Uma pessoa pode pertencer a várias organizações, e um token é emitido para uma de cada vez.

## Gateway de conectores

Um único endpoint MCP que reúne as ferramentas da organização.

| Tipo de conector | Como funciona |
|---|---|
| MCP remoto | O hub faz proxy para outro servidor MCP (por exemplo Azure DevOps, Linear ou Sentry) |
| MCP local (stdio) | O servidor roda ao lado do hub, por `fireguild bridge -- <comando>`, que o expõe por HTTP; o hub o trata como um MCP remoto. O hub nunca recebe o socket do Docker, que daria a ele o controle da máquina, e quem opera decide como o container é isolado (usuário sem privilégio, sem rede, gVisor) |
| API HTTP | Descrita por OpenAPI. O hub gera ferramentas a partir das operações escolhidas |

### Regras

- **Namespace:** as ferramentas aparecem como `<conector>__<ferramenta>`, por exemplo `azuredevops__wit_create_work_item`.
- **Credenciais:**
  - Por padrão, **em nome da pessoa**: cada pessoa conecta a própria conta no sistema externo uma vez, e o hub guarda o token selado.
  - Uma credencial compartilhada só quando um dono da organização a define explicitamente, e ela aparece na auditoria como "credencial da organização".
- **Perfis de ferramentas:** conjuntos com nome (`dev`, `product`, `support`) para não expor centenas de ferramentas de uma vez. O cliente recebe só o perfil dele, e o resto fica acessível pela busca de ferramentas.
- **Busca de ferramentas:** `tools_search(query)` devolve as ferramentas relevantes com os esquemas, para carregar sob demanda.
- **Política por ferramenta:** `allowed`, `approve` (pede aprovação) ou `blocked`. Para aprovar, o hub pergunta à pessoa por elicitation quando o cliente suporta; quando não suporta, devolve um pedido que a pessoa aprova no painel, e o agente chama de novo. Ferramentas que escrevem em sistemas externos começam como `approve`.
- **Auditoria:** cada chamada registra quem fez, de qual cliente, qual ferramenta, o hash dos argumentos, o status, a duração e o custo estimado. Quem é auditado não pode desligar a auditoria.

### Implementação: conectores MCP remotos

| Peça | Detalhe |
|---|---|
| Cadastro | `owner` e `admin` cadastram um servidor MCP remoto (Streamable HTTP) na tela Conectores ou com `fireguild connectors add`. O nome do conector prefixa as ferramentas dele: `tracker__create_issue` |
| Credencial | Nenhuma, ou uma credencial da organização num header (`Authorization` por padrão; um token sem esquema vira `Bearer`). Só um `owner` define a credencial da organização, muda o endereço ou o header de um conector que tem uma, ou o remove: um admin poderia mandar a credencial do time para outro servidor. A credencial é selada com `FIREGUILD_SECRET_KEY` e nunca volta: o painel mostra só o final dela. Redirecionamentos ficam na mesma origem, então ela nunca segue para outro host |
| Ferramentas | O hub lê as ferramentas do servidor no cadastro e quando alguém pede. As novas chegam desligadas, e só as ligadas são oferecidas. Se o servidor muda a descrição, o esquema ou as anotações de uma ferramenta ligada, ela fica retida até alguém ligá-la de novo, porque uma descrição nova pode trazer instruções para o agente. Ferramentas que somem do servidor são marcadas |
| Concessões | Por projeto (nas sessões daquele projeto), time ou pessoa. Exigem o escopo `connectors:use` no token, que está no padrão dos tokens novos e no consentimento OAuth. As ferramentas entram na lista da sessão quando ela começa, e concessão, aprovação e estado do conector são conferidos de novo a cada chamada |
| Chamada | O hub mantém uma sessão MCP por conector e abre outra só quando o servidor perdeu a anterior (a chamada nunca chegou a ele). 60 s por chamada e 1 MB por resposta. O erro de uma ferramenta volta ao agente como resultado |
| Registro | Cada chamada vai para `connector_calls`: quem, token, cliente, projeto, conector, ferramenta, credencial usada, hash SHA-256 dos argumentos (os argumentos não são guardados), status (`ok`, `tool_error`, `failed`, `denied`), duração e hora. Remover um conector mantém o registro. Mudanças de cadastro vão para a auditoria da org |

### Implementação: a conta de cada pessoa

| Peça | Detalhe |
|---|---|
| Modos | Além de nenhuma credencial e da credencial da organização, um conector pode pedir a conta de cada pessoa: **OAuth** ("cada pessoa entra") ou uma **chave pessoal** num header. Nesses modos o agente nunca usa a conta de outra pessoa: sem conta ligada, a chamada volta com erro e um link para a tela Conectores, e o registro marca `no_account` |
| Descoberta | O hub chama o servidor sem credencial, lê `resource_metadata` e `scope` do `WWW-Authenticate` (ou tenta `/.well-known/oauth-protected-resource`), baixa os metadados do servidor de autorização e confere o `issuer`. PKCE S256 é obrigatório. Os endereços precisam ser https, ou http no próprio host do conector ou em loopback |
| Cliente | Na ordem: um `client_id` digitado à mão (com um segredo opcional, selado), o documento de metadados do cliente em `/oauth/connector-client` (só com `public_url` https e se o servidor aceitar) ou registro dinâmico, feito uma vez por conector. O endereço de retorno é `public_url` + `/panel/connectors/callback` |
| Fluxo | "Conectar minha conta" cria um `state` e um verificador PKCE, guardados por 10 minutos, presos à pessoa e de uso único, e manda o parâmetro `resource`. Na volta, o hub confere o dono do `state` e o `iss`, troca o código e sela o token por pessoa e conector |
| Renovação | O hub renova o token um minuto antes de expirar, com a linha travada para que chamadas simultâneas renovem uma vez só. Se o servidor recusa a conta, ela é marcada com o erro e a pessoa reconecta. Desconectar revoga o token quando o servidor oferece revogação. Mudar o endereço ou o cliente apaga as contas |
| Sessões | Uma sessão MCP por pessoa e conector, fechada depois de 15 minutos parada. O admin sincroniza as ferramentas com a própria conta. A página do conector lista quem conectou e quando, sem mostrar tokens |

### Implementação: conectores OpenAPI

| Peça | Detalhe |
|---|---|
| Cadastro | Um conector `openapi` aponta para um documento OpenAPI 3 (JSON ou YAML, até 5 MB) pelo endereço, ou recebe o documento colado no painel ou por `-spec`. Swagger 2.0 é recusado com a dica de convertê-lo. O documento é lido ao salvar, então um documento quebrado é recusado na hora |
| Endereço das chamadas | O endereço base vem do campo informado ou do primeiro `servers` do documento (com as variáveis no padrão), e fica gravado. Ler o documento de novo nunca o muda: não é o documento que decide para onde vai a credencial. Mudar o endereço base segue a regra do endereço MCP (só o `owner` quando há credencial da organização, que precisa ser informada de novo; as contas das pessoas são apagadas) |
| Ferramentas | Cada operação vira uma ferramenta, com o nome do `operationId` ou `método_caminho`. Parâmetros de caminho, query e header viram argumentos, e o corpo JSON vira `body`. `$ref`s locais são resolvidos, com ciclos cortados e limite de tamanho; um esquema acima de 100 KB fica com um corpo descrito de forma solta. Operações que só aceitam formulários ou arquivos, ou que precisam de cookies, ficam de fora e aparecem como puladas. Headers de credencial (`Authorization`, o header do conector) não viram argumentos. GET, HEAD e OPTIONS são marcados só leitura; DELETE, destrutivo. Até 500 operações |
| Aprovação | O método e o caminho fazem parte da impressão digital da ferramenta: se o documento muda o caminho de uma operação ligada, ela fica retida até alguém ligá-la de novo |
| Chamada | O hub monta o pedido a partir dos argumentos: valores de caminho escapados (`.` e `..` recusados), arrays repetidos na query, headers sem quebra de linha, argumentos desconhecidos recusados. A URL final é conferida contra o endereço base. Redirecionamentos só na mesma origem. A resposta volta como texto (e como conteúdo estruturado quando é um objeto JSON); HTTP 4xx e 5xx voltam como erro da ferramenta. 60 s e 1 MB |
| Credenciais | Nenhuma, a da organização ou a chave de cada pessoa, num header. OAuth por pessoa fica para os servidores MCP: o hub ainda não lê os `securitySchemes` do documento. Chave na query string não é suportada |

### Implementação: política, aprovação, perfis e busca

| Peça | Detalhe |
|---|---|
| Política | Cada ferramenta fica desligada (bloqueada), ligada, ou ligada pedindo aprovação. Ferramentas novas que dizem ser só leitura são ligadas sem aprovação quando alguém as liga; as outras pedem aprovação. A política é lida de novo a cada chamada |
| Aprovação no cliente | Quando o cliente suporta elicitation, o hub pergunta à pessoa na hora, mostrando a ferramenta e os argumentos. Recusar avisa o agente que a pessoa recusou, e o registro guarda `declined` |
| Aprovação no painel | Sem elicitation, a chamada fica guardada para a pessoa e o agente recebe um link para a tela Conectores. A pessoa vê os argumentos e aprova ou recusa; uma aprovação cobre aqueles argumentos (pelo hash), uma vez, por 30 minutos, e o agente chama de novo. Os pedidos esperam uma hora, a mesma chamada não é pedida duas vezes, e os argumentos guardados são apagados no uso, na recusa ou depois de 24 horas. Só a pessoa vê e decide os próprios pedidos: a chamada usa as concessões e a conta dela. O registro diz se a chamada foi aprovada no cliente ou no painel |
| Perfis | Conjuntos de ferramentas com nome (`conector__ferramenta` ou `conector__*`), cadastrados por `owner` e `admin`. A sessão escolhe um perfil com o header `Fireguild-Profile` (ou `?profile=`; `fireguild setup -profile` escreve o header) e lista só as ferramentas dele. Sem perfil, lista todas as ferramentas concedidas, até 40. Um perfil nunca concede nada |
| Busca | Quando a sessão não lista todas as ferramentas concedidas, ela recebe `tools_search(query)`, que ordena as ferramentas concedidas pelas palavras do nome, do título e da descrição, devolve o esquema de cada uma e as adiciona à lista da sessão (o cliente recebe `tools/list_changed`), e `tools_call(name, arguments)` para clientes que não atualizam a lista |

### Implementação: a ponte local

| Peça | Detalhe |
|---|---|
| Ponte | `fireguild bridge -- <comando>` inicia o servidor MCP local (stdio) e serve as ferramentas dele em `http://<listen>/mcp`. No hub, é um conector MCP comum: o endereço da ponte e, como credencial da organização, o token da ponte. O hub não inicia processos nem recebe o socket do Docker |
| Token | A ponte exige um token de pelo menos 16 caracteres, lido de `FIREGUILD_BRIDGE_TOKEN` (ou da variável dita por `-token-env`), comparado em tempo constante. Sem token, só num endereço de loopback, com `-insecure-no-token` |
| Processo | Um processo atende todas as sessões. Se ele sai, a chamada em andamento volta com erro (não é repetida, porque pode ter rodado) e o próximo pedido o inicia de novo, no máximo cinco vezes por minuto. O stderr dele vai para o log da ponte. `/healthz` diz se ele está de pé |
| Ferramentas | A ponte repassa as ferramentas e as lê de novo quando o servidor avisa que mudaram ou quando ele reinicia. Prompts e recursos não são repassados. No hub valem as regras de sempre: ferramentas novas desligadas, retidas se mudam, política e concessões |
| Ambiente | O servidor recebe o ambiente da ponte sem as variáveis `FIREGUILD_*` (chave mestra, banco) e sem o token. O isolamento é de quem opera: o `docker-compose.yml` tem um perfil `bridge` com container só leitura, sem capabilities, `no-new-privileges` e a pasta montada só para leitura |

## Code Mode

O agente escreve **código** que chama as ferramentas, em vez de pedir uma ferramenta de cada vez. Os dados intermediários ficam no sandbox, e só o resultado volta ao modelo, o que economiza tokens quando há muitas ferramentas ou muitos dados. É o padrão descrito pela Cloudflare (Code Mode) e pela Anthropic (execução de código com MCP).

### Ferramentas

| Ferramenta | O que faz |
|---|---|
| `tools_search` | Devolve as ferramentas relevantes, cada uma com a definição em TypeScript (`typescript`) |
| `code_run` | Recebe código TypeScript ou JavaScript, roda no sandbox e devolve o valor final, os logs e as chamadas feitas |

O Code Mode é **opcional**: as ferramentas comuns do gateway continuam disponíveis. Para uma chamada só, chamar direto é mais rápido e mais fácil de auditar.

### Sandbox: requisitos rígidos

- Roda num **processo separado** do hub, nunca dentro dele. Escolhido: um motor JavaScript em Go (goja) no mesmo binário, iniciado como `fireguild sandbox`. Ver D7 em 10.
- Sem sistema de arquivos, sem rede e sem variáveis de ambiente. O **único** canal é uma chamada interna ao gateway, com o escopo do token da pessoa.
- Limites por execução (configuráveis): 30 s no total, 128 MB de memória, 100 chamadas de ferramenta e 1 MB de saída.
- Ferramentas com a política `approve` **não** ficam disponíveis no Code Mode, porque não há como pedir confirmação no meio do código. O agente precisa chamá-las direto.
- O código que rodou e cada chamada interna vão para a auditoria, ligados à mesma sessão.

### Implementação

| Peça | Detalhe |
|---|---|
| Ligar | Desligado por padrão. `FIREGUILD_CODE_MODE=true` ou `code_mode.enabled: true`; `code_mode.limits` muda os limites (`timeout_ms`, `memory_mb`, `max_calls`, `max_output`) |
| Ferramentas | Com o Code Mode, toda sessão com conectores recebe `code_run` e `tools_search`. A descrição de `code_run` lista até 30 ferramentas; `tools_search` devolve a declaração TypeScript de cada uma (`tracker__create_issue(args: { title: string }): Promise<unknown>;`) |
| Código | O código é o corpo de uma função `async`: `await tools.<conector>__<ferramenta>(args)` devolve o conteúdo estruturado da ferramenta, ou o texto dela interpretado como JSON quando é JSON; um erro da ferramenta vira exceção. O agente recebe `value` (o que o código retorna), `logs` (`console.log`), `calls`, `error`, `duration_ms` e `run_id`. TypeScript é convertido pelo esbuild (só os tipos são retirados) |
| Processo | Cada execução inicia `fireguild sandbox`: ambiente vazio, pasta temporária vazia, e o motor não oferece arquivos, rede, timers, módulos nem `process`. O único canal são linhas JSON no stdin e no stdout com o hub. Até 8 execuções ao mesmo tempo |
| Limites | O hub confere cada chamada (só ferramentas da lista, no máximo `max_calls`) e mata o processo no limite de tempo mais 3 s. No sandbox: o motor é interrompido no limite de tempo, limite de memória do Go com um vigia que encerra o processo, pilha limitada e saída (valor e logs) de até 1 MB |
| Regras | Cada chamada passa pelo gateway como uma chamada direta: concessões, ferramenta ligada, ferramentas retidas e credencial. Ferramentas `approve` nem aparecem no objeto `tools`, e o gateway recusa a chamada se ela vem de uma execução |
| Registro | A tabela `code_runs` guarda o código (até 64 KB), quem rodou, cliente, projeto, estado, erro, número de chamadas e duração; cada linha de `connector_calls` leva o `run_id`. Na tela Conectores, os admins veem "Execuções de código" e as chamadas marcadas "a partir de código" |
