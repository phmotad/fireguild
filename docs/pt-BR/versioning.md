# Versões e contrato público

A partir da 1.0.0, o FireGuild segue [versionamento semântico](https://semver.org/lang/pt-BR/): `MAIOR.MENOR.CORREÇÃO`.

- **CORREÇÃO** (1.0.1): conserta um defeito sem mudar o contrato.
- **MENOR** (1.1.0): acrescenta algo compatível, como uma ferramenta, um campo opcional, um comando, uma flag ou uma chave de configuração. Também pode marcar algo como obsoleto.
- **MAIOR** (2.0.0): a única que pode quebrar o contrato: remover ou renomear algo, ou mudar o que um campo aceita ou devolve.

Antes da 1.0 (as versões 0.x), qualquer versão podia quebrar. Daqui para a frente, o que está abaixo vale para toda a 1.x.

## O que é o contrato

Tudo o que um agente, um script ou quem opera usa por fora. Uma versão menor ou de correção não quebra nada disso.

| Parte | O que fica estável | Onde está congelado |
|---|---|---|
| Ferramentas MCP | Nomes; esquemas dos argumentos (campos, tipos, obrigatórios, valores aceitos); esquemas dos resultados (campos, tipos, o que sempre vem) | `internal/server/testdata/contract/tools.json` |
| Hooks | `POST /hooks/{client}` e os eventos aceitos (`SessionStart`, `UserPromptSubmit`, `PostToolUse`, `PreCompact`, `SessionEnd`) | `internal/server/testdata/contract/hook_events.json` |
| Webhooks de git | `POST /webhooks/{org}/{provider}` e os provedores (`github`, `gitlab`, `azure`) | `internal/server/testdata/contract/webhook_providers.json` |
| Endpoints HTTP | `/mcp`, `/healthz`, `/readyz`, `/metrics` (inclusive nomes e labels das métricas), OAuth (`/oauth/*`, `/.well-known/*`), convites (`/invite/{code}`) e o documento de cliente dos conectores | `internal/server/testdata/contract/routes.json` e `metrics.json` |
| CLI | Comandos (`fireguild users add`…) e flags | `cmd/fireguild/testdata/contract/commands.json` e `flags.json` |
| Configuração | As chaves do `fireguild.yaml` e seus tipos; as variáveis `FIREGUILD_*` | `internal/config/testdata/contract/config.json` e `env.json` |
| Arquivos | Os formatos de backup e de exportação (o campo `format` do `manifest.json`): uma 1.x restaura o backup de qualquer 1.x anterior | `backup.Format`, `datarights.Format` |
| Chart Helm | Os valores documentados em `values.yaml` | Revisado à mão |

No resultado de uma ferramenta, um campo **a mais** pode começar a vir numa versão menor. Quem consome deve ignorar campos que não conhece. Pela mesma regra, a lista de valores possíveis (`enum`) de um argumento pode crescer, mas a de um resultado não: um agente que trata `status` com três valores não pode receber um quarto sem aviso.

### O que não é contrato

- O painel: páginas, HTML, CSS e as rotas `/panel/*`. Eles mudam conforme as telas melhoram. Para automatizar, use a CLI ou as ferramentas MCP.
- Os pacotes Go em `internal/`. O FireGuild não é uma biblioteca.
- O esquema do Postgres. Ele muda pelas migrações, que o `serve` aplica depois de um backup (`fireguild migrate -check` mostra o que vai rodar). Não escreva no banco por fora.
- Os textos, em qualquer idioma: descrições de ferramentas, mensagens de erro e as frases que a CLI imprime (`FIREGUILD_LANG` os muda, nunca a saída que scripts leem). Já os comandos que imprimem JSON (`users list`, `cards show`…) seguem a regra dos resultados: só ganham campos. Essa parte ainda não tem teste que a congele.
- O comando `fireguild sandbox`, que o próprio hub usa no Code Mode.
- Os conectores: as ferramentas `conector__ferramenta` vêm de servidores de terceiros e mudam com eles.

## Obsolescência

Para remover ou mudar de forma incompatível algo do contrato:

1. Numa versão **menor**, marque como obsoleto e ofereça o caminho novo ao lado:
   - na seção `Deprecated` do [CHANGELOG](../../CHANGELOG.md), dizendo o que usar no lugar;
   - na descrição da ferramenta, começando com `Deprecated:` e o substituto, para o agente ler;
   - na ajuda e nos erros da CLI, para comandos e flags;
   - no log do `serve` ao carregar, para chaves de configuração.
2. Mantenha funcionando por pelo menos **uma versão menor e seis meses**, o que for mais longo.
3. Remova só numa versão **maior**, na seção `Removed` do CHANGELOG.

Uma falha de segurança pode encurtar esse prazo. Nesse caso, a nota de segurança explica o porquê ([SECURITY.md](../../SECURITY.md)).

## Testes de contrato

Os testes `TestContract*` comparam o contrato atual com o congelado em `testdata/contract/` e falham se algo quebra: uma ferramenta, comando, flag, chave ou rota que sumiu; um campo obrigatório novo num argumento; um campo de resultado que deixou de vir; um tipo mudado; um valor aceito a menos ou um valor devolvido a mais.

```sh
go test ./... -run Contract
```

Depois de uma mudança **compatível**, como uma ferramenta, um campo opcional ou um comando novos, atualize os arquivos congelados e inclua-os no mesmo commit:

```sh
go test ./internal/server ./internal/config ./cmd/fireguild -run Contract -update
```

O `-update` grava qualquer coisa, inclusive uma quebra. Por isso revisar o diff em `testdata/contract/` faz parte da revisão do PR. Remover algo ali só vale numa versão maior, depois da obsolescência.
