# Arquitetura Multi-Tenant

## Estratégia de Isolamento

1. **Subdomínios por estabelecimento**: `<slug>.dominio.pt` (ex.: `barbearia-central.dominio.pt`). Em desenvolvimento local, suporta `<slug>.localhost` e cabeçalho `X-Tenant-Slug` apenas em ambiente `development`.
2. **Resolução no Backend**: O middleware `TenantResolver` extrai o host, consulta `tenant_domains` / `tenants` (apenas `status = 'active'`) e injeta o `TenantContext` no `context.Context` do pedido.
3. **Nunca confiar no payload do cliente**: O `tenant_id` nunca é aceite a partir do body JSON sem validação contra o contexto resolvido pelo host ou pela sessão autenticada.
4. **Isolamento em Base de Dados**:
   - Todas as tabelas de domínio contêm `tenant_id UUID NOT NULL REFERENCES tenants(id)`.
   - Índices compostos iniciados por `tenant_id` para performance e isolamento.
   - Foreign keys compostas `(tenant_id, id)` nas relações críticas para impedir associações cross-tenant mesmo em caso de bug na camada de aplicação.
5. **Origens Web Push**: Cada subdomínio tem a sua própria origem HTTPS, `manifest.webmanifest`, Service Worker e subscrições push associadas exclusivamente ao `tenant_id` correspondente.
