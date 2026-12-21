-- Avaliações de clientes: uma por marcação concluída, enviada com o token de acesso da marcação.
CREATE TABLE IF NOT EXISTS reviews (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL,
  booking_id UUID NOT NULL,
  customer_id UUID NOT NULL,
  professional_id UUID NOT NULL,
  rating SMALLINT NOT NULL CHECK (rating BETWEEN 1 AND 5),
  comment TEXT CHECK (comment IS NULL OR char_length(comment) <= 500),
  is_visible BOOLEAN NOT NULL DEFAULT true,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, booking_id),
  FOREIGN KEY (tenant_id, booking_id) REFERENCES bookings(tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_reviews_tenant_created ON reviews (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_reviews_tenant_professional ON reviews (tenant_id, professional_id);
