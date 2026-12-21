# Publicar para testes reais (Fly.io + Neon + Vercel)

Arquitetura: três apps Next.js na Vercel → API Go e worker na Fly.io → PostgreSQL na Neon.
SMS de recuperação **desligado** por agora (sem fornecedor, o pedido de código falha em silêncio; a recuperação continua possível com o código `BK-…`).

## 1. Base de dados (Neon)
1. Criar projeto em https://neon.tech, região **eu-central-1 (Frankfurt)**, PostgreSQL 16.
2. Copiar a connection string **direta** (sem `-pooler` no host). O PgBouncer do modo "pooled" não é compatível com o River (LISTEN/NOTIFY) nem com as prepared statements do pgx.
3. Terminar com `?sslmode=require`.

## 2. API e worker (Fly.io)
Pré-requisito: `brew install flyctl && fly auth login`.

```sh
cd backend/..            # raiz do projeto (onde está o fly.toml)
fly launch --no-deploy --copy-config --name <nome-unico> --region fra
fly secrets set DATABASE_URL='postgres://…neon…?sslmode=require'
fly deploy               # corre `migrate` (release command) e arranca api + worker
fly scale count api=1 worker=1
```

Criar a conta superadmin e o estabelecimento (as palavras-passe ficam só em variáveis de ambiente, mínimo 12 caracteres):

```sh
fly ssh console -C "env ADMIN_EMAIL=voce@dominio.pt ADMIN_PASSWORD='…' \
  TENANT_SLUG=minha-barbearia TENANT_NAME='Minha Barbearia' \
  TENANT_DOMAINS='minha-barbearia.vercel.app' TENANT_ADDRESS='Rua …' TENANT_CITY='Lisboa' \
  OWNER_EMAIL=dono@dominio.pt OWNER_PASSWORD='…' /usr/local/bin/bootstrap"
```

Pode voltar a correr para acrescentar domínios ou repor palavras-passe. Os serviços, barbeiros e horários criam-se na app de gestão.

A API recusa arrancar em `APP_ENV=production` se `COOKIE_SECURE` não for `true` ou se `ALLOW_DEV_TENANT_HEADER` for `true`. Em produção **não** existem as contas de demonstração.

Opcional (lembretes push): gerar chaves VAPID e `fly secrets set VAPID_PUBLIC_KEY=… VAPID_PRIVATE_KEY=… VAPID_SUBJECT=mailto:…`.

## 3. Apps web (Vercel)
Três projetos a partir do mesmo repositório/pasta, cada um com **Root Directory** diferente (a Vercel deteta o workspace pnpm na raiz):

| Projeto | Root Directory | Domínio de teste |
|---|---|---|
| vaggo-customer | `apps/customer` | o domínio registado em `TENANT_DOMAINS` |
| vaggo-business | `apps/business` | qualquer |
| vaggo-admin | `apps/admin` | qualquer |

Variáveis de ambiente (os três): `API_INTERNAL_URL=https://<nome-unico>.fly.dev`, `NEXT_PUBLIC_PLATFORM_NAME`, `NEXT_PUBLIC_BASE_DOMAIN`.

O **estabelecimento é resolvido pelo domínio da app do cliente**: o domínio onde a Customer PWA é servida tem de estar em `TENANT_DOMAINS` (passo 2). Se mudar de domínio, volte a correr o `bootstrap` com o novo.

## 4. Verificação
- `curl https://<nome-unico>.fly.dev/readyz` → `{"status":"ready"}`
- Abrir o domínio do cliente: aparecem o nome e a morada configurados.
- Entrar na gestão com o proprietário e na consola Admin com o superadmin.
- Fazer uma marcação de teste e vê-la na agenda.

## Limitações conhecidas para este piloto
- Limite de tentativas de login e de pedidos por IP é em memória: com mais de uma instância da API passa a ser por instância.
- A API é pública (`*.fly.dev`); só o proxy das apps a usa, mas não está restrita à Vercel.
- Neon pode "adormecer" sem uso: o primeiro pedido seguinte demora alguns segundos.
- Sem SMS: a recuperação por telemóvel não funciona até ligar um fornecedor (interface `recovery.Sender`).
