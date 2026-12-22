-- Analytics próprio (first-party), sem dados pessoais: sem cookies, sem IP, sem utilizador, sem
-- identificadores persistentes. O flow_id é gerado em memória por visita (perde-se ao recarregar)
-- e serve só para ligar as etapas do mesmo funil de marcação. Retenção: 90 dias (job diário).
CREATE TABLE IF NOT EXISTS analytics_events (
  id          BIGSERIAL PRIMARY KEY,
  occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  tenant_id   UUID REFERENCES tenants(id) ON DELETE CASCADE,        -- NULL: eventos da plataforma (gestão)
  app         TEXT NOT NULL CHECK (app IN ('customer', 'business', 'public_page')),
  name        TEXT NOT NULL CHECK (name IN ('page_view', 'booking_step', 'booking_done', 'install_shown', 'install_accepted', 'install_dismissed', 'pwa_installed', 'push_enabled')),
  step        SMALLINT CHECK (step BETWEEN 1 AND 6),
  flow_id     UUID,
  duration_s  INTEGER CHECK (duration_s IS NULL OR duration_s BETWEEN 0 AND 86400),
  platform    TEXT CHECK (platform IN ('ios', 'android', 'desktop', 'other')),
  source      TEXT CHECK (source IN ('page', 'direct')),
  CONSTRAINT analytics_step_only_for_steps CHECK (step IS NULL OR name = 'booking_step')
);
CREATE INDEX IF NOT EXISTS idx_analytics_events_time ON analytics_events (occurred_at);
CREATE INDEX IF NOT EXISTS idx_analytics_events_name ON analytics_events (name, occurred_at);
CREATE INDEX IF NOT EXISTS idx_analytics_events_tenant ON analytics_events (tenant_id, occurred_at) WHERE tenant_id IS NOT NULL;
