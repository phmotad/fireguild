# 07: Painel do time

O objetivo é que o time **veja e entenda** o trabalho dos agentes num lugar só, sem trocar o tracker nem o git que já usa.

## Cards próprios (D8)

- Os cards **vivem no FireGuild**, por projeto, com id legível (`APP-12`), colunas, responsável e etiquetas. Pessoas usam o painel ou a CLI; agentes usam as ferramentas MCP. Espelhar um tracker externo (Jira, Linear, Azure Boards, GitHub Issues) fica para depois: cada card já guarda um id externo.
- **Branch ↔ card:** pela convenção de nome (`<tipo>/<id-do-card>-<slug>`, configurável). Uma branch nova sem card correspondente gera, conforme a política, um aviso ou um card criado no tracker, com link para a branch.
- **PR ↔ card:** pelo nome da branch, ou pela referência no título ou na descrição do PR.
- **Sessão ↔ card:** a sessão herda o card pela branch em que o agente está trabalhando (informada pelos hooks).

### Como a v0.5 implementa (fatia 1)

*Implementado em `internal/cards`, `internal/server/mcp_cards.go`, na tela **Cards** do painel e em `fireguild cards`.*

| Peça | Detalhe |
|---|---|
| Chave e id | Cada projeto tem uma chave (`APP`, tirada do slug: letras e dígitos, até 6) e os cards são `APP-1`, `APP-2`… A chave muda só enquanto o projeto não tem cards, porque ids já escritos em branches e PRs deixariam de apontar para eles. Duas chaves iguais na mesma organização não existem |
| Colunas | Um projeto começa com Backlog, To do, In progress, Review e Done (esta marcada como "feito"). Maintainers e admins trocam a lista: uma coluna mantém os cards enquanto o nome continua (sem diferenciar maiúsculas), e uma que sai precisa estar vazia. Até 12 |
| Card | Título (até 200), corpo em markdown (até 20 mil), coluna, responsável (membro da organização), até 10 etiquetas, id externo e arquivado. Título e corpo passam pela redação de segredos antes de gravar |
| Permissões | Pelo papel no projeto: reader vê, contributor cria, edita e move, maintainer e admins mudam colunas e chave. Projeto que a pessoa não vê responde como inexistente |
| Histórico | Cada mudança vira uma linha (criado, movido, atribuído, etiquetas, editado, arquivado) com quem, quando e por qual cliente (`claude-code`, `cursor`, `panel`, `cli`). Criar e mudar também vão para a auditoria |
| MCP | `cards_list` (filtros de coluna, responsável, etiqueta, texto, abertos, arquivados; `project: all` lista todos os projetos), `card_get`, `card_create` e `card_update`. Escopos `cards:read` e `cards:write`, no padrão dos tokens novos. O projeto padrão é o da sessão, e `#12` vale para um card dele |
| Painel e CLI | Tela **Cards** com o board do projeto em colunas, filtros, criação, página do card com mover, editar, arquivar e histórico, e as configurações do board. `fireguild cards list|show|add|update|columns`, agindo como `-user` |

### Ligações automáticas (fatia 2)

*Implementado em `internal/cards/links.go`, `internal/gitevents` (estado do PR e `OnPR`), `internal/server/hooks.go` e `fireguild hook`.*

| Peça | Detalhe |
|---|---|
| Achar o card | Um id `CHAVE-n` (sem diferenciar maiúsculas: `feat/app-12-retry` acha `APP-12`) que seja de um card da organização. Grudado num dígito antes (`1APP-2`) não conta. Do PR valem a branch, o título e, na descrição, só os ids depois de `closes`, `fixes`, `resolves` ou `refs`: um id só citado lá não liga. Até 10 cards por PR ou branch |
| PR | O webhook de git agora ouve também PR aberto, atualizado, reaberto e fechado sem merge (GitHub `opened`, `edited`, `synchronize`, `reopened`, `closed`; GitLab `open`, `update`, `reopen`, `close`; Azure status `active` e `abandoned`, com os eventos "Pull request created" e "updated"). Cada um liga ou atualiza o PR (título, link, estado) e a branch de origem no card. Mudança de estado vira histórico com o login do provedor e o cliente `github`/`gitlab`/`azure`. Só o merge segue para o resumo na memória, como antes |
| Merge move | Quando o PR mergeia, o card vai para a coluna de merge do projeto: por padrão a primeira coluna "feito"; em **Board settings** maintainers e admins escolhem outra ou "nowhere". Card arquivado ou já numa coluna feita fica onde está |
| Sessão | `fireguild hook` manda a branch da pasta do evento (`git_branch`, por `git symbolic-ref`). O hub liga a sessão (e a branch) aos cards que a branch nomeia e que a pessoa pode ver; a primeira vez entra no histórico. No `SessionStart`, o contexto diz ao agente em qual card ele está |
| Aviso | No `SessionStart`, uma branch de trabalho que não nomeia card (fora `main`, `master`, `develop`, `dev`, `trunk`, `staging`, `production`, `release`) traz no contexto um aviso: achar ou criar o card e renomear a branch com a chave do projeto |
| Onde aparece | Seção "Linked" na página do card (PRs com link, branches, sessões, com quem e quando) e `links` em `card_get` e `fireguild cards show` |

### Board ao vivo (fatia 4)

*Implementado em `internal/cards/board.go`, `internal/panel/cards.go` e no script `/panel/static/board.js`.*

| Peça | Detalhe |
|---|---|
| No card | Além de responsável e etiquetas, a última branch ligada, o último PR (com o estado) e quem tem sessão de agente trabalhando nele agora: sessão ligada ao card com evento nos últimos 30 minutos e sem fim recebido |
| Arrastar | Quem pode mover cards arrasta entre colunas e dentro de uma coluna. A posição fica entre os vizinhos (`before` no POST); trocar de coluna vira "moved" no histórico e na auditoria, reordenar não. Sem mouse, a página do card continua com os botões de mover |
| Ao vivo | `GET /panel/o/{org}/cards/live?project=` é um fluxo SSE: um evento `change` a cada mudança no board (card criado, editado ou movido, colunas, PR ou sessão ligados, sessão que termina), com batida a cada 25 s. O script busca o board de novo (`?fragment=board`) e, de todo modo, a cada minuto, para as sessões que ficam quietas sem evento |
| Limite | Os avisos vivem no processo: com mais de um processo do hub atrás de um balanceador, cada board ouve as mudanças feitas pelo seu processo e pega as outras no ciclo de um minuto |
| Segurança | O painel continua sem script inline (nem `onchange`: um `select` com `data-autosubmit` se envia pelo script): a CSP libera só `script-src 'self'` e `connect-src 'self'`. O POST do arrasto usa o mesmo CSRF e a mesma checagem de origem dos formulários |

## Telas

| Tela | O que mostra |
|---|---|
| **Board** | Colunas do tracker (espelhadas). Cada card mostra a branch, o PR, o status do CI, as sessões de agente ativas (ao vivo) e o responsável humano |
| **Sessão** | Linha do tempo: prompts, ferramentas chamadas, arquivos alterados (com diff), memórias lidas e gravadas, skills usadas, tokens e custo. Link para o card e o PR |
| **Pessoa** | O que os agentes da pessoa fizeram na semana: sessões, PRs e cards, além do resumo da memória de trabalho, se ela compartilhar |
| **Memória** | Navegador de itens com busca, filtros, versões, arestas (grafo local) e feedback. *Feito na v0.2:* busca como a do agente (com a lista que achou cada item), abas por status, página do item com origem, uso, histórico e links, feedback, curadoria para quem mantém o escopo, fila de revisão e a avaliação (admins) |
| **Skills** | Catálogo por camada, editor, propostas em revisão e uso por skill |
| **Curadoria** | A fila de revisão descrita em 06 |
| **Admin** | Usuários, times, conectores, políticas, tokens de serviço, retenção e auditoria |

As atualizações chegam ao vivo por SSE.

### Tela Pessoa (fatia 5)

*Implementado em `internal/panel/people.go`, `cards.Service.Worked` e nos filtros de semana de `sessions` e `memory`.*

| Peça | Detalhe |
|---|---|
| People | A lista das pessoas da organização (contas de serviço de fora), em ordem de nome, sem números: nada de ranking (07) |
| Semana | Segunda a domingo, no fuso de `memory.timezone`, com semana anterior e seguinte (`?week=AAAA-MM-DD`) |
| O que mostra | Cards abertos atribuídos à pessoa; cards em que ela agiu na semana (por ela ou por agentes dela: criou, moveu, editou, sessão) com o que aconteceu; PRs desses cards que mudaram na semana; sessões de agente da semana; memória que ela escreveu na semana |
| Quem vê o quê | Cada parte usa as regras de sempre: sessões pela visibilidade do projeto (D14), cards dos projetos que quem olha enxerga, memória pela visibilidade do item. As notas de trabalho e as sessões privadas só a própria pessoa (e, nas sessões, os admins) vê. A pessoa tem o link para "como os outros me veem" |

## Sobre "ver o raciocínio"

O painel mostra o **rastro** do agente: ações, ferramentas, arquivos, diffs, decisões registradas e memória usada. O raciocínio interno do modelo **só aparece se o cliente enviar** (alguns expõem um resumo, outros nada). O painel nunca promete mostrar o que não recebe.

## Privacidade dentro do time

Visibilidade de sessões é uma **configuração explícita** por organização e projeto, com três opções:

| Opção | O time vê |
|---|---|
| `completo` (padrão, D14) | A linha do tempo inteira, com prompts e respostas |
| `resumo` | Card, PR, arquivos tocados, duração e custo. Sem prompts |
| `privado` | Só a própria pessoa e os admins, para fins de auditoria |

- Segredos e dados pessoais já chegam mascarados (05 e 08).
- A pessoa vê exatamente o que o time vê sobre ela, numa tela "como os outros me veem".
- O painel é para colaboração. Métricas individuais de produtividade (ranking de pessoas) **não** fazem parte do produto, de propósito.

### Como a v0.5 implementa (fatia 3)

*Implementado em `internal/sessions` e na tela **Sessions** do painel.*

| Peça | Detalhe |
|---|---|
| Fonte | Os eventos dos hooks que o hub guarda (05), já limpos e mascarados, agrupados por pessoa e sessão. A sessão fica visível enquanto os eventos existem (`memory.events_retention`, padrão 90 dias). Respostas do modelo não chegam pelos hooks, então a linha do tempo mostra prompts e ferramentas, não respostas |
| Lista | Início, pessoa e cliente, projeto, duração (aberta quando não chegou fim), prompts, chamadas de ferramenta, cards ligados e o primeiro prompt. Filtros por projeto e pessoa |
| Sessão | Branch, cards e PRs desses cards, arquivos alterados, ferramentas usadas e falhas. Na visão completa, a linha do tempo (início, prompts, cada ferramenta numa linha: comando, arquivo, padrão de busca, endereço, compactação, fim) com os erros, até as últimas 1000 linhas |
| Visibilidade | `full` (completo), `summary` (resumo: cards, PRs, arquivos, duração e contagens, sem prompts nem comandos) e `private` (privado). A organização escolhe o padrão (admins), e cada projeto pode escolher outro ou seguir a organização (maintainers e admins). A mudança vai para a auditoria |
| Quem vê | A pessoa vê todas as suas sessões inteiras, e os admins da organização também, para auditoria. Os outros veem as sessões dos projetos que enxergam, conforme a visibilidade do projeto. Sessão sem projeto só a pessoa e os admins veem |
| Como os outros me veem | A aba "Mine, as others see them" e o link "See it as others do" mostram as próprias sessões como um membro do projeto (não admin) as vê, com o mesmo filtro da visibilidade |
| Ligações | Na página do card, cada sessão ligada abre a tela da sessão |

