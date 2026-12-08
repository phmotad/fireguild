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

- Toda linha de dado de organização carrega a coluna `org`. O isolamento é checado na aplicação **e** aplicado por Row-Level Security no Postgres (D16):
  - cada tabela com `org` tem a política `org_isolation`, com `FORCE ROW LEVEL SECURITY`. Uma linha só aparece, e só pode ser gravada, quando o `org` dela é o da configuração `fireguild.org` da conexão; o valor `*` vale para todas as organizações;
  - o código diz a organização pelo `context` (pacote `tenant`). A conexão repassa esse valor ao Postgres antes de cada comando, e só quando ele muda. Uma transação desfeita desfaz também o valor;
  - sem organização no `context`, nenhuma linha dessas tabelas aparece (falha fechada);
  - os caminhos que cruzam organizações usam `tenant.All` com um motivo de uma lista fechada: `auth` (achar um token, código ou estado de login pelo segredo), `instance` (superadmin), `person` (as organizações de uma pessoa), `worker` (trabalhos de fundo), `admin` (linha de comando e testes);
  - quando o hub conecta como superusuário, como no compose, ele cria o papel `fireguild_app` (sem `BYPASSRLS`, sem login), concede a ele as tabelas e faz `SET ROLE` em cada conexão. As migrações e os índices criados sob demanda rodam numa conexão separada, com o papel dono;
  - conectado como dono comum (Postgres gerenciado), a política forçada já vale; um papel com `BYPASSRLS` que não é superusuário é recusado na partida.
- Projetos ficam dentro da organização. A memória e as skills podem ter escopo de projeto.
- Um usuário pode pertencer a várias organizações, e o token é emitido para uma de cada vez.

## Gateway de conectores

Um único endpoint MCP que agrega as ferramentas da organização.

| Tipo de conector | Como funciona |
|---|---|
| MCP remoto | O hub faz proxy para outro servidor MCP (por exemplo, Azure DevOps, Linear ou Sentry) |
| MCP local (stdio) | O servidor roda ao lado do hub, pelo `fireguild bridge -- <comando>`, que o expõe por HTTP; o hub o trata como um MCP remoto. O hub não recebe o socket do Docker, que daria a ele o controle da máquina, e quem opera decide o isolamento do container (usuário sem privilégios, sem rede, gVisor) |
| API HTTP | Descrita por OpenAPI. O hub gera as ferramentas a partir das operações escolhidas |

### Regras

- **Namespace:** as ferramentas aparecem como `<conector>__<ferramenta>`, por exemplo `azuredevops__wit_create_work_item`.
- **Credenciais:**
  - Por padrão, **em nome do usuário**: cada pessoa conecta a própria conta no sistema externo uma vez, e o hub guarda o token criptografado.
  - Credencial compartilhada só se o `org_owner` marcar explicitamente, e ela aparece na auditoria como "credencial da organização".
- **Perfis de ferramentas:** conjuntos nomeados (`dev`, `produto`, `suporte`) para não expor centenas de ferramentas de uma vez. O cliente recebe só o perfil dele, e o resto fica acessível pela busca de ferramentas.
- **Busca de ferramentas:** `tools_search(query)` retorna as ferramentas relevantes com esquema, para carregar sob demanda.
- **Política por ferramenta:** `permitida`, `requer_aprovacao` ou `bloqueada`. Na aprovação, o hub pergunta à pessoa por elicitation quando o cliente suporta; quando não, devolve um pedido que ela aprova no painel, e o agente chama de novo. Ferramentas que escrevem em sistemas externos começam como `requer_aprovacao`.
- **Auditoria:** toda chamada registra quem fez, por qual cliente, qual ferramenta, o hash dos argumentos, o status, a duração e o custo estimado. A auditoria não pode ser desligada por quem é auditado.

### Como a v0.4 implementa (fatia 1)

| Peça | Detalhe |
|---|---|
| Cadastro | `owner` e `admin` cadastram um MCP remoto (Streamable HTTP) na tela Conectores ou com `fireguild connectors add`. O nome do conector prefixa as ferramentas: `tracker__create_issue` |
| Credencial | Nenhuma, ou uma credencial da organização num header (`Authorization` por padrão; um token sem esquema vira `Bearer`). Só um `owner` define a credencial da organização, muda o endereço ou o header de um conector que tem uma, ou o remove: um admin poderia mandar a credencial do time para outro servidor. A credencial é selada com `FIREGUILD_SECRET_KEY` e nunca volta: o painel mostra só o final dela. Os redirecionamentos ficam na mesma origem, então ela não segue para outro host |
| Ferramentas | O hub lê as ferramentas do servidor ao cadastrar e quando alguém pede. As novas chegam desligadas, e só as ligadas são oferecidas. Se o servidor muda a descrição, o esquema ou as anotações de uma ferramenta ligada, ela fica retida até alguém ligar de novo, porque uma descrição nova pode trazer instruções para o agente. As que somem do servidor ficam marcadas |
| Concessões | Por projeto (nas sessões daquele projeto), time ou pessoa. Exigem o escopo `connectors:use` no token, que entra no padrão dos tokens novos e no consentimento do OAuth. As ferramentas entram na lista da sessão quando ela começa, e concessão, aprovação e estado do conector são conferidos de novo a cada chamada |
| Chamada | O hub mantém uma sessão MCP por conector e abre outra só quando o servidor perdeu a anterior (a chamada não chegou a ele). Limite de 60 s por chamada e 1 MB por resposta. O erro de uma ferramenta volta para o agente como resultado |
| Registro | Cada chamada vai para `connector_calls`: quem, token, cliente, projeto, conector, ferramenta, credencial usada, hash SHA-256 dos argumentos (os argumentos não são guardados), status (`ok`, `tool_error`, `failed`, `denied`), duração e hora. Remover um conector não apaga o registro. As mudanças de cadastro vão para a auditoria da org |

### Como a v0.4 implementa (fatia 2)

| Peça | Detalhe |
|---|---|
| Modos | Além de nenhuma credencial e da credencial da organização, um conector pode pedir a conta de cada pessoa: **OAuth** ("cada pessoa entra") ou **chave pessoal** num header. Nesses modos o agente nunca usa a conta de outra pessoa: sem conta ligada, a chamada volta como erro com o link da tela Conectores, e o registro marca `no_account` |
| Descoberta | O hub chama o servidor sem credencial, lê `resource_metadata` e `scope` do `WWW-Authenticate` (ou tenta `/.well-known/oauth-protected-resource`), busca os metadados do servidor de autorização e confere o `issuer`. Exige PKCE S256. Os endereços precisam ser https, ou http no próprio host do conector ou em loopback |
| Cliente | Em ordem: o `client_id` informado à mão (com segredo opcional, selado), o documento de metadados do cliente em `/oauth/connector-client` (só com `public_url` https e se o servidor aceitar) ou registro dinâmico, feito uma vez por conector. O endereço de retorno é `public_url` + `/panel/connectors/callback` |
| Fluxo | "Conectar minha conta" gera `state` e verificador PKCE, guardados por 10 minutos, presos à pessoa e de uso único, e manda o parâmetro `resource`. No retorno o hub confere o dono do `state` e o `iss`, troca o código e sela o token por pessoa e conector |
| Renovação | O hub renova o token um minuto antes de vencer, com a linha travada para que chamadas simultâneas renovem uma vez só. Se o servidor recusar a conta, ela fica marcada com o erro e a pessoa reconecta. Desconectar revoga o token quando o servidor oferece revogação. Mudar o endereço ou o cliente apaga as contas |
| Sessões | Uma sessão MCP por pessoa e conector, fechada após 15 minutos parada. O admin sincroniza as ferramentas com a própria conta. A página do conector lista quem conectou e quando, sem mostrar tokens |

### Como a v0.4 implementa (fatia 3)

| Peça | Detalhe |
|---|---|
| Cadastro | Um conector do tipo `openapi` aponta para um documento OpenAPI 3 (JSON ou YAML, até 5 MB) por endereço, ou recebe o documento colado no painel ou com `-spec`. Swagger 2.0 é recusado com a dica de converter. O documento é lido ao salvar, para recusar um quebrado na hora |
| Endereço das chamadas | O endereço base vem do campo informado ou do primeiro `servers` do documento (com as variáveis no padrão), e fica gravado. Ler o documento de novo nunca o muda: o documento não decide para onde vai a credencial. Mudar o endereço base segue a regra do endereço MCP (só o `owner` quando há credencial da organização, e com a credencial informada de novo; as contas das pessoas são apagadas) |
| Ferramentas | Cada operação vira uma ferramenta, pelo `operationId` ou por `método_caminho`. Os parâmetros de caminho, query e header viram argumentos, e o corpo JSON vira `body`. As `$ref` locais são resolvidas, com ciclos cortados e limite de tamanho; um esquema acima de 100 KB fica com o corpo descrito de forma solta. Operações que só aceitam formulário ou arquivo, ou que exigem cookie, ficam de fora e aparecem como puladas. Headers de credencial (`Authorization`, o header do conector) não viram argumento. GET, HEAD e OPTIONS são marcadas como só leitura; DELETE como destrutiva. Até 500 operações |
| Aprovação | O método e o caminho entram na impressão digital da ferramenta: se o documento muda o caminho de uma operação ligada, ela fica retida até alguém ligar de novo |
| Chamada | O hub monta a requisição a partir dos argumentos: valores de caminho escapados (`.` e `..` recusados), arrays repetidos na query, headers sem quebra de linha, argumentos desconhecidos recusados. A URL final é conferida contra o endereço base. Redirecionamentos só na mesma origem. A resposta volta como texto (e como conteúdo estruturado quando é um objeto JSON); HTTP 4xx e 5xx voltam como erro da ferramenta. Limite de 60 s e 1 MB |
| Credenciais | Nenhuma, a da organização ou a chave de cada pessoa, num header. OAuth de cada pessoa fica para os servidores MCP: o hub ainda não lê os `securitySchemes` do documento. Chave por query string não é suportada |

### Como a v0.4 implementa (fatia 4)

| Peça | Detalhe |
|---|---|
| Política | Cada ferramenta fica desligada (bloqueada), ligada ou ligada pedindo aprovação. Ferramentas novas que se dizem só leitura entram como ligadas sem aprovação quando alguém as liga; as demais entram pedindo aprovação. Ferramentas ligadas antes desta versão continuam sem aprovação. A política é lida de novo a cada chamada |
| Aprovação no cliente | Quando o cliente suporta elicitation, o hub pergunta à pessoa na hora, mostrando a ferramenta e os argumentos. Recusar devolve ao agente que a pessoa recusou, e o registro guarda `declined` |
| Aprovação no painel | Sem elicitation, a chamada fica guardada para a pessoa e o agente recebe o link da tela Conectores. Ela vê os argumentos e aprova ou recusa; a aprovação vale para aqueles argumentos (pelo hash), uma vez, por 30 minutos, e o agente chama de novo. Pedidos esperam uma hora, a mesma chamada não é pedida duas vezes, e os argumentos guardados são apagados ao usar, recusar ou em 24 horas. Só a própria pessoa vê e decide os pedidos dela: a chamada usa as concessões e a conta dela. O registro diz se a chamada foi aprovada no cliente ou no painel |
| Perfis | Conjuntos nomeados de ferramentas (`conector__ferramenta` ou `conector__*`), cadastrados por `owner` e `admin`. A sessão escolhe o perfil com o header `Fireguild-Profile` (ou `?profile=`; `fireguild setup -profile` escreve o header) e lista só as ferramentas dele. Sem perfil, lista todas as concedidas até 40. Um perfil nunca concede nada |
| Busca | Quando a sessão não lista todas as ferramentas concedidas, ganha `tools_search(query)`, que ordena as ferramentas concedidas por palavras no nome, no título e na descrição, devolve o esquema de cada uma e as acrescenta à lista da sessão (o cliente recebe `tools/list_changed`), e `tools_call(name, arguments)` para clientes que não atualizam a lista |

### Como a v0.4 implementa (fatia 5)

| Peça | Detalhe |
|---|---|
| Ponte | `fireguild bridge -- <comando>` inicia o servidor MCP local (stdio) e serve as ferramentas dele em `http://<listen>/mcp`. No hub, ele é um conector MCP comum: o endereço da ponte e, como credencial da organização, o token da ponte. O hub não inicia processos nem recebe o socket do Docker |
| Token | A ponte exige um token de pelo menos 16 caracteres, lido de `FIREGUILD_BRIDGE_TOKEN` (ou da variável de `-token-env`), comparado em tempo constante. Sem token só em endereço de loopback, com `-insecure-no-token` |
| Processo | Um processo serve todas as sessões. Se ele sai, a chamada em andamento volta como erro (sem repetir, porque pode ter rodado) e o próximo pedido o inicia de novo, no máximo cinco vezes por minuto. A saída de erro dele vai para o log da ponte. `/healthz` diz se ele está de pé |
| Ferramentas | A ponte repassa as ferramentas e as relê quando o servidor avisa que mudaram ou quando ele reinicia. Prompts e recursos não passam. No hub valem as regras de sempre: ferramentas novas desligadas, retenção se mudarem, política e concessões |
| Ambiente | O servidor recebe o ambiente da ponte sem as variáveis `FIREGUILD_*` (chave mestra, banco) e sem o token. O isolamento é de quem opera: o `docker-compose.yml` traz o perfil `bridge` com um container só leitura, sem capabilities, com `no-new-privileges` e a pasta montada só para leitura |

## Code Mode

O agente escreve **código** que chama as ferramentas, em vez de pedir uma ferramenta por vez. Os dados intermediários ficam no sandbox, e só o resultado volta para o modelo, o que economiza tokens quando há muitas ferramentas ou muitos dados. É o padrão descrito pela Cloudflare (Code Mode) e pela Anthropic (code execution with MCP).

### Ferramentas expostas

| Ferramenta | O que faz |
|---|---|
| `tools_search` | Retorna as ferramentas relevantes, cada uma com a definição TypeScript (`typescript`) |
| `code_run` | Recebe código TypeScript ou JavaScript, executa no sandbox e devolve o valor final, os logs e as chamadas feitas |

Code Mode é **opcional**: as ferramentas normais do gateway continuam disponíveis. Para uma chamada simples, a chamada direta é mais rápida e mais fácil de auditar.

### Sandbox: requisitos obrigatórios

- Roda num **processo separado** do hub, nunca dentro dele. Escolhido: um motor JavaScript em Go (goja) no próprio binário, iniciado como `fireguild sandbox`. Ver D7 em 10.
- Sem sistema de arquivos, sem rede e sem variáveis de ambiente. O **único** canal é uma chamada interna ao gateway, com o escopo do token do usuário.
- Limites por execução (configuráveis): 30 s de tempo total, 128 MB de memória, 100 chamadas de ferramenta e 1 MB de saída.
- Ferramentas com política `requer_aprovacao` **não** ficam disponíveis no Code Mode, porque não há como pedir confirmação no meio do código. O agente precisa chamá-las direto.
- O código executado e cada chamada interna vão para a auditoria, ligados à mesma sessão.

### Como a v0.4 implementa (fatia 6)

| Peça | Detalhe |
|---|---|
| Ligar | Desligado por padrão. `FIREGUILD_CODE_MODE=true` ou `code_mode.enabled: true`; `code_mode.limits` muda os limites (`timeout_ms`, `memory_mb`, `max_calls`, `max_output`) |
| Ferramentas | Com Code Mode, toda sessão com conectores recebe `code_run` e `tools_search`. A descrição de `code_run` lista até 30 ferramentas; `tools_search` devolve a declaração TypeScript de cada uma (`tracker__create_issue(args: { title: string }): Promise<unknown>;`) |
| Código | O código é o corpo de uma função `async`: `await tools.<conector>__<ferramenta>(args)` devolve o conteúdo estruturado da ferramenta, ou o texto lido como JSON quando é JSON; um erro da ferramenta vira exceção. O agente recebe `value` (o que o código retorna), `logs` (`console.log`), `calls`, `error`, `duration_ms` e `run_id`. O TypeScript é convertido por esbuild (só remove os tipos) |
| Processo | Cada execução inicia `fireguild sandbox`: ambiente vazio, pasta temporária vazia, e o motor não oferece arquivos, rede, timers, módulos nem `process`. O único canal são linhas JSON no stdin e stdout com o hub. Até 8 execuções ao mesmo tempo |
| Limites | O hub confere cada chamada (só ferramentas da lista, no máximo `max_calls`) e mata o processo no tempo limite mais 3 s. No sandbox: interrupção do motor no tempo limite, limite de memória do Go com um vigia que encerra o processo, pilha limitada e saída (valor e logs) de até 1 MB |
| Regras | Cada chamada passa pelo gateway como uma chamada direta: concessões, ferramenta ligada, retenção e credencial. Ferramentas `approve` nem aparecem no objeto `tools`, e o gateway recusa a chamada se vier de uma execução |
| Registro | A tabela `code_runs` guarda o código (até 64 KB), quem rodou, cliente, projeto, estado, erro, número de chamadas e duração; cada chamada de `connector_calls` leva o `run_id`. Na tela Conectores, admins veem "Code runs" e as chamadas marcadas "from code" |
