# 06: Curadoria

Uma memória ruim é pior do que nenhuma: o agente erra *com confiança*, porque "está na memória". A curadoria mantém a memória correta, sem duplicatas e atual. Ela funciona em quatro níveis, do mais barato para o mais caro.

## 1. Portão na gravação (toda escrita, automático)

| Verificação | Ação |
|---|---|
| Duplicata exata (hash do texto normalizado) | Não cria item novo, anexa a origem ao existente |
| Quase-duplicata (similaridade de embedding acima de 0,92, mesmo projeto e tipo) | O item novo vira `draft` com uma aresta `near_duplicate_of` para o existente |
| Segredos e dados pessoais | Mascarados. Um texto com mais da metade mascarada é rejeitado com motivo |
| Esquema (tipo, escopo, evidência) | Sem evidência o item fica como `draft` e não aparece na busca padrão |
| Tamanho | Acima de 32 KiB por item, pede que o agente divida |

O limite de 0,92 é um ponto de partida, a calibrar com o conjunto de referência.

## 2. Ciclo de vida

```
draft ──aprovação──> active ──sinal de problema──> needs_review ──revisão──> active
                       │                                               └──> archived
                       └──── substituído ────> archived (superseded_by = novo item)
```

- A busca padrão retorna só itens `active`. Itens `needs_review` aparecem com um aviso.
- Arquivar é reversível. A exclusão física só acontece por retenção ou por um pedido de remoção de dados (08).

## 3. Agente curador (agendado, semanal por padrão)

| Tarefa | Como detecta | Proposta |
|---|---|---|
| **Consolidar** | Agrupamento por embedding e pela mesma entidade ou arquivo | Um item novo que substitui o grupo |
| **Contradições** | Pares do mesmo tema com afirmações opostas, detectados por um modelo sobre os candidatos do agrupamento | Marca os dois como `needs_review` e os liga com `contradicts`. **Não escolhe quem vence** |
| **Validade contra o código** | O item cita um arquivo removido, renomeado ou muito alterado por um PR mergeado desde que foi escrito | Item para `needs_review` |
| **Envelhecimento** | Sem recuperação em 90 dias e confiança abaixo de 0,5 | Arquivar |
| **Promover** | O mesmo padrão em 3 ou mais sessões ou PRs | Propor uma regra. A promoção para skill fica para depois da 1.0 |
| **Feedback negativo** | `memory_feedback` marcando "errado" ou "desatualizado" | Item para `needs_review`, com o comentário |

O curador **só propõe**. Quem decide o que é aplicado é a política de risco abaixo.

Implementado em `internal/curate`, `internal/memory/curation.go`, no painel em Memória → Curadoria e em `fireguild curate`:

- **Quando:** uma vez por semana ISO, no dia `memory.curation_weekday` (segunda-feira por padrão, `off` desliga), depois de `memory.consolidation_hour` (3h se ela estiver desligada), no fuso da memória. Donos e admins rodam à mão no painel ou com `fireguild curate run`; `-force` roda a mesma semana de novo.
- **O que lê:** só conhecimento `active` e compartilhado (visibilidade `org` ou `team`). Itens privados nunca entram, e um grupo nunca mistura escopos (mesmo projeto, visibilidade e time).
- **Validade contra o código:** o webhook de git guarda os arquivos que cada PR mergeado removeu, renomeou (pelo nome antigo) ou alterou, com a contagem de linhas. Um item que cita um arquivo (`touches_file`) removido ou renomeado depois da última escrita ou verificação, ou alterado em 200 linhas ou mais no total, vai para `needs_review` com o PR no motivo. Sem webhook no projeto, essa verificação não acontece: o hub não lê o HEAD.
- **Envelhecimento:** confiança abaixo de 0,5 e nada em 90 dias (busca, pacote de contexto, verificação ou mudança). Fatos, armadilhas e notas de módulo são arquivados na hora (risco baixo), com "Desfazer" por 30 dias. Decisões e regras viram proposta de risco alto; se o curador descartar, só voltam depois de outros 90 dias.
- **Promover:** um `gotcha`, `decision` ou `fact` com 3 ou mais sessões, PRs ou notas de trabalho distintas por trás (a própria origem, as duplicatas dobradas nele e as arestas `derived_from`) gera uma `rule` em rascunho com o mesmo texto, ligada por `derived_from`. Risco alto.
- **Consolidar e contradições:** pares por embedding (similaridade 0,85 ou mais no primeiro chunk) e por um arquivo citado em comum viram grupos de até 6 itens, no máximo 30 grupos por rodada. Cada grupo vai numa chamada à tarefa `contradictions` (D13), que responde com mesclas (só do mesmo tipo) e contradições. Uma mescla vira um item novo em rascunho, ligado por `derived_from`; aprovar ativa esse item, que substitui e arquiva os antigos. Uma contradição põe os dois em `needs_review` e os liga com `contradicts`, sem escolher quem vence. O veredito de cada par fica gravado com o hash do texto, e um grupo sem mudança não é pago de novo. Sem modelo, essa etapa é pulada e o resto roda.
- **Registro:** cada rodada guarda os itens verificados, as propostas, as mudanças aplicadas, o custo e as notas. Cada proposta (aberta ou já aplicada) guarda tipo, risco, itens, rascunho e motivo. Aprovar, descartar e desfazer exigem curar todos os itens da proposta e vão para a auditoria. Quem não cura os itens não vê a proposta.

## 4. Fila de revisão humana (painel)

Cada proposta aparece como um **diff** (antes e depois), com as evidências e os itens afetados.

| Risco | Exemplos | Aprovação padrão |
|---|---|---|
| Baixo | Duplicata exata, arquivar item nunca usado e de baixa confiança | Automática, registrada, e reversível por 30 dias com um clique |
| Médio | Mesclar itens, corrigir fato desatualizado, `needs_review` → `active` | 1 curador do projeto ou do time |
| Alto | Regras para todo o time ou organização, arquivar uma decisão | O maintainer do escopo ou um admin da org |

Um curador aprova os próprios rascunhos também, como nas skills (11): o histórico do item registra quem escreveu e quem aprovou.

Implementado no painel em Memória → Curadoria (`internal/curate/view.go`):

- **Fila:** cada pessoa vê só as propostas cujos itens ela cura (maintainer do projeto ou do time, ou admin da org), com as abas abertas, aplicadas, descartadas, desfeitas e todas, e filtros por tipo, risco e projeto.
- **Diff:** mesclas e regras mostram, linha a linha, o texto dos itens antes e o rascunho proposto depois, com o tipo no topo (assim uma promoção mostra `[gotcha]` virando `[rule]`). Cada proposta diz o que aprovar faz e mostra a evidência do rascunho e de cada item (justificativa, PR, arquivos, confiança, uso).
- **Lote:** propostas abertas de risco baixo e médio têm caixa de seleção para aprovar ou descartar várias de uma vez. As de risco alto são aprovadas uma a uma; num lote, são recusadas com o motivo.
- **Idade:** uma proposta aberta há mais de 14 dias aparece destacada como atrasada, e o painel conta quantas estão assim.
- **Desfazer:** o arquivamento automático tem um botão Desfazer por 30 dias na aba das aplicadas.

## Conjunto de referência (avaliação)

- **O que é:** perguntas reais por organização, com os ids dos itens que deveriam aparecer, coletadas de sessões e de `memory_feedback`.
- **Quando roda:** a cada mudança de pesos de busca, de modelo de embedding ou de chunking, e depois das rodadas de curadoria.
- **O que mede:** hit@5, MRR e a taxa de respostas com um item `needs_review` ou `archived` no topo.
- **Regra:** uma mudança que piora o conjunto de referência não vai para produção sem uma decisão explícita.

Implementado em `internal/memory/eval.go`, `fireguild eval` e no painel em Memória → Avaliação:

- **Casos:** cada um tem a pergunta, os itens esperados e **quem perguntou**. A busca roda com o acesso atual dessa pessoa, então a visibilidade também é medida. O caso de quem saiu da org é pulado e contado à parte.
- **De onde vêm:** um `memory_feedback` `useful` com uma `query` vira caso sozinho (a pergunta foi real e a pessoa disse que o item a respondeu). Os outros entram por `fireguild eval add` ou `fireguild eval import` (YAML). Um item esperado que foi substituído conta pelo sucessor; um arquivado sem sucessor sai do caso.
- **Métricas:** hit@5, MRR (até a posição 10) e a taxa de casos com um item `needs_review` no topo (a busca padrão não devolve `archived`). A avaliação não conta como uso: não mexe em `retrieved_count`.
- **Histórico:** cada rodada fica gravada com os pesos e o modelo de embedding. `fireguild eval run` compara com a anterior, `-weights` testa outros pesos sem mudar a configuração e `-strict` falha se hit@5 ou MRR pioraram. O painel mostra a rodada, a diferença, os erros e um aviso quando piorou.
- **Conjunto inicial:** `internal/memory/testdata/reference.yaml` tem 23 itens e 30 perguntas em português e inglês, escritas com outras palavras que as dos itens. Só com texto (sem embeddings), a busca mede hit@5 0,97 e MRR 0,91; o teste falha abaixo de 0,93 e 0,85.

## Métricas do painel de curadoria

Para admins, no topo da tela de curadoria: duplicatas barradas (exatas dobradas mais quase-duplicatas, sobre tudo o que foi gravado), conhecimento ativo com evidência, itens em `needs_review` com a espera média, propostas abertas e atrasadas, uso por tipo (itens ativos e `useful_count` somado) e custo de modelos por semana ISO, separado em consolidação (`extract`), curadoria (`contradictions`), resumos (`summarize`) e outros. O `useful_count` de cada item fica na página do item.
