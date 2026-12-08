# 07: Painel do time

O objetivo é o time **ver e entender** o que os agentes fazem num só lugar, sem substituir o git que ele já usa.

## Cards próprios (D8)

- Os cards **moram no FireGuild**, por projeto, com um id legível (`APP-12`), colunas, responsável e etiquetas. As pessoas usam o painel ou a CLI; os agentes usam as ferramentas MCP. Espelhar um tracker externo (Jira, Linear, Azure Boards, GitHub Issues) fica para depois da 1.0: cada card já guarda um id externo.
- **Branch ↔ card:** pela convenção de nome (`<tipo>/<id-do-card>-<slug>`). Uma branch de trabalho que não cita card traz um aviso no contexto do agente.
- **PR ↔ card:** pelo nome da branch, ou por uma referência no título ou na descrição do PR.
- **Sessão ↔ card:** a sessão herda o card da branch em que o agente está trabalhando (enviada pelos hooks).

### Cards

Implementado em `internal/cards`, `internal/server/mcp_cards.go`, na tela **Cards** do painel e em `fireguild cards`.

| Peça | Detalhe |
|---|---|
| Chave e id | Cada projeto tem uma chave (`APP`, tirada do slug: letras e dígitos, até 6) e os cards são `APP-1`, `APP-2`… A chave só pode mudar enquanto o projeto não tem cards, porque os ids já escritos em branches e PRs deixariam de apontar para eles. Não existem duas chaves iguais na mesma organização |
| Colunas | Um projeto começa com Backlog, To do, In progress, Review e Done (marcada como "concluída"). Maintainers e admins mudam a lista: uma coluna mantém os cards enquanto o nome continua (sem diferenciar maiúsculas), e uma que sai precisa estar vazia. Até 12 |
| Card | Título (até 200), corpo em markdown (até 20 mil), coluna, responsável (um membro da organização), até 10 etiquetas, id externo e arquivado. Título e corpo passam pela redação de segredos antes de gravar |
| Permissões | Pelo papel no projeto: reader vê, contributor cria, edita e move, maintainer e admins mudam colunas e chave. Um projeto que a pessoa não vê responde como se não existisse |
| Histórico | Cada mudança vira uma linha (criado, movido, atribuído, etiquetas, editado, arquivado) com quem, quando e de qual cliente (`claude-code`, `cursor`, `panel`, `cli`). Criar e mudar também vão para a auditoria |
| MCP | `cards_list` (filtros de coluna, responsável, etiqueta, texto, abertos, arquivados; `project: all` lista todos os projetos), `card_get`, `card_create` e `card_update`. Escopos `cards:read` e `cards:write`, no padrão dos tokens novos. O projeto padrão é o da sessão, e `#12` se refere a um card dele |
| Painel e CLI | Tela **Cards** com o board do projeto em colunas, filtros, criação, uma página do card com mover, editar, arquivar e histórico, e as configurações do board. `fireguild cards list|show|add|update|columns`, agindo como `-user` |

### Ligações automáticas

Implementado em `internal/cards/links.go`, `internal/gitevents` (estado do PR e `OnPR`), `internal/server/hooks.go` e `fireguild hook`.

| Peça | Detalhe |
|---|---|
| Achar o card | Um id `CHAVE-n` (sem diferenciar maiúsculas: `feat/app-12-retry` acha `APP-12`) que pertença a um card da organização. Grudado num dígito antes (`1APP-2`) não conta. Do PR, contam a branch e o título e, na descrição, só ids depois de `closes`, `fixes`, `resolves` ou `refs`: um id só mencionado ali não liga. Até 10 cards por PR ou branch |
| PR | O webhook de git também escuta PRs abertos, atualizados, reabertos e fechados sem merge (GitHub `opened`, `edited`, `synchronize`, `reopened`, `closed`; GitLab `open`, `update`, `reopen`, `close`; Azure status `active` e `abandoned`, com os eventos "Pull request created" e "updated"). Cada um liga ou atualiza o PR (título, link, estado) e a branch de origem dele no card. Uma mudança de estado vira histórico com o login do provedor e o cliente `github`/`gitlab`/`azure`. Só o merge segue para o resumo na memória |
| Merge move | Quando o PR é mergeado, o card vai para a coluna de merge do projeto: por padrão a primeira coluna "concluída"; em **Configurações do board** maintainers e admins escolhem outra ou "lugar nenhum". Um card arquivado, ou que já está numa coluna concluída, fica onde está |
| Sessão | `fireguild hook` envia a branch da pasta do evento (`git_branch`, de `git symbolic-ref`). O hub liga a sessão (e a branch) aos cards que a branch cita e que a pessoa vê; a primeira vez entra no histórico. No `SessionStart`, o contexto diz ao agente em que card ele está |
| Aviso | No `SessionStart`, uma branch de trabalho que não cita card (fora `main`, `master`, `develop`, `dev`, `trunk`, `staging`, `production`, `release`) traz um aviso no contexto: ache ou crie o card e renomeie a branch com a chave do projeto |
| Onde aparece | Uma seção "Ligados" na página do card (PRs com links, branches, sessões, com quem e quando) e `links` em `card_get` e em `fireguild cards show` |

### Board ao vivo

Implementado em `internal/cards/board.go`, `internal/panel/cards.go` e no script `/panel/static/board.js`.

| Peça | Detalhe |
|---|---|
| No card | Além de responsável e etiquetas, a última branch ligada, o último PR (com o estado) e quem tem uma sessão de agente trabalhando nele agora: uma sessão ligada ao card com evento nos últimos 30 minutos e sem fim recebido |
| Arrastar | Quem pode mover cards os arrasta entre colunas e dentro de uma coluna. A posição cai entre os vizinhos (`before` no POST); mudar de coluna vira "movido" no histórico e na auditoria, reordenar não. Sem mouse, a página do card mantém os botões de mover |
| Ao vivo | `GET /panel/o/{org}/cards/live?project=` é um fluxo SSE: um evento `change` a cada mudança no board (card criado, editado ou movido, colunas, PR ou sessão ligados, sessão terminando), com heartbeat a cada 25 s. O script busca o board de novo (`?fragment=board`) e também a cada minuto, para sessões que ficam quietas sem evento |
| Segurança | O painel não tem script inline (nem `onchange`: um `select` com `data-autosubmit` envia pelo script): a CSP só permite `script-src 'self'` e `connect-src 'self'`. O POST de arrastar usa o mesmo token CSRF e a mesma checagem de origem dos formulários |

## Telas

| Tela | O que mostra |
|---|---|
| **Visão geral** | A organização num relance: projetos, cards abertos, propostas esperando, memória para revisar |
| **Cards** | O board do projeto. Cada card mostra a branch, o PR, as sessões de agente ativas (ao vivo) e o responsável humano |
| **Sessões** | Linha do tempo: prompts, ferramentas chamadas, arquivos alterados, falhas. Ligações com o card e o PR |
| **Pessoas** | O que os agentes da pessoa fizeram na semana: sessões, PRs e cards |
| **Memória** | Navegador de itens com a busca do agente (mostrando qual lista achou cada item), abas por status, página do item com origem, uso, histórico e ligações, feedback, curadoria para quem mantém o escopo, fila de revisão e avaliação (admins) |
| **Skills** | Catálogo por camada, propostas em revisão |
| **Curadoria** | A fila de revisão descrita em 06 |
| **Admin** | Projetos, times, membros, tokens, conectores, modelos, webhooks de git e a auditoria. O superadmin tem a página da instância (organizações e contas) |

### Tela Pessoas

Implementado em `internal/panel/people.go`, `cards.Service.Worked` e nos filtros de semana de `sessions` e `memory`.

| Peça | Detalhe |
|---|---|
| Pessoas | A lista das pessoas da organização (contas de serviço de fora), em ordem de nome, sem números: nada de ranking |
| Semana | Segunda a domingo, no fuso de `memory.timezone`, com semana anterior e seguinte (`?week=AAAA-MM-DD`) |
| O que mostra | Cards abertos atribuídos à pessoa; cards em que ela agiu naquela semana (ela ou os agentes dela: criou, moveu, editou, sessão) com o que aconteceu; PRs desses cards que mudaram naquela semana; as sessões de agente da semana; a memória que ela escreveu na semana |
| Quem vê o quê | Cada parte usa as regras de sempre: sessões pela visibilidade do projeto (D14), cards dos projetos que quem olha vê, memória pela visibilidade do item. Notas de trabalho e sessões privadas só a pessoa vê (e, no caso das sessões, os admins). A pessoa tem o link para "como os outros me veem" |

## Sobre "ver o raciocínio"

O painel mostra o **rastro** do agente: ações, ferramentas, arquivos, decisões registradas e memória usada. O raciocínio interno do modelo **só aparece se o cliente o envia** (alguns expõem um resumo, outros nada; os hooks não enviam nenhum hoje). O painel nunca promete mostrar o que não recebe.

## Privacidade dentro do time

A visibilidade das sessões é uma **configuração explícita** por organização e projeto, com três opções:

| Opção | O time vê |
|---|---|
| `full` (padrão, D14) | A linha do tempo inteira, com os prompts |
| `summary` | Cards, PRs, arquivos tocados, duração e contagens. Sem prompts nem comandos |
| `private` | Só a pessoa e os admins, para auditoria |

- Segredos e dados pessoais já chegam mascarados (05 e 08).
- A pessoa vê exatamente o que o time vê sobre ela, numa tela "como os outros me veem".
- O painel é para colaboração. Métricas de produtividade individual (ranking de pessoas) **não** fazem parte do produto, de propósito.

### Sessões

Implementado em `internal/sessions` e na tela **Sessões** do painel.

| Peça | Detalhe |
|---|---|
| Fonte | Os eventos dos hooks que o hub guarda (05), já limpos e mascarados, agrupados por pessoa e sessão. Uma sessão fica visível enquanto os eventos dela existem (`memory.events_retention`, 90 dias por padrão). As respostas do modelo não chegam pelos hooks, então a linha do tempo mostra prompts e ferramentas, não respostas |
| Lista | Início, pessoa e cliente, projeto, duração (aberta quando não chegou fim), prompts, chamadas de ferramenta, cards ligados e o primeiro prompt. Filtros por projeto e pessoa |
| Sessão | Branch, cards e os PRs desses cards, arquivos alterados, ferramentas usadas e falhas. Na visão completa, a linha do tempo (início, prompts, cada ferramenta numa linha: comando, arquivo, padrão de busca, endereço, compactação, fim) com os erros, até as últimas 1000 linhas |
| Visibilidade | `full`, `summary` e `private`. A organização escolhe o padrão (admins), e cada projeto pode escolher outra ou seguir a organização (maintainers e admins). A mudança vai para a auditoria |
| Quem vê | A pessoa vê todas as sessões dela por completo, e os admins da organização também, para auditoria. Os outros veem as sessões dos projetos que veem, conforme a visibilidade do projeto. Uma sessão sem projeto só é vista pela pessoa e pelos admins |
| Como os outros me veem | A aba "As minhas, como os outros veem" e o link "Ver como os outros veem" mostram as sessões da própria pessoa como um membro do projeto (não admin) as vê, com o mesmo filtro de visibilidade |
| Ligações | Na página do card, cada sessão ligada abre a tela da sessão |
