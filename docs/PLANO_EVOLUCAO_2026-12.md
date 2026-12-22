# Plano de evolução da Vaago — 22 de dezembro de 2026

Auditoria do estado real e plano por fases para o novo posicionamento ("A tua barbearia. No teu ritmo."), PWA sem instalação obrigatória, planos, Founders, SEO e onboarding.

## 1. Auditoria

### Stack e operação
- Monorepo pnpm: `apps/customer`, `apps/business`, `apps/admin` (Next 15, React 19, Tailwind 4), `packages/{ui,design-tokens,types,validation,config}`.
- API Go (chi + pgx + River) em `backend/`; PostgreSQL 16; 14 migrações.
- **Produção (VPS cPanel sem root):** frontends **exportados como estáticos** (`STATIC_EXPORT=1`), um subdomínio por barbearia (`<slug>.vaago.online`, cópia da app do cliente), `app.` (gestão) e `admin.`. API/worker em `127.0.0.1:8480` atrás de um proxy PHP (`_api.php`). Sem Node em produção, sem certificado wildcard, sem `ProxyPass`.
- Multi-tenant por host/slug (`tenants.ResolveByHostOrSlug`); isolamento testado em PostgreSQL real.

### O que existe e funciona
| Área | Estado |
|---|---|
| Marcação sem conta | Fluxo de 6 ecrãs, token de acesso por marcação, ICS, cancelar/reagendar por token, antecedência configurável, `EXCLUDE gist` contra duplicados, bloqueios por profissional/dia |
| Recuperação sem conta | Código por SMS (`recovery`) |
| Aprovação manual | Novo (esta semana): `require_booking_approval`, aceitar → email + push + lembretes |
| Notificações | Web Push (VAPID) + email SMTP, River com idempotência por versão, lembretes 24 h / 1 h |
| Business | Dashboard, agenda diária, clientes, serviços, equipa, horários/ausências, relatórios, avaliações, logo, atualização automática |
| Admin | Login superadmin, visão geral, estabelecimentos (ativar/suspender), flags, auditoria |
| Segurança | CSP e cabeçalhos, rate limit de login e marcação, auditoria, demo guard |
| PWA | Manifest (cliente dinâmico), Service Worker mínimo (**só push**, sem cache), `InstallApp` com Android/iOS |

### Lacunas verificadas
| # | Lacuna | Evidência |
|---|---|---|
| 1 | **Não há planos, subscrições, trial, entitlements nem Founders** | Nenhuma tabela; limites (ex.: nº de profissionais) não validados |
| 2 | **Sem onboarding autónomo**: só o superadmin cria barbearias | `POST /admin/tenants` |
| 3 | **Sem página pública SEO**: o site é um SPA estático por subdomínio, sem `/b/<slug>`, metadata dinâmica, sitemap, JSON-LD | `STATIC_EXPORT`, `ShowcaseHome` |
| 4 | **PWA incompleta**: sem cache de estáticos, sem página offline, sem deteção de conectividade, sem estratégia de atualização, sem ícones *maskable* | `public/sw.js` só tem `push`/`notificationclick` |
| 5 | **Instalação**: o convite existe, mas não é contextual (pós-marcação / recorrência) nem respeita "não voltar a pedir" por fluxo no cliente | `InstallApp` |
| 6 | **Sem analytics de produto** (funil de marcação, onboarding, instalação) | nenhum código |
| 7 | **Sem contas de cliente / histórico** | só token por marcação + SMS |
| 8 | Agenda só diária (sem semana/mês) | `AgendaPanel` |
| 9 | Notificações à barbearia: só SSE em ecrã; sem push/email para o barbeiro (nova marcação, cancelamento, reagendamento) | `jobs.go` só notifica o cliente |
| 10 | Sem RGPD operacional: exportação/eliminação de dados de cliente | — |
| 11 | Sem integração de pagamentos de subscrição | — |
| 12 | Sem contrato de API para assistente (Emma) | — |
| 13 | SSE em produção cai a cada ~30 s (`middleware.Timeout`) e o proxy PHP pode reter eventos | `api.log` |
| 14 | Testes: sem E2E de browser; push real não validado em dispositivos | `REVISAO_TECNICA` |

### Simulado ou incompleto (a não apresentar como real)
- Avaliações existem (`reviews`), mas **só pelo token da marcação concluída**: podem ser mostradas como "verificadas" na página pública.
- "Descoberta/pesquisa de barbearias" **não existe** (cada barbearia tem o seu subdomínio). Não será prometida na landing sem diretório real.

## 2. Decisões que bloqueiam

1. **Páginas públicas e SEO num alojamento sem Node.** `vaago.online/b/<slug>` com metadata e sitemap dinâmicos não é possível com export estático. Opções:
   - **A (recomendada):** a API Go devolve o HTML da página pública (metadata, Open Graph, JSON-LD, conteúdo semântico) em `/b/<slug>` e `sitemap.xml`; o JS da PWA hidrata por cima. Funciona no VPS atual, sem root.
   - B: gerar HTML estático por barbearia no deploy (metadata fixa no build; muda só com novo deploy).
   - C: mover os frontends para um host com Node (Vercel).
2. **Cobrança das subscrições.** Fornecedor (Stripe, SIBS/MB WAY, Eupago, manual/fatura). Não bloqueia a base de dados nem os entitlements, só a cobrança automática.
3. **URL canónico:** `vaago.online/b/<slug>` (novo) convive com `<slug>.vaago.online` (atual) — o primeiro como canónico para SEO?

## 3. Fases

Cada fase termina com testes, migração reversível quando aplicável, e deploy separado. Nada é desbloqueado no produto se não existir de facto.

| Fase | Conteúdo | Depende de |
|---|---|---|
| **F0 — Planos e entitlements** | Tabelas `plans`, `plan_entitlements`, `tenant_subscriptions` (estado, trial, preço, campanha), `campaigns` (Founders: vagas, datas, descontos, conversão). Serviço central `entitlements.Check` com **validação no backend** (limite de profissionais, relatórios, equipa). Superadmin: CRUD de planos, atribuir plano/trial, campanha Founders. Preços fora do frontend (API devolve o catálogo). Tenants atuais migram para um plano interno. | — |
| **F1 — PWA robusta** | SW com cache de estáticos versionado e atualização segura (aviso "nova versão"), página offline, deteção de conectividade, *maskable*/Apple icons, splash iOS. **Nunca** cache de API/horários/dados pessoais. Instalação contextual: cliente depois de marcação concluída/recorrência, barbeiro após configuração; "agora não" com memória. | — |
| **F2 — Página pública + SEO** | `/b/<slug>`, metadata, Open Graph, canonical, sitemap, JSON-LD (`HairSalon`/`LocalBusiness`; `AggregateRating` só com avaliações reais), `noindex` em privado, partilha (WhatsApp/Instagram/Facebook/QR/copiar link). | Decisão 1 |
| **F3 — Onboarding** | Registo autónomo + checklist de 8 passos com progresso guardado; estado derivado de dados reais; trial de 30 dias; QR/link no final. | F0 |
| **F4 — Notificações** | Push + email ao barbeiro (nova/cancelada/reagendada), fim de trial, alteração de horários; preferências; separação transacional/marketing; registo de entregas e retries; SMS/WhatsApp como interface opcional com limites. | F0 |
| **F5 — Analytics próprio** | Tabela de eventos *first-party* sem dados pessoais (funil de marcação por etapa, tempo até concluir, instalação PWA, ativação de push, onboarding, trial→subscrição), respeita consentimento. Painel no Admin. | F1–F3 |
| **F6 — Landing e preçário** | Home na ordem definida, preços lidos da API, programa Founders com condições claras. Demonstrações com ecrãs reais. | F0 |
| **F7 — Cobrança** | Integração do fornecedor escolhido, webhooks autenticados e idempotentes, faturação/IVA, conversão trial→pago e Founders→preço normal. | Decisão 2, F0 |
| **F8 — Agenda semana/mês, contas de cliente (opcional), RGPD** | Vistas semana/mês; conta opcional com histórico; exportar/eliminar dados do cliente. | — |
| **F9 — Emma (só contrato)** | Especificação OpenAPI versionada `v1/assistant` (disponibilidade, serviços, criar/cancelar/reagendar com verificação), sem integração. | — |
| **F10 — Qualidade** | E2E (Playwright) dos fluxos críticos, concorrência, push real em iOS/Android, observabilidade e backups verificados; SSE estável (retirar o timeout do stream). | contínuo |

## 4. Princípios
- Não reconstruir: reutilizar `packages/ui`, tokens, `business`/`admin` existentes.
- Toda a regra comercial (limites, preços, campanhas) em base de dados + validação no backend.
- Identidade: Forest `#142C24`, Lime `#D6FA53`, Ivory `#F7F7F2`, Plus Jakarta Sans.
- Português de Portugal em toda a comunicação.
