-- Fotografias da barbearia: capa e uma por serviço. Ficam na base de dados (tamanho limitado pela API) e
-- são servidas por URL com versão (etag), em vez de viajarem dentro do JSON do perfil.
CREATE TABLE tenant_images (
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL CHECK (kind IN ('cover', 'service')),
    ref_id       UUID NOT NULL,
    content_type TEXT NOT NULL,
    data         BYTEA NOT NULL,
    etag         TEXT NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, kind, ref_id)
);
