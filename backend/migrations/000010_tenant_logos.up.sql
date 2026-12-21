-- Logo de cada barbearia, guardado na base de dados (máx. 150 KB, validado na API).
-- Tabela própria para que as consultas ao perfil não carreguem o ficheiro quando não é preciso.
CREATE TABLE IF NOT EXISTS tenant_logos (
  tenant_id UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
  content_type TEXT NOT NULL CHECK (content_type IN ('image/png', 'image/jpeg', 'image/webp')),
  data BYTEA NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 153600),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
