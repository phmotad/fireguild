# 10: Decisões

## Tomadas

| # | Decisão | Escolha | Motivo | Data |
|---|---|---|---|---|
| D1 | Nome do projeto | **FireGuild** | Uma guilda reúne artesãos que compartilham ofício (skills) e saber (memória). O nome segue a família Fire\* do autor. No GitHub havia só 1 repositório vazio com esse nome em 06/12/2026. *Pendente: checar domínio, pacotes e marca registrada antes do primeiro commit público* | 06/12/2026 |
| D2 | Licença | **MIT** | A mais simples e permissiva, para máxima adoção. Por ser permissiva, qualquer um pode oferecer o projeto como serviço, e um modelo comercial terá de vir de hospedagem, recursos de empresa ou implantação. A MIT não tem cláusula explícita de patentes, ao contrário da Apache 2.0 | 06/12/2026 |
| D3 | Idioma | **Código e documentação em inglês, com README também em pt-BR** | Alcance open source global, sem perder o público brasileiro. Esta spec continua em pt-BR como documento de trabalho e será traduzida antes de o repositório ser aberto | 06/12/2026 |
| D4 | Linguagem do servidor | **Go** | Binário único, SDK oficial de MCP em Go e experiência do autor. O sandbox do Code Mode é um processo separado, então a linguagem do servidor não o limita | 06/12/2026 |
| D5 | Banco e fonte da verdade da memória | **Postgres** para tudo: cadastro, memória (com versões e exportação em markdown) e índices. As skills continuam em git | Escritas concorrentes de vários agentes, permissões por linha, `pgvector` e busca textual no mesmo banco, com transações | 06/12/2026 |
| D6 | Modelo de embedding | **Por API**, compatível com a API de embeddings da OpenAI (`base_url`, `model` e a variável com a chave configuráveis), o que cobre OpenAI, Azure OpenAI, Ollama, vLLM e similares | Hub leve, sem modelo no processo nem dependência de ONNX. Quem não quer mandar texto para fora aponta para um servidor local (Ollama). Trocar de modelo exige reindexar, registrado por item | 06/12/2026 |
| D12 | Banco do cadastro | **Postgres desde a v0.2**, o SQLite da v0.1 sai | Um banco só para operar e fazer backup (`pg_dump`). Os testes rodam num Postgres real (um banco novo por teste), sem dublês. Não há migração do SQLite: a v0.1 não teve instalações públicas | 06/12/2026 |
| D13 | Modelos de linguagem | **Provedores e modelos por organização**, definidos por owner e admin no painel (Modelos) ou na CLI (`fireguild llm`). Dois protocolos cobrem o mercado: o de chat da OpenAI (OpenAI, Gemini, OpenRouter, Ollama, vLLM, LM Studio, Azure) e o Messages da Anthropic (Claude). Cada tarefa (`summarize`, `extract`, `contradictions`) tem até 5 modelos em ordem, e o próximo responde quando um falha. Chaves guardadas seladas (AES-256-GCM) com `FIREGUILD_SECRET_KEY`, fora do banco. Orçamento mensal por organização, opção "só local" e embeddings próprios por organização. O `llm:` do arquivo de configuração é o padrão do servidor, compartilhado | Times diferentes têm contratos, custos e regras de privacidade diferentes: quem paga e quem responde pelos dados escolhe. Sem SDKs: dois clientes HTTP pequenos. Modelos abertos (Llama, Qwen) rodam no Ollama do próprio servidor, e o texto não sai dele | 07/12/2026 |
| D11 | Separação de propriedade intelectual | **Resolvida: projeto pessoal**, sem relação com o trabalho do autor, desenvolvido fora do horário de trabalho, com equipamento e contas próprios e sem código ou dados de empregadores ou clientes | Confirmado pelo autor; nada impede abrir o repositório | 07/12/2026 |

## Em aberto

| # | Decisão | Opções | Recomendação atual | Decide até |
|---|---|---|---|---|
| D7 | Runtime do sandbox do Code Mode | workerd, Deno, isolates V8, container com gVisor | Avaliar com um protótipo: segurança, tempo de partida, memória por execução e facilidade de self-host | v0.4 |
| D8 | Primeiro tracker | Azure Boards, Linear, Jira, GitHub Issues | Azure Boards e Linear | v0.5 |
| D9 | Referência visual do painel | O autor citou uma ferramenta chamada "work", ainda não identificada. Referências conhecidas: Cline Kanban, Vibe Kanban, Agent Kanban | Identificar a ferramenta e estudar antes de desenhar as telas | v0.5 |
| D10 | Suporte da extensão Skills nos clientes | Ver a matriz de clientes do MCP na época da implementação | Manter as ferramentas alternativas até a extensão ser suportada pelos clientes principais | contínuo |
