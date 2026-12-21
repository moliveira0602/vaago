# Modelo de Dados (PostgreSQL)

## Estratégia

- **PostgreSQL 16** com extensões `pgcrypto` (UUIDs `gen_random_uuid()`) e `btree_gist` (constraints de exclusão temporal).
- Todas as datas/horas persistidas em `timestamptz` (UTC na base de dados, convertidas para o `timezone` do estabelecimento na camada de aplicação/apresentação).
- Intervalos de marcação modelados com `tstzrange` (`[starts_at, ends_at)`) e protegidos por `EXCLUDE USING gist (tenant_id WITH =, professional_id WITH =, time_range WITH &&) WHERE (status NOT IN ('cancelled', 'no_show'))`, impedindo fisicamente sobreposições concorrentes para o mesmo profissional.
- Migrations versionadas em `backend/migrations/` (separadas dos dados de desenvolvimento em `backend/seeds/`).
- Fila durável gerida pelas migrations oficiais do **River Queue** (executadas automaticamente via `rivermigrate` ou CLI oficial, sem recriar manualmente o schema interno).

## Grupos de Entidades

1. **Multi-Tenancy**: `tenants`, `tenant_domains`, `tenant_settings`, `tenant_branding`
2. **Identidade & RBAC**: `users`, `roles`, `permissions`, `tenant_memberships`, `sessions`, `audit_logs`
3. **Catálogo & Disponibilidade**: `locations`, `professionals`, `service_categories`, `services`, `professional_services`, `working_hours`, `schedule_breaks`, `schedule_exceptions`
4. **CRM & Marcações**: `customers`, `bookings`, `booking_services`, `booking_events`, `booking_access_tokens`, `booking_handoffs`
5. **Web Push & Notificações**: `devices`, `push_subscriptions`, `notification_preferences`, `notification_events`, `notification_attempts`
6. **Crescimento & SaaS (Fases seguintes)**: `waitlist_entries`, `waitlist_offers`, `queue_entries`, `queue_events`, `loyalty_programs`, `loyalty_accounts`, `loyalty_transactions`, `plans`, `tenant_subscriptions`, `feature_flags`
