# 01: Visão e escopo

## Visão

Um time que trabalha com agentes precisa de **uma única fonte** de como se trabalha (skills), do que já se sabe (memória) e do que está acontecendo (painel). Essa fonte é acessível por um único endpoint MCP, por qualquer agente compatível.

## Público

| Público | O que ganha |
|---|---|
| Times de desenvolvimento de 3 a 50 pessoas usando agentes de código | Skills e memória padronizadas, revisão de PR com contexto |
| Líderes técnicos | Visibilidade do trabalho dos agentes, padrões aplicados de forma consistente |
| Usuários de agentes pessoais (Hermes, OpenClaw e outros clientes MCP) | Acesso às skills e à memória da organização pelo próprio agente |
| Consultorias e software houses | Um hub por cliente (multi-tenant), com os padrões da casa |

## Princípios

1. **Padrão aberto primeiro.** MCP, a extensão Skills, o formato Agent Skills (`SKILL.md`) e OAuth 2.1. Nada de integração proprietária por agente.
2. **Proposta, não publicação direta.** Agentes propõem skills e alterações de memória. A publicação segue política de risco e, quando preciso, revisão humana.
3. **Nada é apagado de verdade.** Tudo tem versão, e arquivar é reversível.
4. **Tudo tem origem.** Todo item de memória ou skill sabe quem criou, de onde veio e quando foi verificado.
5. **Camadas sem sobrescrita.** Organização → time → pessoa. A pessoa pode acrescentar, mas não pode desligar regras marcadas como obrigatórias.
6. **Sincronizar, não substituir.** O hub conecta ao tracker (Azure Boards, Linear, Jira, GitHub Issues) e ao git que o time já usa.
7. **Observar antes de orquestrar.** Até a v1, o hub mostra o que os agentes fazem. Ele não dispara nem controla agentes.
8. **Servidor do time, self-host fácil.** O hub roda numa VPS ou num servidor da organização, e o time conecta pela URL. Um `docker compose up` (hub e Postgres) sobe tudo, e o HTTPS fica por conta de um proxy reverso (Caddy ou Traefik). Nada precisa ser instalado na máquina de cada pessoa além da configuração MCP e dos hooks.

## Não-objetivos (até v1.0)

- Ser um tracker de cards ou um sistema de git.
- Ser um agente ou executar agentes de código. O hub serve os agentes, ele não é um deles.
- Ser uma IDE.
- Funcionar offline na máquina de cada pessoa. O hub é um serviço de rede, e quem precisar de memória local usa outra ferramenta.
- Indexar o código-fonte inteiro como RAG. O código é lido ao vivo pelos agentes, e a memória guarda conhecimento *sobre* o código (ver 05).

## Como saber que deu certo

| Medida | Meta da v1.0 |
|---|---|
| Tempo para um time novo ter skills e memória funcionando | Menos de 30 minutos |
| Skills duplicadas ou divergentes entre membros do time | Zero (uma fonte) |
| Acerto no conjunto de perguntas de referência da memória (ver 06) | Medido e crescente a cada versão |
| Itens de memória com origem rastreável | 100% |
| Clientes MCP testados | Claude Code, Cursor, Codex CLI, Hermes, um cliente genérico |
