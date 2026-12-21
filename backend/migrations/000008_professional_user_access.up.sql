-- A conta de um barbeiro identifica exatamente um profissional por estabelecimento.
CREATE UNIQUE INDEX IF NOT EXISTS idx_professionals_tenant_user_unique
  ON professionals (tenant_id, user_id)
  WHERE user_id IS NOT NULL;
