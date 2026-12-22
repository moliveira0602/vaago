-- Notificações à equipa (dono, gerente, barbeiro): preferências e registo de entregas.
-- Comunicações transacionais ("transactional") nunca dependem de consentimento de marketing;
-- as de marketing ficam separadas e só avançam com opt-in explícito (ainda não existe envio de marketing).

CREATE TABLE IF NOT EXISTS staff_notification_prefs (
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  bookings_push BOOLEAN NOT NULL,
  bookings_email BOOLEAN NOT NULL,
  account_email BOOLEAN NOT NULL,
  marketing_email BOOLEAN NOT NULL DEFAULT false,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, user_id)
);

CREATE TABLE IF NOT EXISTS staff_notifications (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  category TEXT NOT NULL DEFAULT 'transactional' CHECK (category IN ('transactional', 'marketing')),
  event_type TEXT NOT NULL,
  channel TEXT NOT NULL CHECK (channel IN ('push', 'email')),
  booking_id UUID,
  title TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT NOT NULL UNIQUE,            -- evento + destinatário + canal: nunca envia duas vezes
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed', 'skipped')),
  attempts INTEGER NOT NULL DEFAULT 0,
  skip_reason TEXT,
  last_error TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  sent_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_staff_notifications_user ON staff_notifications (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_staff_notifications_tenant ON staff_notifications (tenant_id, created_at DESC);
