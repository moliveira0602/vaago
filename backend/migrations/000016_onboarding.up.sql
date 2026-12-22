-- Onboarding das barbearias: progresso derivado dos dados reais; aqui ficam só os marcos que não se deduzem
-- (partilha do link, publicação, esconder o cartão) e o consentimento dado no registo autónomo.
CREATE TABLE IF NOT EXISTS tenant_onboarding (
  tenant_id UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
  shared_at TIMESTAMPTZ,
  published_at TIMESTAMPTZ,
  dismissed_at TIMESTAMPTZ,
  terms_accepted_at TIMESTAMPTZ,
  terms_version TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- O registo online fica desligado até estarem publicados os Termos e a Política de Privacidade.
INSERT INTO feature_flags (key, description, enabled_globally)
VALUES ('self_signup', 'Registo autónomo de barbearias (só ligar com Termos e Política de Privacidade publicados)', false)
ON CONFLICT (key) DO NOTHING;

-- Barbearias já em produção não veem o cartão de onboarding.
INSERT INTO tenant_onboarding (tenant_id, shared_at, published_at, dismissed_at)
SELECT id, now(), now(), now() FROM tenants WHERE status = 'active'
ON CONFLICT (tenant_id) DO NOTHING;
