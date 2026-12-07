# 08: Segurança e privacidade

O hub concentra skills, que dirigem o comportamento dos agentes, memória, que carrega o conhecimento do time, e credenciais de sistemas externos. Isso o torna um alvo valioso. Os controles abaixo são requisitos, não melhorias para depois.

## Ameaças e controles

| Ameaça | Exemplo | Controles |
|---|---|---|
| Skill maliciosa ou adulterada | Uma skill instrui o agente a enviar código para fora | Publicação por risco (03), revisão humana para `org`, scripts e `allowed-tools`, digests SHA-256, nova aprovação quando o digest muda, varredura na proposta |
| Envenenamento de memória | Um item falso faz o agente pular uma validação | Origem obrigatória, `draft` sem evidência fora da busca, curadoria, feedback, versões |
| Prompt injection por conteúdo externo | Um card ou comentário de PR com instruções para o agente | Conteúdo ingerido marcado como dado não confiável, sem execução automática a partir dele, ferramentas de escrita com aprovação |
| Vazamento entre organizações | Uma busca retorna item de outra organização | RLS no Postgres mais checagem na aplicação, testes automáticos de isolamento entre organizações no CI |
| Token roubado | Acesso a tudo que a pessoa vê | Tokens de curta duração, escopos mínimos, revogação no painel, sessões ativas listadas |
| Abuso do Code Mode | Código tenta acessar rede, disco ou outras organizações | Sandbox em processo separado (`fireguild sandbox`, goja), com ambiente e pasta vazios e nenhuma API de arquivo, rede ou processo; só RPC ao gateway com o escopo do usuário, conferida pelo hub; limites de tempo, memória, chamadas e saída; ferramentas com aprovação fora do código; código e chamadas registrados (04, D7) |
| Credencial de sistema externo exposta | Token do Azure DevOps em log | Cofre criptografado, sem credenciais em logs ou na memória, redação de segredos na ingestão |
| Webhook forjado | Alguém posta um "merge" falso para envenenar a memória | Segredo por organização e provedor, gerado pelo hub e guardado selado; assinatura HMAC (GitHub) ou segredo comparado em tempo constante (GitLab, Azure); 404 igual para organização inexistente; só repositórios ligados a um projeto viram memória; o texto do PR vai ao modelo marcado como dado, não instrução |
| Curadoria automática errada | O modelo funde ou contesta conhecimento correto | A curadoria só propõe: mesclas, regras e arquivar decisões esperam um curador; o que aplica sozinha (`needs_review`, arquivar fato sem uso) é registrado e reversível; itens privados nunca entram |
| Notas privadas expostas pela consolidação | O resumo do dia leva a nota de uma pessoa para o time | Lotes separados por quem pode ver; o que sai de material privado é um rascunho privado do dono, que só ele compartilha; a consolidação respeita "só local" e a redação das chamadas |
| Texto do time enviado a um LLM externo | Um resumo leva um segredo ou dado de cliente para o provedor | Redação antes de cada chamada (a mesma da ingestão), opção "só local" por organização (só Ollama ou servidor marcado como local), chaves seladas com `FIREGUILD_SECRET_KEY` e nunca em logs, auditoria ou na CLI (a chave vem de uma variável), orçamento mensal |
| Conector que muda depois de aprovado | Um servidor MCP troca a descrição de uma ferramenta por instruções para o agente | Ferramentas novas chegam desligadas; uma ferramenta ligada que muda de descrição, esquema ou anotações fica retida até alguém aprovar de novo; o agente vê só as ferramentas ligadas e concedidas a ele |
| Credencial da organização desviada | Um admin aponta o conector do time para um servidor dele | Só o `owner` define a credencial da organização ou muda o endereço e o header de um conector que tem uma; trocar o endereço exige informar a credencial de novo; redirecionamentos só na mesma origem; cada chamada registra que usou a credencial da organização |
| Conta de uma pessoa usada por outra | O agente de alguém chama o conector com o token de um colega | Contas guardadas por pessoa e conector, seladas com o nome dos dois; a sessão com o servidor é por pessoa; sem conta, a chamada falha com o link para conectar, nunca cai na credencial de outro |
| Documento OpenAPI que desvia chamadas | O documento de uma API passa a apontar `servers` ou um caminho para outro host, ou um argumento tenta sair do caminho | O endereço base é gravado no cadastro e o documento não o muda; mudar o caminho de uma operação retém a ferramenta; valores de caminho escapados, `.` e `..` recusados, URL final conferida contra o endereço base, redirecionamentos só na mesma origem; o documento é baixado sem credencial |
| Retorno de OAuth forjado ou roubado | Alguém faz a vítima concluir um login com o código do atacante, ou troca o servidor de autorização | `state` de uso único, preso a quem começou e válido por 10 minutos; PKCE S256 obrigatório; `iss` conferido; parâmetro `resource`; endereços só https (ou o host do conector); mudar o endereço apaga contas e cliente |
| Servidor MCP local como porta de entrada | Um servidor stdio com acesso a arquivos ou à rede é exposto sem controle, ou herda os segredos do hub | O hub nunca inicia processos; a ponte roda em container próprio, exige token (sem token só em loopback), não repassa variáveis `FIREGUILD_*`; o exemplo roda só leitura, sem capabilities e com a pasta montada só para leitura; as ferramentas passam pelas mesmas regras de aprovação e concessão |
| Agente que escreve sem a pessoa saber | Uma instrução injetada leva o agente a criar, apagar ou publicar algo num sistema externo | Ferramentas que podem escrever começam pedindo aprovação; a pessoa vê a ferramenta e os argumentos e aprova aquela chamada, uma vez, no cliente ou no painel; só ela decide os pedidos dela; o registro guarda quem aprovou e onde |
| Excesso de dados pessoais | Prompts com dados de clientes | Redação configurável, retenção de `events`, visibilidade de sessões escolhida por organização e projeto (`completo` por padrão, D14; `resumo` e `privado` à mão) |
| Adivinhar senhas no login | Um robô tenta senhas comuns para uma conta | Limite de tentativas por conta e por endereço, com espera crescente, registrado na auditoria (v1.0) |

## Requisitos

0. **Estado em 07/12/2026:** o isolamento entre organizações é feito pela aplicação e coberto por testes; o RLS entra na v1.0 (D16). Exportação e exclusão física sob pedido também entram na v1.0.
1. **Criptografia:** TLS em todo tráfego externo. Segredos de conectores criptografados em repouso, com chave fora do banco (variável de ambiente ou KMS).
2. **Auditoria:** imutável para quem é auditado. Registra login, chamadas do gateway, Code Mode, publicação de skills, decisões de curadoria e mudanças de política.
3. **Redação:** detectores de segredos (padrões de chaves conhecidas mais entropia) e de dados pessoais configuráveis (e-mail, CPF, telefone), aplicados **antes** de gravar.
4. **Retenção:** `events` brutos com retenção configurável (padrão de 90 dias), resumos guardados por mais tempo, e exclusão física sob pedido (LGPD e GDPR), registrada na auditoria.
5. **Exportação:** a organização exporta tudo (skills em git, memória em markdown e JSON). Sem lock-in.
6. **Divulgação de vulnerabilidades:** `SECURITY.md` com canal privado e prazo de resposta. *Ainda não existe: entra na fatia 1 da v1.0.*
7. **Dependências:** SBOM e varredura no CI, com releases assinadas.
