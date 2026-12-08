package main

// usagePT is the help in Brazilian Portuguese. Commands and flags are the
// same as in usage; TestPortugueseHelp keeps the two in step.
const usagePT = `FireGuild: um endpoint MCP para as skills do seu time.

Servidor
  fireguild serve
  fireguild init      -user <id> [-name n] [-email e]          primeiro superadmin
  fireguild version

Máquina do desenvolvedor
  fireguild setup -server https://guild.example.com [-clients claude-code,cursor,codex]
                  [-dir .] [-project p] [-profile dev] [-token-env FIREGUILD_TOKEN] [-dry-run]
      Adiciona o FireGuild aos seus agentes. Sem -token-env o agente entra
      pelo navegador (OAuth) no primeiro uso. Tokens nunca são gravados em arquivos.

Servidores MCP locais (ao lado do hub, normalmente no próprio container)
  fireguild bridge [-listen 127.0.0.1:8790] [-token-env FIREGUILD_BRIDGE_TOKEN] [-dir d]
                   -- <comando> [args...]
      Roda um servidor MCP stdio e serve as ferramentas dele em http://<listen>/mcp.
      Registre esse endereço como conector MCP com o token como credencial da
      organização. O servidor recebe o ambiente do bridge sem as variáveis
      FIREGUILD_*; ele reinicia na próxima chamada quando sai.
      -insecure-no-token aceita pedidos sem o token, só em loopback.

Contas (instância)
  fireguild users add      -user <id> [-name n] [-email e] [-superadmin]
  fireguild users invite   -user <id> [-ttl 7d]                 link para definir a senha
  fireguild users list
  fireguild users disable  -user <id>                          revoga todos os tokens
  fireguild users enable   -user <id>
  fireguild users superadmin -user <id> [-off]
  fireguild users erase    -user <id> -confirm <id>
      A pedido da pessoa (LGPD, GDPR), de vez: a conta, os tokens, as
      sessões brutas, as notas de trabalho, os resumos de sessão, a memória
      privada, as credenciais e as skills pessoais somem; o trabalho do time
      fica sob um pseudônimo aleatório. Registrado na auditoria.
  fireguild secrets rekey
      Com o hub parado, sela de novo todo segredo guardado com uma nova
      FIREGUILD_SECRET_KEY, abrindo-o com FIREGUILD_SECRET_KEY_PREVIOUS.

Organizações
  fireguild orgs add       -org <slug> -owner <user> [-name n] [-auto-publish=false]
  fireguild orgs list
  fireguild orgs set       -org <slug> -auto-publish=<bool>
  fireguild members set    -org o -user u -role owner|admin|member|guest
  fireguild members remove -org o -user u
  fireguild members list   -org o
  fireguild service-accounts add -org o -user <id> [-name n] [-role member]

Times
  fireguild teams add      -org o -team t [-name n]
  fireguild teams list     -org o
  fireguild teams member   -org o -team t -user u [-role member|maintainer]
  fireguild teams unmember -org o -team t -user u

Projetos
  fireguild projects add    -org o -project p [-name n] [-description d]
                            [-visibility internal|private] [-default-role reader|contributor|maintainer]
                            [-repo url]...
  fireguild projects list   -org o
  fireguild projects show   -org o -project p
  fireguild projects set    -org o -project p -visibility v -default-role r
  fireguild projects repo   -org o -project p -add url | -remove url
  fireguild projects grant  -org o -project p -subject user:<id>|team:<slug> -role r
  fireguild projects revoke -org o -project p -subject user:<id>|team:<slug>

Tokens
  fireguild tokens new    -org o -user u [-name n] [-scopes skills:read,skills:propose]
                          [-project p] [-ttl 90d]
  fireguild tokens list   -org o [-user u]
  fireguild tokens revoke -id <id do token>

Propostas de skills
  fireguild proposals list    -org o [-status pending|published|rejected]
  fireguild proposals approve -org o -id <id> [-note texto]
  fireguild proposals reject  -org o -id <id> [-note texto]
  fireguild proposals sync    -org o                 puxa a main e resolve os pull requests agora

Remoto das skills (GitHub, GitLab, Azure Repos; definido em remotes: na configuração)
  fireguild remote attach -org o [-adopt]
      Liga o repositório de skills da org ao remoto. -adopt fica com a main
      do remoto quando os históricos divergiram, guardando a local numa branch.

Conjunto de referência da memória (hit@5 e MRR da busca)
  fireguild eval add    -org o -user u -query "pergunta" -expect mem_a,mem_b [-project p]
  fireguild eval import -org o -in cases.yaml [-user u]   cases: [{query, expect, user, project}]
  fireguild eval list   -org o
  fireguild eval remove -org o -id <caso>
  fireguild eval run    -org o [-weights text=1,vector=1,graph=0.5,k=60] [-strict]
      Busca cada pergunta como a pessoa que a fez e compara com a última
      rodada. -strict falha quando hit@5 ou MRR pioraram. Feedback de útil
      dado com uma pergunta adiciona casos sozinho.

Modelos de linguagem (por organização; donos e admins também usam o painel)
  fireguild llm presets                       openai, anthropic, gemini, openrouter, ollama, custom
  fireguild llm add      -org o -name n -preset p [-base-url u] [-key-env VAR] [-local]
      A chave é lida de $VAR (nunca de uma flag) e selada com
      FIREGUILD_SECRET_KEY antes de ser guardada.
  fireguild llm providers -org o
  fireguild llm test     -org o -name n         lista os modelos do provedor
  fireguild llm remove   -org o -name n
  fireguild llm route    -org o -task summarize|extract|contradictions
                         -models provedor:modelo[@entrada/saída],...   primeira escolha primeiro; none limpa
  fireguild llm routes   -org o
  fireguild llm settings -org o [-budget 50] [-local-only=true] [-embed provedor:modelo|default] [-dimensions n]
  fireguild llm usage    -org o                 chamadas, tokens e custo deste mês

Conectores (outros servidores MCP e APIs HTTP cujas ferramentas o hub oferece; donos e admins também usam o painel)
  fireguild connectors add     -org o -name n -url https://mcp.example.com/mcp [-title t]
                               [-kind mcp|openapi] [-spec openapi.yaml] [-base-url https://api.example.com/v1]
                               [-auth none|org|user|user_key] [-key-env VAR] [-header Authorization]
                               [-client-id id [-client-secret-env VAR]]
      org: uma credencial da organização, lida de $VAR (nunca de uma flag),
        selada com FIREGUILD_SECRET_KEY e enviada no header (um token sem
        esquema em Authorization vira "Bearer <token>"). O padrão com -key-env.
      user: cada pessoa entra no servidor com OAuth no painel (Conectores).
        -client-id registra o FireGuild à mão onde o servidor não registra
        clientes sozinho (URL de retorno: <public_url>/panel/connectors/callback).
      user_key: cada pessoa dá a própria chave no painel, enviada em -header.
      openapi: uma API HTTP; -url é o documento OpenAPI 3 dela (ou -spec, um
        arquivo local, enviado). Cada operação vira uma ferramenta. As chamadas
        vão para -base-url, por padrão o primeiro servidor do documento, e nunca
        para um que o documento cite depois. Credenciais: none, org ou user_key.
      Ao adicionar, o hub lê as ferramentas, menos em servidores MCP em que cada pessoa traz a credencial.
  fireguild connectors list    -org o
  fireguild connectors sync    -org o -name n [-user u]   lê as ferramentas de novo (como u, que conectou, para user e user_key)
  fireguild connectors accounts -org o -name n            quem conectou a própria conta
  fireguild connectors tools   -org o -name n
  fireguild connectors enable  -org o -name n -tools a,b|all|none
      Só as ferramentas ligadas são oferecidas. Ferramentas novas chegam
      desligadas, e uma ferramenta cuja descrição ou schema mudou fica retida
      até ser ligada de novo.
  fireguild connectors policy  -org o -name n -tools a,b -policy allow|approve|off
      approve: cada chamada espera o OK da pessoa, perguntado no cliente dela
      quando ele sabe, senão no painel (Conectores). Ferramentas que podem
      escrever começam como approve.
  fireguild connectors profiles -org o
  fireguild connectors profile -org o -profile dev -tools tracker__*,docs__search|none
      As ferramentas que uma sessão com o header Fireguild-Profile (fireguild
      setup -profile) lista de saída; as outras são achadas com tools_search.
      none o remove.
  fireguild connectors grant   -org o -name n -subject project:p|team:t|user:u
  fireguild connectors revoke  -org o -name n -subject project:p|team:t|user:u
  fireguild connectors grants  -org o -name n
  fireguild connectors off|on  -org o -name n
  fireguild connectors remove  -org o -name n
  fireguild connectors calls   -org o [-name n] [-limit 50]   quem chamou o quê, quando, com que resultado

Consolidação diária (um modelo propõe conhecimento a partir das notas, sessões e PRs de cada dia)
  fireguild consolidate run  -org o [-day AAAA-MM-DD] [-force]   ontem por padrão; -force roda um dia de novo
  fireguild consolidate runs -org o

Curadoria semanal (código velho, conhecimento sem uso, regras a promover, mesclas e contradições)
  fireguild curate run       -org o [-force]   a rodada desta semana; -force roda de novo
  fireguild curate runs      -org o
  fireguild curate proposals -org o            propostas abertas (decida no painel: Memória → Curadoria)

Webhooks de git (pull requests mergeados viram memória pr_summary)
  fireguild webhooks enable     -org o -provider github|gitlab|azure   mostra o endereço e um segredo novo
  fireguild webhooks token      -org o -provider p [-key-env VAR]      token de API para listar os arquivos alterados; sem VAR remove
  fireguild webhooks list       -org o
  fireguild webhooks deliveries -org o                                 últimos merges recebidos
  fireguild webhooks retry      -org o -id n                           uma entrega que falhou ou foi ignorada
  fireguild webhooks disable    -org o -provider p

Cards (de cada projeto; ids como APP-12). Os comandos agem como -user, com os papéis dele nos projetos.
  fireguild cards list    -org o -user u [-project p] [-column c] [-assignee me|none|u] [-labels l] [-text t] [-open]
  fireguild cards show    -org o -user u -card APP-12
  fireguild cards add     -org o -user u -project p -title t [-body b] [-column c] [-assignee me|u] [-labels a,b]
  fireguild cards update  -org o -user u -card APP-12 [-title t] [-body b] [-column c] [-assignee u|""] [-labels a,b] [-archive]
  fireguild cards columns -org o -user u -project p [-columns "Backlog,To do,Doing,Done*"] [-key APP]
      * marca uma coluna em que o trabalho está feito. Uma coluna mantém os
      cards enquanto o nome continua; uma que sai precisa estar vazia. A chave
      só muda enquanto o projeto não tem cards.

Exportação (tudo o que uma organização tem, para sair ou para guardar)
  fireguild export -org o [-out arquivo.tar.gz]
      Tabelas em JSON lines, memória em markdown, os eventos de auditoria, o
      repositório de skills como git bundle e as propostas. Nunca credenciais,
      tokens ou memória privada de uma pessoa.

Atualização
  fireguild migrate -check                  o que esta versão mudaria no banco
  fireguild migrate [-skip-backup]          faz backup, confere que ele restaura, depois migra
      fireguild serve faz o mesmo quando inicia (também -skip-backup). Um
      servidor por banco: um segundo no mesmo banco se recusa a iniciar.

Backup
  fireguild backup  [-out arquivo.tar.gz]      banco, repositórios de skills, propostas, auditoria
  fireguild restore -in arquivo.tar.gz [-force]  em data_dir e num database_url vazio (servidor parado)

Todo comando aceita -config (padrão fireguild.yaml ou $FIREGUILD_CONFIG).
Escopos: skills:read, skills:propose, skills:review, memory:read, memory:write, connectors:use, cards:read, cards:write, admin.
Idioma: FIREGUILD_LANG=pt-BR ou en (senão o do sistema, como LANG=pt_BR.UTF-8).
`
