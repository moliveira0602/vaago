-- Aviso manual da barbearia aos clientes: "Aberta" ou "Fechada", com uma mensagem curta.
-- NULL = sem aviso. shop_status_until limita a duração (ex.: até ao fim do dia) para um "Fechada" esquecido não ficar para sempre.
-- É só informação: não bloqueia marcações (as regras de disponibilidade continuam a ser os horários e folgas).
ALTER TABLE tenant_settings
  ADD COLUMN IF NOT EXISTS shop_status TEXT CHECK (shop_status IN ('open', 'closed')),
  ADD COLUMN IF NOT EXISTS shop_status_message TEXT NOT NULL DEFAULT '' CHECK (char_length(shop_status_message) <= 160),
  ADD COLUMN IF NOT EXISTS shop_status_until TIMESTAMPTZ;
