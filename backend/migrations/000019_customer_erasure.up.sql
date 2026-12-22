-- 000019_customer_erasure.up.sql
-- Eliminação (anonimização) de clientes a pedido, conforme o RGPD. As marcações mantêm-se
-- (registo comercial), mas deixam de estar ligadas a uma pessoa identificável.
ALTER TABLE customers ADD COLUMN IF NOT EXISTS erased_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_customers_tenant_active ON customers (tenant_id) WHERE erased_at IS NULL;
