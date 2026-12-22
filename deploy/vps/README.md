# Vaggo no VPS (vaago.online)

Conta cPanel `vaagonline` (sem root). Tudo vive em `~/vaggo` e `~/public_html`.

| O quê | Onde |
|---|---|
| Gestão | `app.vaago.online` → `public_html/app.vaago.online` |
| Superadmin | `admin.vaago.online` → `public_html/admin.vaago.online` |
| App do cliente de cada barbearia | `<slug>.vaago.online` → `public_html/<slug>.vaago.online` |
| API Go + worker | `~/vaggo/bin`, escuta só em `127.0.0.1:8480` |
| PostgreSQL 16 (cluster próprio) | `~/pgdata`, `127.0.0.1:54420`, base `vaggo` |
| Configuração/segredos da API | `~/vaggo/.env` (chmod 600) |
| Cópias de segurança | `~/vaggo/backups` (diárias, 03:15, guarda 7) |

## Como funciona
- Os frontends são **estáticos** (`STATIC_EXPORT=1`, ver `scripts/build-static.sh`).
- O `.htaccess` de cada site manda `/api/v1/*` para `_api.php`, um proxy PHP para `127.0.0.1:8480`.
  Define `X-Forwarded-Host` (a API usa-o para escolher a barbearia) e o IP do cliente; a API só
  confia nestes cabeçalhos porque escuta em loopback (`TRUST_LOOPBACK_PROXY=true`).
- O cron `~/vaggo/bin/supervise.sh` (de minuto a minuto e no arranque) mantém PostgreSQL, API e worker.

## Publicar
    scripts/deploy-vps.sh web     # frontends (zips)
    scripts/deploy-vps.sh api     # API + migrações
Precisa da chave SSH autorizada e, para `api`, de Go (`GO=/caminho/go`).

## Nova barbearia
Automático: o comando `provision` (cron de minuto a minuto, instalado com `scripts/provision-cron.sh`) procura barbearias em
`onboarding` ou `active` sem pasta em `public_html/<slug>.vaago.online`, cria o subdomínio com `uapi SubDomain addsubdomain`,
copia a app do cliente (`~/vaggo/releases/vaggo-customer.zip`) e pede `uapi SSL start_autossl_check`. É idempotente.
O log fica em `~/vaggo/logs/provision.log`. O certificado HTTPS pode demorar alguns minutos (AutoSSL).

Manual (se o cron não estiver instalado):
1. Superadmin → Nova barbearia (identificador = subdomínio, p.ex. `corte-fino`), ou o registo online.
2. `uapi SubDomain addsubdomain domain=corte-fino rootdomain=vaago.online dir=public_html/corte-fino.vaago.online`
   e `uapi SSL start_autossl_check`.
3. Copiar a app do cliente para a pasta nova (`unzip -oq ~/vaggo/releases/vaggo-customer.zip -d ~/public_html/corte-fino.vaago.online`).

## Limites conhecidos
- O proxy em PHP serve para já, mas o `ProxyPass` do Apache é melhor (menos processos, tempo real sem
  limite). Só o root o pode configurar. Em WHM (root), por subdomínio, em
  `/etc/apache2/conf.d/userdata/{std,ssl}/2_4/vaagonline/<subdominio>/proxy.conf`:
  `ProxyPreserveHost On` + `ProxyPass /api/ http://127.0.0.1:8480/api/` + `ProxyPassReverse ...`,
  depois `/scripts/ensure_vhost_includes --user=vaagonline && /scripts/restartsrv_httpd --graceful`.
- Cada barbearia nova precisa do seu subdomínio (sem certificado wildcard).
- Sem `loginctl enable-linger` não é preciso nada: o cron faz de supervisor.
