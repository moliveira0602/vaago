# Segurança e Privacidade (RGPD)

## Autenticação e Sessões

- **Clientes finais**: Sem criação obrigatória de conta nem palavra-passe. A gestão de marcação utiliza `booking_access_tokens` criptograficamente aleatórios (256 bits via `crypto/rand`), armazenados apenas como hash SHA-256 na base de dados.
- **Booking Handoff (iOS PWA)**: Tokens temporários de utilização única (`single-use`), com validade curta (15 minutos), vinculados a `(tenant_id, booking_id)` e invalidados imediatamente após consumo. O rate limiting ainda está pendente.
- **Equipa & Superadmin**: Palavras-passe com **Argon2id** (`alexedwards/argon2id`), sessões opacas armazenadas em PostgreSQL (`sessions`) com cookies `HttpOnly`, `Secure` (em produção), `SameSite=Lax`.

## Proteções Obrigatórias

- **Prevenção de Enumeração**: Respostas uniformes em endpoints públicos de recuperação e códigos de erro genéricos.
- **Proteção SSRF no Web Push**: Validação rigorosa do `endpoint` antes de persistir ou enviar — apenas HTTPS, porta 443, bloqueio de IPs privados/loopback/link-local e bloqueio de redirecionamentos.
- **Headers de Segurança**: A API aplica `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: strict-origin-when-cross-origin` e `Permissions-Policy`. As três apps Next.js aplicam CSP restritiva (`default-src 'self'`, `frame-ancestors 'none'`, `object-src 'none'`), HSTS, `X-Frame-Options` e `Permissions-Policy` a partir de `packages/security-headers.mjs`. A CSP ainda permite `'unsafe-inline'` em scripts (hidratação do Next sem nonces); migrar para nonces é o passo seguinte. As apps Business e Admin são `noindex`.
- **Separação de Consentimentos**: Notificações operacionais (confirmação, lembretes 24h/1h, atraso) separadas de comunicações comerciais (`marketing_opt_in` explícito).
- **Auditoria**: A tabela `audit_logs` está prevista no schema. A escrita de eventos administrativos e a política de imutabilidade ainda estão pendentes.

## Recuperação de marcação por telemóvel (SMS)

- `POST /public/recovery/request` e `/public/recovery/verify` (`backend/internal/recovery`). O pedido responde sempre `202`, exista ou não marcação para o número, para não revelar clientes.
- Código de 6 dígitos, válido 10 minutos, guardado só como hash (ligado ao estabelecimento e ao número), de uso único, bloqueado após 5 tentativas erradas. Limites: 3 SMS por número e 10 pedidos por IP em 15 minutos (o limite por IP é em memória, por instância).
- A verificação devolve um novo token de acesso à próxima marcação ativa do número (ou à mais recente). Os tokens existentes não são revogados.
- Envio: interface `recovery.Sender`. Em `APP_ENV=development` usa `LogSender` (escreve o código no log da API). Fora de desenvolvimento, sem fornecedor configurado o envio falha e nenhum SMS sai. **Falta ligar um fornecedor real de SMS** antes de produção.
