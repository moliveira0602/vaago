-- Aprovação de marcações: quando ativa, as novas marcações ficam 'pending' até a barbearia as aceitar.
ALTER TABLE tenant_settings
  ADD COLUMN IF NOT EXISTS require_booking_approval BOOLEAN NOT NULL DEFAULT false;
