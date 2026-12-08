# Versões e contrato público

A partir da 1.0.0, o FireGuild segue [versionamento semântico](https://semver.org/lang/pt-BR/): `MAIOR.MENOR.CORREÇÃO`.

- **CORREÇÃO** (1.0.1): conserta um defeito sem mudar o contrato.
- **MENOR** (1.1.0): acrescenta algo compatível, como uma ferramenta, um campo opcional, um comando, uma flag ou uma chave de configuração. Também pode marcar algo como depreciado.
- **MAIOR** (2.0.0): é a única que pode quebrar o contrato: tirar ou renomear algo, ou mudar o que um campo aceita ou devolve.

Antes da 1.0 (as versões 0.x), qualquer versão podia quebrar. Daqui em diante, o que está abaixo vale para toda a 1.x.

## O que é o contrato

É tudo o que um agente, um script ou quem opera o hub usa de fora. Uma versão menor ou de correção não quebra nada disso.

| Parte | O que fica estável | Onde está congelado |
|---|---|---|
| Ferramentas MCP | Os nomes; os esquemas dos argumentos (campos, tipos, obrigatórios, valores aceitos); os esquemas dos resultados (campos, tipos, o que sempre vem) | `internal/server/testdata/contract/tools.json` |
| Hooks | `POST /hooks/{client}` e os eventos aceitos (`SessionStart`, `UserPromptSubmit`, `PostToolUse`, `PreCompact`, `SessionEnd`) | `internal/server/testdata/contract/hook_events.json` |
| Webhooks de git | `POST /webhooks/{org}/{provider}` e os provedores (`github`, `gitlab`, `azure`) | `internal/server/testdata/contract/webhook_providers.json` |
| Endpoints HTTP | `/mcp`, `/healthz`, `/readyz`, `/metrics` (os nomes e rótulos das métricas também), OAuth (`/oauth/*`, `/.well-known/*`), convites (`/invite/{code}`) e o documento do cliente dos conectores | `internal/server/testdata/contract/routes.json` e `metrics.json` |
| CLI | Os comandos (`fireguild users add`…) e as flags | `cmd/fireguild/testdata/contract/commands.json` e `flags.json` |
| Configuração | As chaves do `fireguild.yaml` e seus tipos; as variáveis `FIREGUILD_*` | `internal/config/testdata/contract/config.json` e `env.json` |
| Arquivos | O formato do backup e o do export (campo `format` do `manifest.json`): uma 1.x restaura o backup de qualquer 1.x anterior | `backup.Format`, `datarights.Format` |

Num resultado de ferramenta, um campo pode passar a vir **a mais** numa versão menor. Quem consome deve ignorar campos que não conhece. Pela mesma regra, uma lista de valores possíveis (`enum`) de um argumento pode crescer, mas não a de um resultado: um agente que trata `status` com três valores não pode receber um quarto sem aviso.

### O que não é contrato

- O painel: páginas, HTML, CSS e as rotas `/panel/*`. Elas mudam quando a tela melhora. Para automatizar, use a CLI ou as ferramentas MCP.
- Os pacotes Go em `internal/`. O FireGuild não é uma biblioteca.
- O esquema do Postgres. Ele muda pelas migrações, que o `serve` aplica com backup antes (`fireguild migrate -check` mostra o que vai rodar). Não escreva no banco por fora.
- Os textos: descrições de ferramentas, mensagens de erro e as frases que a CLI imprime. Já os comandos que imprimem JSON (`users list`, `cards show`…) seguem a regra dos resultados: só ganham campos. Essa parte ainda não tem teste que a congele.
- O comando `fireguild sandbox`, que o próprio hub usa no Code Mode.
- Os conectores: as ferramentas `conector__ferramenta` vêm de servidores de terceiros e mudam com eles.

## Depreciação

Para tirar ou mudar de forma incompatível algo do contrato:

1. Numa versão **menor**, marque como depreciado e ofereça o caminho novo junto:
   - na seção `Deprecated` do [CHANGELOG](../CHANGELOG.md), dizendo o que usar no lugar;
   - na descrição da ferramenta, começando por `Deprecated:` e o substituto, para o agente ler;
   - na ajuda e na saída de erro da CLI, para comandos e flags;
   - no log do `serve` ao carregar, para chaves de configuração.
2. Deixe funcionando por pelo menos **uma versão menor e seis meses**, o que for mais longo.
3. Tire só numa versão **maior**, na seção `Removed` do CHANGELOG.

Uma falha de segurança pode encurtar esse prazo. Nesse caso a nota de segurança explica o motivo ([SECURITY.md](../SECURITY.md)).

## Os testes de contrato

Os testes `TestContract*` comparam o contrato de agora com o congelado em `testdata/contract/` e falham se algo quebrar: uma ferramenta, comando, flag, chave ou rota que sumiu; um campo obrigatório novo num argumento; um campo que deixou de vir num resultado; um tipo que mudou; um valor a menos aceito ou a mais devolvido.

```sh
go test ./... -run Contract
```

Depois de uma mudança **compatível**, como uma ferramenta, um campo opcional ou um comando novos, atualize os arquivos congelados e inclua-os no mesmo commit:

```sh
go test ./internal/server ./internal/config ./cmd/fireguild -run Contract -update
```

O `-update` grava qualquer coisa, inclusive uma quebra. Por isso a revisão do diff em `testdata/contract/` faz parte da revisão do PR. Remover algo ali só vale numa versão maior, depois da depreciação.
