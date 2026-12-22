-- Planos, subscrições e campanhas (Founders). Preços e limites vivem aqui, nunca no frontend.
-- A cobrança é manual por agora: o Superadmin atribui planos e regista o estado.

CREATE TABLE IF NOT EXISTS plans (
  key TEXT PRIMARY KEY CHECK (key ~ '^[a-z][a-z0-9_]{1,30}$'),
  name TEXT NOT NULL,
  price_cents INTEGER NOT NULL CHECK (price_cents >= 0),            -- por mês, sem IVA
  extra_professional_cents INTEGER NOT NULL DEFAULT 0 CHECK (extra_professional_cents >= 0),
  max_professionals INTEGER CHECK (max_professionals IS NULL OR max_professionals >= 1), -- NULL = sem limite
  features JSONB NOT NULL DEFAULT '{}'::jsonb,                       -- {"activity_reports": true, ...}
  is_public BOOLEAN NOT NULL DEFAULT true,                           -- aparece no preçário
  is_active BOOLEAN NOT NULL DEFAULT true,
  sort_order INTEGER NOT NULL DEFAULT 0,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS campaigns (
  key TEXT PRIMARY KEY CHECK (key ~ '^[a-z][a-z0-9_]{1,30}$'),
  name TEXT NOT NULL,
  max_enrollments INTEGER NOT NULL CHECK (max_enrollments >= 1),
  starts_at TIMESTAMPTZ NOT NULL,
  ends_at TIMESTAMPTZ NOT NULL CHECK (ends_at > starts_at),
  trial_days INTEGER NOT NULL DEFAULT 30 CHECK (trial_days >= 0),
  promo_months INTEGER NOT NULL DEFAULT 6 CHECK (promo_months >= 0), -- meses pagos com preço promocional
  promo_prices JSONB NOT NULL DEFAULT '{}'::jsonb,                    -- {"solo": 990, "studio": 1490, ...} (cêntimos)
  is_active BOOLEAN NOT NULL DEFAULT true,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS tenant_subscriptions (
  tenant_id UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
  plan_key TEXT NOT NULL REFERENCES plans(key),
  status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('trialing', 'active', 'past_due', 'cancelled')),
  trial_ends_at TIMESTAMPTZ,
  current_period_end TIMESTAMPTZ,
  extra_professionals INTEGER NOT NULL DEFAULT 0 CHECK (extra_professionals >= 0),
  campaign_key TEXT REFERENCES campaigns(key),
  promo_price_cents INTEGER CHECK (promo_price_cents IS NULL OR promo_price_cents >= 0),
  promo_ends_at TIMESTAMPTZ,                                          -- depois disto vale o preço normal do plano
  note TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_tenant_subscriptions_campaign ON tenant_subscriptions(campaign_key) WHERE campaign_key IS NOT NULL;

-- 'legacy': plano interno, sem limites, fora do preçário. Barbearias existentes não ficam bloqueadas.
INSERT INTO plans (key, name, price_cents, extra_professional_cents, max_professionals, features, is_public, sort_order) VALUES
  ('legacy',   'Interno',  0,    0,   NULL, '{"team_management":true,"activity_reports":true,"permissions":true}', false, 0),
  ('solo',     'Solo',     1290, 0,   1,    '{"team_management":false,"activity_reports":false,"permissions":false}', true, 10),
  ('studio',   'Studio',   1990, 0,   3,    '{"team_management":true,"activity_reports":true,"permissions":false}',  true, 20),
  ('business', 'Business', 2990, 400, 6,    '{"team_management":true,"activity_reports":true,"permissions":true}',   true, 30)
ON CONFLICT (key) DO NOTHING;

-- Founders: 100 primeiras barbearias, 30 dias grátis, 6 meses com preço promocional, sem fidelização.
INSERT INTO campaigns (key, name, max_enrollments, starts_at, ends_at, trial_days, promo_months, promo_prices, is_active) VALUES
  ('founders', 'Vaago Founders', 100, now(), now() + interval '12 months', 30, 6,
   '{"solo":990,"studio":1490,"business":2490}', false)
ON CONFLICT (key) DO NOTHING;

INSERT INTO tenant_subscriptions (tenant_id, plan_key, status)
SELECT id, 'legacy', 'active' FROM tenants
ON CONFLICT (tenant_id) DO NOTHING;
