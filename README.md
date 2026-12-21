# Plataforma Inteligente de Marcações e Gestão de Barbearias

Plataforma SaaS multi-tenant para marcações rápidas (<30s) sem conta obrigatória, gestão operacional de barbearias e notificações Web Push próprias com fila durável River sobre PostgreSQL.

## Ecossistema

- **`apps/customer`** — Customer PWA (porta `3000`)
- **`apps/business`** — Barber Business PWA (porta `3001`)
- **`apps/admin`** — SaaS Superadmin (porta `3002`)
- **`backend/`** — API Go (Chi + pgx + River) na porta `8080` + Worker River
- **`packages/`** — Design tokens, UI mobile-first, tipos, validações Zod e configuração centralizada

## Arranque Rápido (Infraestrutura + Backend)

1. Copiar variáveis de ambiente:
   ```bash
   cp .env.example .env
   ```
2. Subir PostgreSQL, MinIO, API Go, Worker e Caddy:
   ```bash
   docker compose up -d
   ```
3. Aplicar dados de demonstração (apenas desenvolvimento):
   ```bash
   psql "$DATABASE_URL" -f backend/seeds/001_dev_seed.sql
   docker compose restart api
   ```
4. Instalar dependências frontend e iniciar as apps:
   ```bash
   pnpm install
   pnpm dev:customer
   pnpm dev:business
   pnpm dev:admin
   ```

As apps web usam a API em `http://localhost:8080` por padrão. Se uma app Next.js correr dentro de um container Docker separado, definir `API_INTERNAL_URL=http://host.docker.internal:8080` (ou `http://api:8080` na rede do Compose) e reconstruir a app após alterar o código. Um container antigo que ainda aponte para `8081` mostra "Estabelecimento indisponível" na Customer PWA.

## Acesso dos barbeiros

A área profissional abre em `http://localhost:3001`. Cada barbeiro entra com uma conta própria, vê apenas a sua agenda e pode registar a chegada, iniciar ou concluir atendimentos e assinalar faltas. A gestão vê a agenda completa e, em **Mais → Gerir acesso dos barbeiros**, pode criar uma conta para cada profissional ainda sem acesso. Em **Mais → Alterar palavra-passe**, cada utilizador pode trocar a sua palavra-passe; as outras sessões são encerradas.

A gestão também pode criar e editar profissionais em **Mais → Gerir acesso dos barbeiros**, definir o expediente, as pausas e as ausências em **Mais → Horários da equipa**, e gerir preços, duração e profissionais associados em **Serviços**. O cliente pode escolher outro horário em **Gerir marcação** na Customer PWA, dentro do prazo configurado pelo estabelecimento.

No ambiente de desenvolvimento, os dois profissionais de demonstração são criados pela API ao arrancar: `joao@barbearia-central.localhost` e `tiago@barbearia-central.localhost`, ambos com palavra-passe inicial `Barbeiro2026!`. A conta da gestão é `owner@barbearia-central.localhost`, com `Barbearia2026!`. Estas credenciais são exclusivas do ambiente local; altere a palavra-passe após o primeiro acesso.

## Consola Superadmin

A consola abre em `http://localhost:3002` e só aceita contas com `is_superadmin`. Em desenvolvimento, a conta `owner@barbearia-central.localhost` (`Barbearia2026!`) é superadmin; em produção, crie a conta diretamente na base de dados e use uma palavra-passe própria.

## Testes PostgreSQL

Executar `sh backend/scripts/test-integration.sh` para criar uma base temporária `vaggo_it_*`, aplicar todas as migrations, testar reservas, isolamento entre estabelecimentos e permissões individuais dos barbeiros, e apagar a base no fim. O script requer Docker e `.env`; não altera a base principal da aplicação.

## Documentação

Consultar [`docs/`](./docs/) para arquitetura, design system, modelo de dados, segurança, multi-tenancy, decisões e roadmap. O estado atual e as lacunas verificadas estão em [`docs/REVISAO_TECNICA_2026-12-15.md`](./docs/REVISAO_TECNICA_2026-12-15.md).
