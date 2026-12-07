# 07: Painel do time

O objetivo é que o time **veja e entenda** o trabalho dos agentes num lugar só, sem trocar o tracker nem o git que já usa.

## Princípio: sincronizar, não substituir

- Os cards **vivem no tracker** do time (Azure Boards, Linear, Jira, GitHub Issues). O painel lê e espelha, por adaptador e webhook.
- **Branch ↔ card:** pela convenção de nome (`<tipo>/<id-do-card>-<slug>`, configurável). Uma branch nova sem card correspondente gera, conforme a política, um aviso ou um card criado no tracker, com link para a branch.
- **PR ↔ card:** pelo nome da branch, ou pela referência no título ou na descrição do PR.
- **Sessão ↔ card:** a sessão herda o card pela branch em que o agente está trabalhando (informada pelos hooks).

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

## Sobre "ver o raciocínio"

O painel mostra o **rastro** do agente: ações, ferramentas, arquivos, diffs, decisões registradas e memória usada. O raciocínio interno do modelo **só aparece se o cliente enviar** (alguns expõem um resumo, outros nada). O painel nunca promete mostrar o que não recebe.

## Privacidade dentro do time

Visibilidade de sessões é uma **configuração explícita** por organização e projeto, com três opções:

| Opção | O time vê |
|---|---|
| `resumo` (padrão) | Card, PR, arquivos tocados, duração e custo. Sem prompts |
| `completo` | A linha do tempo inteira, com prompts e respostas |
| `privado` | Só a própria pessoa e os admins, para fins de auditoria |

- Segredos e dados pessoais já chegam mascarados (05 e 08).
- A pessoa vê exatamente o que o time vê sobre ela, numa tela "como os outros me veem".
- O painel é para colaboração. Métricas individuais de produtividade (ranking de pessoas) **não** fazem parte do produto, de propósito.
