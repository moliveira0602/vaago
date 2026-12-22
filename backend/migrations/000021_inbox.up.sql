-- Mensagens entre clientes e barbearia e pedidos de horário.
-- Substitui o vai-e-vem por WhatsApp: o cliente pede um horário (ou escreve sobre uma marcação) e a barbearia
-- responde na app, com propostas de horário que o cliente aceita com um toque. Sem contas de cliente: o acesso é
-- por referência + token (guardado só como hash), como nas marcações.

ALTER TABLE tenant_settings
  ADD COLUMN IF NOT EXISTS messages_enabled BOOLEAN NOT NULL DEFAULT true;

-- A barbearia pode impedir um cliente abusivo de enviar mensagens e pedidos.
ALTER TABLE customers
  ADD COLUMN IF NOT EXISTS messaging_blocked BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS conversations (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  customer_id UUID NOT NULL,
  booking_id UUID REFERENCES bookings(id) ON DELETE SET NULL,   -- coluna única: com a chave composta, SET NULL também anularia tenant_id
  kind TEXT NOT NULL CHECK (kind IN ('booking', 'request')),
  reference_code TEXT,                                   -- PD-XXXXXXXX nos pedidos de horário
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'booked', 'declined', 'closed')),
  service_ids UUID[] NOT NULL DEFAULT '{}',              -- pedidos: o que o cliente quer marcar
  professional_id UUID,
  preferred_date DATE,
  preferred_part TEXT CHECK (preferred_part IN ('morning', 'afternoon', 'evening', 'any')),
  staff_unread INTEGER NOT NULL DEFAULT 0 CHECK (staff_unread >= 0),
  customer_unread INTEGER NOT NULL DEFAULT 0 CHECK (customer_unread >= 0),
  last_message_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, customer_id) REFERENCES customers(tenant_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_conversations_reference ON conversations (tenant_id, reference_code) WHERE reference_code IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_conversations_booking ON conversations (tenant_id, booking_id) WHERE booking_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_conversations_tenant_recent ON conversations (tenant_id, last_message_at DESC);
CREATE INDEX IF NOT EXISTS idx_conversations_customer ON conversations (tenant_id, customer_id);

CREATE TABLE IF NOT EXISTS conversation_tokens (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  token_hash BYTEA NOT NULL UNIQUE,
  expires_at TIMESTAMPTZ NOT NULL,
  revoked_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_conversation_tokens_conv ON conversation_tokens (conversation_id);

CREATE TABLE IF NOT EXISTS messages (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  sender TEXT NOT NULL CHECK (sender IN ('customer', 'staff', 'system')),
  staff_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
  kind TEXT NOT NULL CHECK (kind IN ('request', 'text', 'quick', 'proposal', 'system')),
  body TEXT NOT NULL CHECK (char_length(body) BETWEEN 1 AND 1000),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_messages_conversation ON messages (conversation_id, created_at);

-- Horários propostos pela barbearia (até 3 por mensagem). Aceitar um cria a marcação, sempre validada no servidor.
CREATE TABLE IF NOT EXISTS slot_proposals (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  message_id UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  professional_id UUID NOT NULL,
  starts_at TIMESTAMPTZ NOT NULL,
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'accepted', 'expired', 'withdrawn')),
  expires_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_slot_proposals_conversation ON slot_proposals (conversation_id);

-- Entrega das notificações ao cliente (e-mail e push): uma linha por mensagem e canal, idempotente.
CREATE TABLE IF NOT EXISTS inbox_deliveries (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  message_id UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  channel TEXT NOT NULL CHECK (channel IN ('push', 'email')),
  idempotency_key TEXT NOT NULL UNIQUE,
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed', 'skipped')),
  attempts INTEGER NOT NULL DEFAULT 0,
  skip_reason TEXT,
  last_error TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  sent_at TIMESTAMPTZ
);
