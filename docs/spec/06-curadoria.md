# 06: Curadoria

Uma memória ruim é pior do que nenhuma: o agente erra *com confiança*, porque "está na memória". A curadoria mantém a memória correta, sem duplicatas e atual. Ela funciona em quatro níveis, do mais barato para o mais caro.

## 1. Portão na gravação (toda escrita, automático)

| Verificação | Ação |
|---|---|
| Duplicata exata (hash do texto normalizado) | Não cria item novo, anexa a origem ao existente |
| Quase-duplicata (similaridade de embedding acima de 0,92 e mesmo projeto e tipo) | Cria uma proposta de mesclar em vez de um item novo |
| Segredos e dados pessoais | Mascara. Se a máscara removeria o sentido, rejeita com motivo |
| Esquema (tipo, escopo, evidência) | Sem evidência: o item fica como `draft` e não aparece na busca padrão |
| Tamanho | Acima do limite, pede que o agente divida |

*O limite de 0,92 é um ponto de partida e será calibrado com o conjunto de referência.*

*Na v0.2, a "proposta de mesclar" é o item novo como `draft` com a aresta `near_duplicate_of` para o existente, até a fila de curadoria do painel existir. O limite de tamanho é 32 KiB por item, e um texto com mais da metade mascarada é rejeitado.*

## 2. Ciclo de vida

```
draft ──aprovação──> active ──sinal de problema──> needs_review ──revisão──> active
                       │                                               └──> archived
                       └──── substituído ────> archived (superseded_by = novo item)
```

- A busca padrão retorna só itens `active`. Itens `needs_review` aparecem com um aviso.
- Arquivar é reversível. A exclusão física só acontece para cumprir retenção ou um pedido de remoção de dados (08).

## 3. Agente curador (agendado, semanal por padrão)

| Tarefa | Como detecta | Proposta |
|---|---|---|
| **Consolidar** | Agrupamento por embedding e pela mesma entidade ou arquivo | Uma página nova que substitui o grupo |
| **Contradições** | Pares do mesmo tema com afirmações opostas, detectados por LLM sobre os candidatos do agrupamento | Marca os dois como `needs_review` e liga com `contradicts`. **Não escolhe quem vence** |
| **Validade contra o código** | O item cita um arquivo ou símbolo que não existe mais no HEAD, ou que mudou muito desde o `commit_sha` de origem | Item para `needs_review` |
| **Envelhecimento** | Sem recuperação em 90 dias e confiança abaixo de 0,5 | Arquivar |
| **Promover** | O mesmo padrão em 3 ou mais sessões ou PRs | Propor uma regra (camada `team`) ou uma skill (vai para o hub de skills, 03) |
| **Feedback negativo** | `memory_feedback` marcando "errado" ou "desatualizado" | Item para `needs_review`, com o comentário |

O curador **só propõe**. Quem aplica é a política de risco abaixo.

## 4. Fila de revisão humana (painel)

Cada proposta aparece como um **diff** (antes e depois), com as evidências e os itens afetados.

| Risco | Exemplos | Aprovação padrão |
|---|---|---|
| Baixo | Duplicata exata, arquivar item nunca usado e de baixa confiança | Automática, com log, e reversível por 30 dias com um clique |
| Médio | Mesclar páginas, corrigir fato vencido, `needs_review` → `active` | 1 curador do projeto ou do time |
| Alto | Regras para todo o time ou organização, arquivar uma decisão, promover para skill | Dono do escopo (no estilo CODEOWNERS) |

- **Aprovação em lote** para o risco baixo e médio, para a fila não virar um segundo emprego.
- **Curadores** são definidos por escopo (projeto, time) no painel.
- **Prazo:** uma proposta parada há mais de 14 dias aparece no resumo semanal do time.

## Conjunto de referência (avaliação)

- **O que é:** 50 a 200 perguntas reais por organização, com o id dos itens que deveriam aparecer, coletadas de sessões e de `memoria_feedback`.
- **Quando roda:** a cada mudança de pesos de busca, de modelo de embedding, de chunking e depois de cada rodada de curadoria.
- **O que mede:** hit@5, MRR e a taxa de respostas com item `needs_review` ou `archived` no topo.
- **Regra:** uma mudança que piora o conjunto de referência não vai para produção sem decisão explícita.

*Implementado na v0.2 (`internal/memory/eval.go`, `fireguild eval`, painel em Memória → Avaliação):*

- **Casos:** cada um tem a pergunta, os itens esperados e **quem perguntou**. A busca roda com o acesso atual dessa pessoa, então a visibilidade também é medida. O caso de quem saiu da org é pulado e contado à parte.
- **De onde vêm:** um `memory_feedback` `useful` com `query` vira caso sozinho (a pergunta foi real e a pessoa disse que o item respondeu). Os outros entram por `fireguild eval add` ou `fireguild eval import` (YAML). Um item esperado que foi substituído (`supersedes`) conta pelo sucessor; arquivado sem sucessor sai do caso.
- **Métricas:** hit@5, MRR (até a posição 10) e a taxa de casos com um item `needs_review` no topo (a busca padrão não devolve `archived`). A avaliação não conta como uso: não mexe em `retrieved_count`.
- **Histórico:** cada rodada fica gravada com os pesos e o modelo de embedding. `fireguild eval run` compara com a anterior, `-weights` testa outros pesos sem mudar a configuração e `-strict` falha se hit@5 ou MRR pioraram. O painel mostra a rodada, a diferença, os erros e um aviso quando piorou.
- **Conjunto inicial:** `internal/memory/testdata/reference.yaml` tem 23 itens e 30 perguntas em português e inglês, escritas com outras palavras. Só com texto (sem embeddings), a busca mede hit@5 0,97 e MRR 0,91; o teste falha abaixo de 0,93 e 0,85.

## Métricas do painel de curadoria

- Taxa de duplicatas barradas na entrada
- Percentual de itens com origem completa
- Itens em `needs_review` e a idade média da fila
- `useful_count` por item e por tipo
- Custo de LLM por semana com consolidação e curadoria
