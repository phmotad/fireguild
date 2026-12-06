# 10: Decisões

## Tomadas

| # | Decisão | Escolha | Motivo | Data |
|---|---|---|---|---|
| D1 | Nome do projeto | **FireGuild** | Uma guilda reúne artesãos que compartilham ofício (skills) e saber (memória). O nome segue a família Fire\* do autor. No GitHub havia só 1 repositório vazio com esse nome em 06/12/2026. *Pendente: checar domínio, pacotes e marca registrada antes do primeiro commit público* | 06/12/2026 |
| D2 | Licença | **MIT** | A mais simples e permissiva, para máxima adoção. Por ser permissiva, qualquer um pode oferecer o projeto como serviço, e um modelo comercial terá de vir de hospedagem, recursos de empresa ou implantação. A MIT não tem cláusula explícita de patentes, ao contrário da Apache 2.0 | 06/12/2026 |
| D3 | Idioma | **Código e documentação em inglês, com README também em pt-BR** | Alcance open source global, sem perder o público brasileiro. Esta spec continua em pt-BR como documento de trabalho e será traduzida antes de o repositório ser aberto | 06/12/2026 |
| D4 | Linguagem do servidor | **Go** | Binário único, SDK oficial de MCP em Go e experiência do autor. O sandbox do Code Mode é um processo separado, então a linguagem do servidor não o limita | 06/12/2026 |

## Em aberto

| # | Decisão | Opções | Recomendação atual | Decide até |
|---|---|---|---|---|
| D5 | Fonte da verdade da memória semântica | Postgres (com exportação em markdown) ou markdown em git (com Postgres como índice) | **Postgres** com versões e exportação: escritas concorrentes de vários agentes e permissões por linha ficam mais simples. As skills continuam em git | v0.2 |
| D6 | Modelo de embedding padrão | Local (ONNX, multilíngue pequeno) ou API | **Local multilíngue** como padrão, para funcionar sem chave. API configurável | v0.2 |
| D7 | Runtime do sandbox do Code Mode | workerd, Deno, isolates V8, container com gVisor | Avaliar com um protótipo: segurança, tempo de partida, memória por execução e facilidade de self-host | v0.4 |
| D8 | Primeiro tracker | Azure Boards, Linear, Jira, GitHub Issues | Azure Boards e Linear | v0.5 |
| D9 | Referência visual do painel | O autor citou uma ferramenta chamada "work", ainda não identificada. Referências conhecidas: Cline Kanban, Vibe Kanban, Agent Kanban | Identificar a ferramenta e estudar antes de desenhar as telas | v0.5 |
| D10 | Suporte da extensão Skills nos clientes | Ver a matriz de clientes do MCP na época da implementação | Manter as ferramentas alternativas até a extensão ser suportada pelos clientes principais | contínuo |
| D11 | Separação de propriedade intelectual | — | Projeto pessoal: desenvolver em horário, equipamento e contas próprios, sem código ou dados de empregadores ou clientes. Revisar o contrato de trabalho | antes do primeiro commit público |
| D12 | Banco do cadastro na v0.1 | SQLite embutido ou Postgres desde já | **SQLite** na v0.1, atrás de uma interface de store: binário único, zero operação e testes sem Docker. Na v0.2 a memória exige Postgres (pgvector, BM25), e o cadastro passa para o mesmo banco; o SQLite fica para desenvolvimento e testes | v0.2 |
