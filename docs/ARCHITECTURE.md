# Arquitetura da Plataforma

## Visão Geral

A plataforma segue uma arquitetura de **monólito modular** em Go para o backend, acompanhada por um processo de **workers assíncronos** baseado em **River Queue** diretamente sobre **PostgreSQL**, e três aplicações **Next.js (App Router)** partilhando pacotes de UI, tokens de design, tipos e validações num monorepo `pnpm`.

```text
                    ┌──────────────────────────────┐
                    │   Caddy Reverse Proxy (TLS)  │
                    │  *.dominio.pt / app / admin  │
                    └───────┬──────────────┬───────┘
                            │              │
          ┌─────────────────▼──┐        ┌──▼──────────────────┐
          │   Next.js Apps     │        │     Go API (Chi)    │
          │ - apps/customer    │───────▶│  REST + SSE + Auth  │
          │ - apps/business    │        │  Multi-Tenant MW    │
          │ - apps/admin       │        └──────────┬──────────┘
          └────────────────────┘                   │
                                                   │ pgx/v5 (Transações)
                                        ┌──────────▼──────────┐
                                        │    PostgreSQL 16    │
                                        │  Dados + River Queue│
                                        └──────────▲──────────┘
                                                   │
                                        ┌──────────┴──────────┐
                                        │   Go River Worker   │
                                        │  Web Push (VAPID)   │
                                        │  Lembretes & Retries│
                                        └─────────────────────┘
```

## Princípios Arquiteturais

1. **Sem microserviços prematuros**: Um único binário de API (`backend/cmd/api`) e um binário de worker (`backend/cmd/worker`), ambos escaláveis horizontalmente.
2. **Sem Redis para filas**: O River Queue utiliza tabelas transacionais no PostgreSQL, garantindo que a criação da marcação e o agendamento dos lembretes acontecem na mesma transação ACID.
3. **Sem dependências proprietárias de notificações**: O motor Smart Push comunica diretamente com os endpoints Web Push dos fabricantes de browsers através do protocolo Web Push com encriptação de payload e autenticação VAPID.
4. **Identidade centralizada**: Nome comercial, domínio, logótipo e paleta base são centralizados em `packages/config` e sobrepostos por `tenant_branding` na base de dados.
5. **Isolamento multi-tenant**: Resolução de tenant no backend via subdomínio (`Host`) ou contexto autenticado, com `tenant_id` obrigatório em todas as entidades de negócio.

## Estrutura do Monorepo

- `apps/customer` — Customer PWA (marcações em <30s, sem conta obrigatória, Smart Install Assistant)
- `apps/business` — Barber Business PWA (agenda em tempo real, CRM, serviços, profissionais, horários)
- `apps/admin` — SaaS Superadmin (gestão de estabelecimentos, planos, flags, observabilidade)
- `packages/design-tokens` — Tokens CSS (Light/Dark) e preset Tailwind com validação WCAG 2.2 AA
- `packages/ui` — Primitivas mobile-first (touch targets >= 44px, bottom sheets, bottom nav, chips)
- `packages/config` — Configuração centralizada de marca, domínios, i18n (`pt-PT` padrão) e moedas
- `packages/types` — Contratos TypeScript partilhados
- `packages/validation` — Schemas Zod partilhados
- `backend/` — API Go (Chi), Workers (River), Migrations PostgreSQL e testes
- `infrastructure/` — Caddyfile, scripts PostgreSQL e Docker Compose
