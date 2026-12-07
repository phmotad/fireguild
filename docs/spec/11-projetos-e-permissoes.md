# 11: Projetos, papéis e permissões

Quem cadastra o quê, quem vê o quê e quem aprova o quê. Este documento substitui a tabela de papéis do 04.

## Estrutura

```
Instância (o servidor na VPS)
└── Organização
    ├── Membros (pessoas e contas de serviço), cada um com um papel na org
    ├── Times (grupos de membros, com mantenedores)
    ├── Projetos (repositórios, visibilidade, concessões a pessoas e times)
    ├── Skills em camadas: org → time → projeto → pessoa
    ├── Conectores (MCPs e APIs cadastrados, com concessões)   [v0.4]
    └── Políticas e auditoria
```

- **Conta** é da instância: uma pessoa tem uma conta só e pode estar em várias organizações.
- **Projeto** é a unidade de trabalho: um produto, um cliente, um repositório ou um conjunto deles. Skills, memória, conectores e sessões podem ter escopo de projeto.
- Um projeto lista seus **repositórios** (URLs do git). O `fireguild setup` e os hooks usam o `git remote` da pasta para descobrir o projeto sozinhos.

## Papéis

### Na instância

| Papel | Pode |
|---|---|
| `superadmin` | Criar e arquivar organizações, definir os donos delas, criar contas, configurar a instância (login, SMTP, limites) |

O superadmin **não lê o conteúdo** de uma organização (skills, memória, sessões) só por ser superadmin. Para isso ele entra como membro, e essa entrada fica na auditoria da organização. Num servidor de um time só, a mesma pessoa costuma ser superadmin e dona da org, e isso não muda nada no dia a dia.

O primeiro superadmin nasce no `fireguild init`, pela linha de comando no servidor.

### Na organização

| Papel | Pode |
|---|---|
| `owner` | Tudo na organização, inclusive políticas, excluir a org e promover outros donos |
| `admin` | Membros (menos donos), times, projetos, conectores, contas de serviço, aprovar qualquer skill, ver auditoria |
| `member` | Ver os projetos internos e os concedidos, ler e propor skills, usar conectores liberados |
| `guest` | Só os projetos concedidos a ele. Para terceiros e clientes |

### No time

| Papel | Pode |
|---|---|
| `maintainer` | Gerenciar os membros do time e aprovar as skills do time |
| `member` | Ler e propor skills do time |

### No projeto

| Papel | Pode |
|---|---|
| `maintainer` | Editar o projeto (repositórios, visibilidade), conceder acesso, aprovar skills do projeto |
| `contributor` | Ler e propor skills do projeto. No futuro: gravar memória do projeto |
| `reader` | Só ler |

**Como o papel no projeto é calculado:** o maior entre (a) `maintainer` para `owner` e `admin` da org, (b) o papel padrão do projeto para membros, se ele é `internal`, (c) as concessões diretas à pessoa e (d) as concessões aos times dela. Projeto `private` só existe para quem tem concessão. `guest` nunca recebe o papel padrão.

## Matriz de permissões

| Ação | Quem |
|---|---|
| Criar organização | `superadmin` |
| Membros e papéis | `owner`; `admin` exceto donos |
| Times | `owner`, `admin`; membros do time: `maintainer` do time |
| Criar projeto | `owner`, `admin` |
| Editar projeto e conceder acesso | `owner`, `admin`, `maintainer` do projeto |
| Cadastrar conector | `owner`, `admin` |
| Usar conector | quem tem concessão (por projeto, time ou pessoa) |
| Propor skill `org` | `member` ou mais |
| Propor skill de time | membros do time |
| Propor skill de projeto | `contributor` ou mais no projeto |
| Propor skill pessoal | a própria pessoa |
| Aprovar skill `org` | `owner`, `admin` |
| Aprovar skill de time | `maintainer` do time, `admin` |
| Aprovar skill de projeto | `maintainer` do projeto, `admin` |
| Aprovar risco alto | `owner`, `admin` |
| Ver auditoria | `owner`, `admin` |
| Contas de serviço e tokens dos outros | `owner`, `admin` |

**Quatro olhos:** ninguém aprova a própria proposta. A exceção é a publicação automática de baixo risco na camada pessoal, que é uma política da org e pode ser desligada.

## Precedência das skills

`pessoa > projeto > time > org`. Dentro de um projeto, a versão do projeto vence a do time. Uma skill `required` da org continua vencendo tudo.

O projeto da sessão vem, nesta ordem, de: o projeto fixado no token; o header `Fireguild-Project` (ou `?project=` na URL), escrito pelo `fireguild setup` a partir do `git remote`. Sem projeto, a sessão vê só org, times e pessoal.

## Tokens e contas de serviço

- **Token pessoal:** pertence a uma pessoa e a uma organização. Tem nome, escopos, validade, último uso e pode ser revogado. Opcionalmente fica preso a um projeto.
- **Conta de serviço:** um membro que não é pessoa, criado por um `admin`, para agentes que rodam sozinhos (revisor de PR, curador, CI). Tem papel e concessões como qualquer membro, e seus tokens são listados no painel. Um agente autônomo nunca usa o token de uma pessoa.
- **Escopos:** `skills:read`, `skills:propose`, `skills:review`, `admin`. O que um token pode fazer é a interseção dos escopos dele com o papel do dono. O padrão do token pessoal é `skills:read` e `skills:propose`. `admin` e `skills:review` são pedidos explicitamente, porque dão a um agente o poder de mudar permissões ou publicar skills.
- Quando o OAuth chegar, o login no navegador emite tokens com o mesmo modelo de escopos. Os tokens de serviço continuam existindo.

## Saída de pessoas

Desativar um membro revoga os tokens dele na hora. As skills pessoais ficam arquivadas, não apagadas. Propostas pendentes dele aparecem na fila para um admin decidir.

## Conectores (v0.4)

O cadastro de MCPs e APIs segue o mesmo modelo:

- `owner` e `admin` cadastram o conector: URL ou imagem, modo de credencial (conta compartilhada do time ou credencial de cada pessoa via OAuth) e quais ferramentas ficam liberadas.
- O acesso é concedido por projeto, time ou pessoa.
- Ferramentas que escrevem em sistemas externos podem exigir confirmação humana.
- A credencial fica no hub, cifrada. O agente nunca a vê (ver 04).
- *Implementado (v0.4, fatia 1):* `owner` e `admin` cadastram, ligam ferramentas e concedem; só o `owner` define, troca ou remove a credencial da organização. A concessão a um projeto vale nas sessões daquele projeto. Quem não administra vê na tela Conectores o que foi concedido a ele e por quê.
- *Implementado (fatia 4):* `owner` e `admin` escolhem a política de cada ferramenta (desligada, ligada, ligada pedindo aprovação) e cadastram perfis. A aprovação de uma chamada é de quem a fez, nunca de um admin por ela.
- *Implementado (fatia 3):* APIs HTTP descritas por OpenAPI seguem o mesmo cadastro, as mesmas concessões e a mesma regra de credencial; o endereço para onde vão as chamadas é parte do cadastro, não do documento.
- *Implementado (fatia 2):* num conector com conta de cada pessoa, cada um conecta a própria conta (OAuth ou chave) na tela Conectores e só ela é usada nas chamadas dele. Admins veem quem conectou, nunca o token.

## Onde se administra

| Fase | Onde |
|---|---|
| v0.1, fatia 2 | CLI no servidor (`fireguild orgs`, `members`, `teams`, `projects`, `tokens`) e ferramentas MCP de leitura (`whoami`, `projects_list`) e de revisão (`skills_review`) |
| v0.1, fatia 3 | Convites (`fireguild users invite`): a pessoa define a senha pelo link e passa a entrar por OAuth |
| v0.1, fatia 4 | Painel em `/panel/`, com o login do OAuth: catálogo, fila de propostas, projetos, times, membros, convites, contas de serviço, tokens e auditoria da org. O superadmin tem a página da instância (organizações e contas) |

Toda operação administrativa vai para a auditoria com quem fez, quando e o quê. As feitas no painel levam `via: panel`.

**Convites no painel.** `owner` e `admin` convidam pessoas para a própria org. Se a conta não existe, o convite a cria e gera o link para definir a senha; se existe, a pessoa só entra na org. É uma exceção à regra de que contas são criadas pelo superadmin, para o dia a dia não depender dele.

**O painel segue a matriz acima.** A página da org exige ser membro; o superadmin que não é membro vê só a página da instância. Skills pessoais aparecem só para o dono. Revogar um login OAuth no painel encerra a sessão inteira (acesso e refresh).
