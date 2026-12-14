# 11: Projetos, papéis e permissões

Quem cadastra o quê, quem vê o quê e quem aprova o quê.

## Estrutura

```
Instância (o servidor)
└── Organização
    ├── Membros (pessoas e contas de serviço), cada um com um papel na org
    ├── Times (grupos de membros, com maintainers)
    ├── Projetos (repositórios, visibilidade, concessões a pessoas e times)
    ├── Skills em camadas: org → time → projeto → pessoa
    ├── Conectores (servidores MCP e APIs cadastrados, com concessões)
    └── Políticas e auditoria
```

- Uma **conta** pertence à instância: uma pessoa tem uma conta e pode estar em várias organizações.
- Um **projeto** é a unidade de trabalho: um produto, um cliente, um repositório ou um conjunto deles. Skills, memória, cards, conectores e sessões podem ter escopo de projeto.
- Um projeto lista os seus **repositórios** (URLs git). `fireguild setup` e os hooks usam o `git remote` da pasta para achar o projeto sozinhos.

## Papéis

### Na instância

| Papel | Pode |
|---|---|
| `superadmin` | Criar e arquivar organizações, definir os donos delas, criar contas, ver a auditoria da instância |

O superadmin **não lê o conteúdo de uma organização** (skills, memória, sessões) só por ser superadmin. Para isso ele entra como membro, e isso fica registrado na auditoria da organização. Num servidor de um time só, a mesma pessoa costuma ser superadmin e owner da org, e isso não muda nada no dia a dia.

O primeiro superadmin é criado por `fireguild init`, na linha de comando do servidor.

### Na organização

| Papel | Pode |
|---|---|
| `owner` | Tudo na organização, inclusive políticas, a credencial da organização nos conectores, apagar a org e promover outros owners |
| `admin` | Membros (menos owners), times, projetos, conectores, contas de serviço, aprovar qualquer skill, a auditoria, todas as sessões |
| `member` | Ver os projetos internos e os concedidos, ler e propor skills, usar os conectores concedidos a ele |
| `guest` | Só os projetos concedidos a ele. Para terceiros e clientes |

### Num time

| Papel | Pode |
|---|---|
| `maintainer` | Cuidar dos membros do time, aprovar as skills do time, curar a memória do time |
| `member` | Ler e propor as skills do time |

### Num projeto

| Papel | Pode |
|---|---|
| `maintainer` | Editar o projeto (repositórios, visibilidade das sessões, board), conceder acesso, aprovar as skills do projeto, curar a memória dele |
| `contributor` | Ler e propor as skills do projeto, criar e mover cards |
| `reader` | Só ler |

**Como o papel no projeto é calculado:** o maior entre (a) `maintainer` para `owner` e `admin` da org, (b) o papel padrão do projeto para membros, se ele é `internal`, (c) concessões diretas à pessoa e (d) concessões aos times dela. Um projeto `private` só existe para quem tem concessão. Um `guest` nunca recebe o papel padrão.

## Matriz de permissões

| Ação | Quem |
|---|---|
| Criar uma organização | `superadmin` |
| Membros e papéis | `owner`; `admin` menos para owners |
| Times | `owner`, `admin`; membros do time: o `maintainer` do time |
| Criar um projeto | `owner`, `admin` |
| Editar um projeto e conceder acesso | `owner`, `admin`, o `maintainer` do projeto |
| Cadastrar um conector | `owner`, `admin` |
| Definir a credencial da organização num conector | `owner` |
| Usar um conector | quem tem concessão (por projeto, time ou pessoa) |
| Propor uma skill `org` | `member` ou acima |
| Propor uma skill de time | membros do time |
| Propor uma skill de projeto | `contributor` ou acima no projeto |
| Propor uma skill pessoal | a pessoa |
| Aprovar uma skill `org` | `owner`, `admin` |
| Aprovar uma skill de time | o `maintainer` do time, `admin` |
| Aprovar uma skill de projeto | o `maintainer` do projeto, `admin` |
| Aprovar risco alto | `owner`, `admin` |
| Ver a auditoria | `owner`, `admin` |
| Contas de serviço e tokens de outras pessoas | `owner`, `admin` |
| Modelos, webhooks de git, padrão de visibilidade das sessões | `owner`, `admin` |

**Propostas próprias:** quem pode revisar uma camada aprova as próprias propostas a ela; o log de auditoria registra quem propôs e quem decidiu. Um time que quer um segundo revisor configura isso no forge (`CODEOWNERS` e revisões obrigatórias no repositório de skills). Propostas de baixo risco na camada pessoal também podem ser publicadas sozinhas, uma política da org que pode ser desligada.

O que cada papel vê na memória, nas sessões e na auditoria está resumido no [guia de segurança](../security.md#o-que-cada-papel-vê).

## Precedência de skills

`pessoa > projeto > time > org`. Dentro de um projeto, a versão do projeto vence a do time. Uma skill `required` da org ainda vence tudo.

O projeto da sessão vem, nesta ordem: do projeto preso ao token; do header `Fireguild-Project` (ou `?project=` na URL), ou do header `Fireguild-Repo` comparado com os repositórios dos projetos, escrito por `fireguild setup` a partir do `git remote`. Sem projeto, a sessão vê só org, times e pessoal.

## Tokens e contas de serviço

- **Token pessoal:** pertence a uma pessoa e a uma organização. Tem nome, escopos, validade, último uso e pode ser revogado. Opcionalmente preso a um projeto.
- **Conta de serviço:** um membro que não é uma pessoa, criado por um `admin`, para agentes que rodam sozinhos (revisor de PR, curador, CI). Tem papel e concessões como qualquer membro, e os tokens dela aparecem no painel. Um agente autônomo nunca usa o token de uma pessoa.
- **Escopos:** `skills:read`, `skills:propose`, `skills:review`, `memory:read`, `memory:write`, `cards:read`, `cards:write`, `connectors:use` e `admin`. O que um token pode fazer é a interseção dos escopos dele com o papel do dono. O padrão de um token pessoal é todo escopo menos `skills:review` e `admin`, que são pedidos explicitamente, porque dão a um agente o poder de publicar skills ou mudar permissões.
- O login pelo navegador (OAuth) emite tokens com o mesmo modelo de escopos. Os tokens de serviço continuam existindo.

## Pessoas que saem

Desativar uma conta revoga os tokens dela na hora. As skills pessoais são arquivadas, não apagadas. As propostas pendentes dela aparecem na fila para um admin decidir. Apagar os dados de uma pessoa a pedido é um passo separado (`fireguild users erase`, spec 08).

## Conectores

O cadastro de servidores MCP e APIs segue o mesmo modelo:

- `owner` e `admin` cadastram o conector: endereço, modo de credencial (a credencial compartilhada da organização, ou a conta de cada pessoa por OAuth ou por chave pessoal) e quais ferramentas ficam ligadas. Só o `owner` define, muda ou remove a credencial da organização.
- O acesso é concedido por projeto, time ou pessoa. Uma concessão a um projeto vale nas sessões daquele projeto. Quem não administra vê na tela Conectores o que foi concedido a ele e por quê.
- `owner` e `admin` escolhem a política de cada ferramenta (desligada, ligada, ligada pedindo aprovação) e cadastram perfis. Aprovar uma chamada é de quem a fez, nunca de um admin em nome dela.
- APIs HTTP descritas por OpenAPI seguem o mesmo cadastro, as mesmas concessões e a mesma regra de credencial; o endereço para onde vão as chamadas faz parte do cadastro, não do documento.
- Num conector com a conta de cada pessoa, cada uma conecta a própria conta na tela Conectores e só essa conta é usada nas chamadas dela. Os admins veem quem conectou, nunca o token.
- A credencial fica no hub, selada. O agente nunca a vê (ver 04).

## Onde se administra

| Onde | O quê |
|---|---|
| CLI no servidor | `fireguild orgs`, `members`, `teams`, `projects`, `tokens`, `users` (invite, disable, erase), `connectors`, `llm`, `webhooks`, `cards` |
| Painel em `/panel/` | Com o login OAuth: catálogo, fila de propostas, projetos, times, membros, convites, contas de serviço, tokens, conectores, modelos, webhooks de git e a auditoria da org. O superadmin tem a página da instância (organizações e contas) |
| Ferramentas MCP | Leitura (`whoami`, `projects_list`) e revisão (`skills_review`) |

Toda operação administrativa vai para a auditoria com quem, quando e o quê. As feitas no painel levam `via: panel`.

**Convites no painel.** `owner` e `admin` convidam pessoas para a própria org. Se a conta não existe, o convite a cria e gera o link para definir a senha; se existe, a pessoa só entra na org. É uma exceção à regra de que as contas são criadas pelo superadmin, para o dia a dia não depender dele.

**O painel segue a matriz acima.** As páginas de uma org exigem ser membro; um superadmin que não é membro vê só a página da instância. Skills pessoais aparecem só para o dono. Revogar um login OAuth no painel encerra a sessão inteira (acesso e refresh).
