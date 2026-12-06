# FireGuild

**Um endpoint MCP por organização: skills padronizadas, memória compartilhada e o trabalho dos agentes visível para o time.**

Projeto open source pessoal. Ele não pertence a nenhuma empresa nem é derivado de produto de empresa.

> Estado: especificação (rascunho de 06/12/2026). Ainda não há código. Licença: [MIT](LICENSE). Servidor em Go.
>
> Esta especificação está em português, como documento de trabalho. O código e a documentação pública serão em inglês, com README também em pt-BR (ver D3).

## Problema

Times que usam agentes de código (Claude Code, Cursor, Codex) e agentes pessoais (Hermes, OpenClaw) esbarram em quatro problemas:

- **Skills espalhadas.** Cada pessoa tem uma cópia na própria máquina, com versões diferentes. Ninguém sabe qual é a correta.
- **Memória isolada.** O que um agente aprende fica na sessão ou na máquina de uma pessoa. O agente do colega repete o mesmo erro no dia seguinte.
- **Integrações duplicadas.** Cada pessoa configura seus próprios MCPs, com credenciais próprias e sem auditoria.
- **Trabalho invisível.** O time não vê o que os agentes estão fazendo, em qual card, com qual resultado.

## Proposta

Um servidor que a organização hospeda (self-host) ou contrata como serviço:

1. **Hub de skills.** Serve as skills por MCP, pela extensão oficial Skills e por ferramentas, para clientes que ainda não a suportam. Agentes podem *propor* skills, e a publicação passa por revisão.
2. **Memória do time.** Memória de trabalho de curto prazo e memória de longo prazo com busca híbrida (BM25 + vetor + RRF, mais grafo leve). Tem consolidação automática e curadoria com revisão humana.
3. **Gateway.** Um único endpoint MCP com OAuth 2.1, que agrega os conectores da organização. Code Mode é opcional, rodando em sandbox.
4. **Painel do time.** Cards do tracker existente ligados a branches, PRs e sessões de agentes, com histórico, memória usada e custo.

## Documentos da especificação

| # | Documento | Assunto |
|---|---|---|
| 01 | [Visão e escopo](docs/spec/01-visao-e-escopo.md) | Problema, princípios, público, não-objetivos |
| 02 | [Arquitetura](docs/spec/02-arquitetura.md) | Componentes, fluxos, stack |
| 03 | [Hub de skills](docs/spec/03-hub-de-skills.md) | Extensão Skills do MCP, propostas, camadas, onboarding |
| 04 | [Gateway, auth e Code Mode](docs/spec/04-gateway-auth-code-mode.md) | OAuth 2.1, multi-tenant, conectores, sandbox |
| 05 | [Memória](docs/spec/05-memoria.md) | Camadas, modelo de dados, ingestão, busca híbrida |
| 06 | [Curadoria](docs/spec/06-curadoria.md) | Portão de gravação, ciclo de vida, agente curador, fila de revisão |
| 07 | [Painel do time](docs/spec/07-painel-do-time.md) | Board, sessões, privacidade |
| 08 | [Segurança e privacidade](docs/spec/08-seguranca-e-privacidade.md) | Modelo de ameaças e controles |
| 09 | [Roadmap](docs/spec/09-roadmap.md) | Versões v0.1 a v1.0 e critérios de pronto |
| 10 | [Decisões em aberto](docs/spec/10-decisoes-em-aberto.md) | O que ainda precisa ser decidido |

## Onde roda

O FireGuild é um **servidor**. A organização sobe numa VPS ou num servidor próprio (`docker compose up`: hub + Postgres), e o time inteiro conecta pela URL dele. Cada pessoa autentica com a própria conta, e todos os agentes falam com o mesmo endpoint.

## Memória completa no próprio hub

O hub guarda as três camadas de memória no servidor: a de trabalho (curto prazo, por pessoa), a episódica e a semântica (longo prazo, do time). Ele não depende de nenhum motor de memória local. Ver [05-memoria.md](docs/spec/05-memoria.md).

O [FireMemory](https://github.com/phmotad/firememory), do mesmo autor, é um projeto separado e independente: uma memória local de uma pessoa, guardada em arquivo `.fbrain`.

## Rodando a v0.1 (fatia 1: hub de skills)

O que já funciona: um endpoint MCP por organização (`/mcp`, Streamable HTTP), skills em camadas org → time → pessoa guardadas num repositório git, busca BM25, propostas de skill feitas pelos próprios agentes (cada uma vira um branch; aprovação faz merge) e log de auditoria. Login nesta fatia é por token estático; OAuth 2.1, Postgres, memória e painel vêm nas próximas.

```sh
go build -o fireguild ./cmd/fireguild
./fireguild token new              # repita por pessoa; o token vai pra ela, o sha256 vai pro config
cp examples/fireguild.yaml fireguild.yaml   # preencha os token_sha256 (ou use as variáveis de ambiente)
./fireguild serve -config fireguild.yaml
```

Conecte o agente em `http://<host>:8080/mcp` com o header `Authorization: Bearer <token>`. Ferramentas expostas:

| Ferramenta | Faz |
|---|---|
| `skills_list` | Lista as skills que valem pra você, já resolvidas entre org, time e pessoal |
| `skills_search` | Acha as skills mais relevantes pra uma tarefa |
| `skills_read` | Lê um arquivo de skill pela URI `skill://`; no `SKILL.md` devolve o manifesto |
| `skills_propose` | Propõe skill nova ou nova versão; baixo risco na sua camada pessoal publica na hora |
| `skills_proposals` | Suas propostas e as que você pode revisar |

Aprovar e rejeitar é só pelo CLI nesta fatia, de propósito, pra nenhum agente aprovar a própria proposta:

```sh
./fireguild proposals list    -org acme
./fireguild proposals approve -org acme -id <id>
./fireguild proposals reject  -org acme -id <id> -note "motivo"
```

Skills de partida estão em [examples/skills](examples/skills). Para deploy numa VPS com TLS automático, veja [deploy/](deploy) (Caddy + FireGuild via `docker compose`).
