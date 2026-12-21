-- 000009_phone_recovery.up.sql
-- Códigos SMS de uso único para recuperar uma marcação a partir do telemóvel.
CREATE TABLE IF NOT EXISTS phone_recovery_codes (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  phone_e164 TEXT NOT NULL,
  code_hash BYTEA NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  expires_at TIMESTAMPTZ NOT NULL,
  consumed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_phone_recovery_lookup ON phone_recovery_codes(tenant_id, phone_e164, created_at DESC);
