# Por que o FireGuild existe

## O cenário

Em 2026, quase todo time de software trabalha com agentes: Claude Code, Cursor e Codex no editor, e agentes pessoais como o Hermes fora dele. Cada pessoa tem o seu, configurado do seu jeito, na sua máquina.

Para uma pessoa sozinha, isso funciona muito bem. Para um **time**, aparecem problemas que nenhum desses agentes resolve, porque todos foram feitos para uma pessoa:

| Problema | Como aparece no dia a dia |
|---|---|
| **Skills espalhadas** | A skill de "como fazemos deploy" está em cinco versões, uma em cada máquina. A pessoa nova não tem nenhuma. Quando o processo muda, ninguém sabe quem atualizar. |
| **Memória isolada** | O agente da Ana descobre na terça que o serviço de pagamentos precisa de um header específico. Na quarta, o agente do Bruno erra a mesma coisa. O que um agente aprende morre na sessão ou na máquina de uma pessoa. |
| **Decisões que se perdem** | "Por que usamos fila aqui e não chamada direta?" A decisão foi tomada numa sessão de agente há dois meses. Não está em lugar nenhum. |
| **Integrações duplicadas** | Cada pessoa configura seus próprios MCPs, com suas próprias credenciais, sem auditoria. Quem saiu do time ainda tem um token por aí. |
| **Custo e privacidade sem controle** | Cada um usa o modelo que quer, com a chave que tem, mandando o código para onde for. A empresa não sabe quanto gasta nem para onde o texto vai. |

## O que o FireGuild é

Um **servidor que o próprio time hospeda** e que todos os agentes do time usam por um único endereço MCP. Ele guarda o que deveria ser do time, e não de cada máquina:

1. **Hub de skills.** As skills do time ficam num repositório git, em camadas (organização → time → projeto → pessoa). Todo agente conectado recebe a versão certa. Agentes podem *propor* skills novas, e a publicação passa por revisão humana, como um pull request.
2. **Memória do time.** Decisões, armadilhas ("gotchas"), regras e fatos que os agentes registram ficam no hub, com origem, versões e curadoria. No início de cada sessão, o agente recebe o contexto do projeto: o que o time já sabe. A busca combina texto, vetores e um grafo leve.
3. **Um endpoint, com login.** Cada pessoa entra com a própria conta (OAuth 2.1, o agente abre o navegador no primeiro uso). Papéis, projetos, tokens com escopo e validade, e auditoria de tudo o que é administrativo.
4. **Modelos sob controle.** Os resumos e a extração de conhecimento usam os provedores e modelos que a organização escolhe: OpenAI, Claude, Gemini, OpenRouter ou modelos abertos (Llama, Qwen) rodando no próprio servidor com Ollama. Com orçamento mensal, custo por chamada e a opção de nunca mandar texto para fora.
5. **Painel.** Catálogo de skills, fila de propostas, memória com busca e curadoria, projetos, membros, tokens, modelos e auditoria.

## O que ele resolve, na prática

- **A pessoa nova é produtiva no primeiro dia.** Ela roda `fireguild setup`, faz login, e o agente dela já conhece as skills, as decisões e as armadilhas do projeto.
- **O erro não se repete.** O que um agente descobre e registra aparece para o agente de outra pessoa no dia seguinte (é o critério de pronto da v0.2, testado).
- **As skills têm dono e histórico.** Mudança de skill é uma proposta revisada, com digest e auditoria, e não um arquivo copiado no Slack.
- **Saber é medido.** Um conjunto de referência (perguntas reais e os itens que deveriam responder) mede a qualidade da busca a cada mudança (hit@5 e MRR).
- **Os dados ficam com o time.** Tudo roda no seu servidor. Segredos são mascarados antes de gravar e antes de qualquer chamada a um modelo. Backup e restauração de tudo com um comando. Sem lock-in: skills em git, memória exportável.

## Para quem é

- Times que já usam agentes de código e querem que eles trabalhem **como time**.
- Empresas que precisam saber para onde o código e o texto vão (LGPD, contratos com clientes) e querem rodar modelos locais.
- Quem já tem um repositório de skills ou de prompts e quer distribuí-lo com revisão, em vez de cópia.

## O que ele não é

- **Não é um agente.** O FireGuild não escreve código. Ele serve os agentes que você já usa.
- **Não é um serviço de terceiros.** Você hospeda. O projeto é open source (MIT) e não depende de nenhuma conta externa para funcionar.
- **Não substitui o seu tracker nem o seu git.** Ele se liga a eles: skills num repositório (GitHub, GitLab ou Azure Repos, com PRs), e, nas próximas versões, cards e PRs ligados às sessões dos agentes.

## Por que foi feito assim

| Escolha | Motivo |
|---|---|
| **Self-hosted, um `docker compose up`** | O conhecimento do time é sensível. Ele deve morar numa máquina que o time controla. |
| **MCP** | É o protocolo que todos os agentes principais já falam. Nenhum plugin por cliente. |
| **Go, binário único** | Leve (uma VPS de 2 vCPU e 4 GB atende um time pequeno), fácil de operar, sem runtime. |
| **Postgres + pgvector** | Um banco só para cadastro, memória, busca textual e vetorial. Um `pg_dump` faz o backup. |
| **Skills em git** | Revisão, histórico e merge já resolvidos, e integráveis ao forge que o time usa. |
| **Modelos por API, à escolha da organização** | Quem paga e quem responde pelos dados escolhe. Nenhum modelo dentro do processo. |
| **Revisão humana no que muda comportamento** | Uma skill dirige o que os agentes fazem. Publicar uma é decisão de gente, não de agente. |

A especificação completa, com arquitetura, modelo de ameaças e roadmap, está em [spec/](spec).

## Próximo passo

[Suba o seu em 10 minutos](self-host.md).
