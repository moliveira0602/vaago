# Registo de Decisões Arquiteturais (ADR)

## ADR-001: Monólito Modular Go + River Queue sobre PostgreSQL
- **Decisão**: Utilizar Go (`chi`, `pgx/v5`, `riverqueue/river`) com PostgreSQL 16 como única base de dados e motor de fila.
- **Motivo**: Garante atomicidade transacional entre a criação de uma marcação e o agendamento dos respetivos jobs de notificação, eliminando Redis e infraestruturas separadas de filas no MVP.

## ADR-002: Ausência de Proposta Visual Anexada
- **Contexto**: O Prompt Mestre referencia uma proposta visual anexada, que não foi fornecida em ficheiro no início da sessão.
- **Decisão**: Seguir integralmente a especificação visual da Secção 6 e Secção 7 do Prompt Mestre (paleta `#124D40` / `#F7F7F5`, tipografia Apple/Inter, botões 48–56px, bottom sheets, fluxo de 6 ecrãs), mantendo todos os tokens isolados em `packages/design-tokens` para ajuste imediato caso a referência gráfica seja adicionada posteriormente.

## ADR-003: Identidade Comercial Centralizada
- **Decisão**: Utilizar o identificador técnico interno `vaggo` apenas no workspace/pacotes, centralizando o nome público, domínio e logótipo em `packages/config` para substituição sem refatoração quando o nome comercial definitivo for escolhido.

## ADR-004: Constraint de Exclusão Temporal no PostgreSQL
- **Decisão**: Utilizar `tstzrange` + `EXCLUDE USING gist` na tabela `bookings` como última linha de defesa contra reservas concorrentes no mesmo intervalo de tempo para o mesmo profissional.

## ADR-005: Separação Estrita entre Migrations e Seeds
- **Decisão**: Manter `backend/migrations/` apenas com DDL versionado e colocar dados de demonstração exclusivamente em `backend/seeds/` para nunca contaminar ambientes de produção.

## ADR-006: Buffers Históricos de Reservas
- **Decisão**: Guardar os buffers anterior e posterior em `booking_services` no momento da criação e calcular a ocupação a partir destes valores históricos.
- **Motivo**: Uma alteração posterior ao catálogo não pode libertar ou alargar retroativamente os intervalos ocupados de reservas já confirmadas.
