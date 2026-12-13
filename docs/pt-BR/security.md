# Segurança

Como endurecer uma instalação do FireGuild e o que cada papel enxerga. As ameaças e os controles, um a um, estão na [spec 08](spec/08-security-and-privacy.md). Para relatar uma falha, siga o [SECURITY.md](../../SECURITY.md): nunca numa issue pública.

## Lista para produção

**Rede**

- Sirva o hub só por HTTPS, atrás de um proxy (Caddy, nginx, um ingress) que termina o TLS. O `public_url` precisa ser o endereço `https://` que as pessoas usam: ele entra nos tokens do OAuth e nos links.
- Ligue `trust_proxy` só quando há um proxy na frente. Com ele, o endereço do cliente é o último do `X-Forwarded-For`, o que o proxy acrescentou. Sem proxy, ligar `trust_proxy` deixa qualquer um escolher o próprio endereço e fugir do limite de tentativas no login.
- Não exponha a porta do Postgres. O hub é o único cliente.
- O hub se recusa a acessar endereços internos em nome das organizações (conectores, provedores de modelos, embeddings, APIs dos provedores de git): só endereços públicos, mais o que você listar em `egress.allow` ou `FIREGUILD_EGRESS_ALLOW` (endereços, faixas como `10.0.0.0/8` ou nomes de host). Liste só o que as organizações devem usar, como `ollama`; nunca o banco, o proxy ou uma faixa que os contenha. Os endereços de modelos e embeddings do `fireguild.yaml` já são permitidos. O compose permite `ollama` e `files`.
- `/metrics` fica desligado por padrão. Ligado, exige `FIREGUILD_METRICS_TOKEN` com pelo menos 16 caracteres; restrinja também o acesso pela rede, se der.

**Segredos**

- `FIREGUILD_SECRET_KEY` sela as chaves de modelos, os segredos de webhooks e as credenciais de conectores. Ela fica fora do banco e fora dos backups: guarde-a num cofre e passe-a ao hub como variável (no Kubernetes, um Secret; nunca no `values.yaml` nem no Git).
- Troque a chave com `fireguild secrets rekey` quando alguém que a conhecia sair ([operação](operations.md#trocar-a-fireguild_secret_key)).
- Chaves de API e tokens entram por variável de ambiente, nunca por flag da CLI (que aparece no histórico do shell e na lista de processos). Um segredo cadastrado nunca é mostrado de novo, nem no painel, nem na CLI, nem na auditoria.

**Banco**

- O hub deve rodar com um papel do Postgres **sem** `BYPASSRLS` e que não seja superusuário. Cada tabela com `org` tem uma política de RLS `FORCE` (D16): uma consulta que esqueça o filtro de organização não enxerga as outras, nem para o dono das tabelas. Um superusuário passa por cima do RLS, e aí sobra só o filtro da aplicação (por isso o hub troca para `fireguild_app` quando conecta como um).
- Use `sslmode=require` (ou `verify-full`) quando o banco está em outra máquina.

**Contêiner**

- A imagem roda sem root. O chart do Helm já liga o sistema de arquivos só de leitura, tira todas as capacidades, bloqueia escalada de privilégios e não monta o token da API do Kubernetes. Com `docker compose`, o [self-host](self-host.md) mostra o equivalente.
- Confira a assinatura da imagem e das releases antes de instalar ([operação](operations.md#conferir-o-que-você-instala)).

**Funções que ampliam o que um agente faz**

- **Code Mode** fica desligado por padrão. Ligado, o código roda num processo separado, sem arquivos, rede nem variáveis de ambiente, e só alcança as ferramentas já concedidas a quem chamou. Ligue só se os times precisam.
- **Conectores:** ferramentas novas chegam desligadas, e as que podem escrever começam pedindo aprovação a cada chamada. Libere uma a uma.
- **Modelos externos:** o texto passa pela redação antes de cada chamada. Organizações que não podem mandar dados para fora marcam "só local" (Ollama ou um servidor marcado como local).

**Contas**

- O login espera depois de 5 falhas seguidas por conta e 20 por endereço, dobrando até 1 hora. Falhas e bloqueios vão para a auditoria, sem a senha.
- Tokens têm escopo e podem ser presos a um projeto. Dê às integrações uma conta de serviço com o mínimo, não o token de uma pessoa.
- Quando alguém sai, desative a conta (`fireguild users disable -user <id>`, ou na página da instância): os tokens param na hora. Para apagar os dados da pessoa sob pedido (LGPD e GDPR), use `fireguild users erase`.

**Rotina**

- Backup diário fora da máquina e restauração testada ([operação](operations.md#backup-e-restauração)).
- Leia a seção `Security` do [CHANGELOG](../../CHANGELOG.md) a cada versão e atualize.
- Olhe a auditoria de vez em quando: mudanças de papel, conectores, credenciais e políticas.

## O que cada papel vê

O acesso é a soma do papel na organização, nos times e nos projetos. Toda regra vale igual no painel, na CLI e nas ferramentas MCP. O modelo completo está na [spec 11](spec/11-projects-and-permissions.md).

### Na instância

| Papel | Vê e faz |
|---|---|
| `superadmin` | Cria e arquiva organizações, define os donos delas, cria contas, configura a instância. Vê a auditoria da instância. Não vê o conteúdo das organizações só por ser `superadmin`: para isso, precisa se tornar membro |

### Na organização

| Papel | Vê e faz |
|---|---|
| `owner` | Tudo na organização: políticas, a credencial da organização nos conectores, promover outros donos, excluir a organização |
| `admin` | Membros (menos donos), times, projetos, conectores, contas de serviço, tokens dos outros, aprovar qualquer skill, a auditoria e todas as sessões, inteiras |
| `member` | Os projetos internos e os concedidos a ele. Lê e propõe skills, usa os conectores liberados para ele |
| `guest` | Só os projetos concedidos a ele. Para terceiros e clientes |

### Nos times e projetos

| Onde | Papel | Vê e faz |
|---|---|---|
| Time | `maintainer` | Gerencia os membros do time e aprova as skills do time |
| Time | `member` | Lê e propõe skills do time |
| Projeto | `maintainer` | Edita o projeto (repositórios, visibilidade das sessões), concede acesso e aprova as skills do projeto |
| Projeto | `contributor` | Lê e propõe skills do projeto |
| Projeto | `reader` | Só lê |

### Memória

Cada item tem uma visibilidade:

| Visibilidade | Quem vê |
|---|---|
| `private` | Só o dono. Notas de trabalho e resumos de sessão nascem assim. A consolidação e a curadoria nunca levam um item privado para o time |
| `team` | Os membros do time |
| `org` | Quem vê o projeto do item, ou toda a organização quando o item não tem projeto |

Um `guest` só vê itens dos projetos concedidos a ele. Um token preso a um projeto vê esse projeto e os itens sem projeto. O filtro entra antes da busca, inclusive na deduplicação.

### Sessões

A visibilidade é escolhida pela organização, e cada projeto pode escolher outra (D14):

| Visibilidade | Quem vê o projeto enxerga |
|---|---|
| `full` (padrão) | A linha do tempo inteira, com prompts e respostas, já sem segredos |
| `summary` | Cards, PRs, arquivos, duração e contagens, sem prompts nem comandos |
| `private` | Nada |

Cada pessoa vê todas as próprias sessões, e os admins da organização também, para auditoria. Sessão sem projeto, só a pessoa e os admins. A aba "Mine, as others see them" mostra a cada um o que os outros enxergam sobre ele. A tela Pessoa mostra o trabalho da semana, sem ranking.

### Auditoria

Só `owner` e `admin` veem a auditoria da organização. Ela registra login, mudanças de papel e de política, conectores e credenciais, chamadas do gateway, Code Mode, publicação de skills e curadoria. Nunca guarda segredos nem senhas. Quem é auditado não a altera.

### Métricas

`/metrics` não mostra nada sobre pessoas: contagens, durações e filas, separadas no máximo por organização (D18). Mesmo assim, o nome de cada organização aparece nas métricas, então trate o token como acesso de operação.
