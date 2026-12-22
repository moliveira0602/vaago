#!/usr/bin/env bash
# Gera os zips estáticos das 3 apps (gestão, admin, cliente) para o VPS, em dist-vps/.
# Trabalha numa cópia isolada: não mexe nos servidores de desenvolvimento (.next partilhado).
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=${WORK:-/tmp/vaggo-static-build}
OUT=${OUT:-$ROOT/dist-vps}
BUILD_ID=$(date +%Y%m%d%H%M%S)
rm -rf "$WORK"; mkdir -p "$WORK" "$OUT"
rsync -a --exclude node_modules --exclude .next --exclude out --exclude dist-vps --exclude backend \
  --exclude docs --exclude '.env*' --exclude '.credenciais*' "$ROOT/" "$WORK/"
# pnpm: o store real fica no projeto; nas cópias basta ligar os symlinks relativos.
ln -s "$ROOT/node_modules" "$WORK/node_modules"
for d in apps/customer apps/business apps/admin packages/ui packages/config packages/types packages/validation packages/design-tokens; do
  [ -d "$ROOT/$d/node_modules" ] && cp -a "$ROOT/$d/node_modules" "$WORK/$d/node_modules"
done
# Sem servidor Node, o proxy /api/v1 e o manifest passam a ser do Apache.
rm -rf "$WORK"/apps/*/src/app/api "$WORK/apps/customer/src/app/manifest.webmanifest"
for app in ${APPS:-business admin customer}; do
  echo "== $app"
  (cd "$WORK/apps/$app" && STATIC_EXPORT=1 NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 npx next build >"$WORK/$app.log" 2>&1) \
    || { tail -30 "$WORK/$app.log"; exit 1; }
  rm -f "$OUT/vaggo-$app.zip"
  # .htaccess de cada site vive em deploy/vps/htaccess-<app>
  cp "$ROOT/deploy/vps/htaccess-$app" "$WORK/apps/$app/out/.htaccess"
  cp "$ROOT/deploy/vps/api-proxy.php" "$WORK/apps/$app/out/_api.php"
  # Versão do service worker: muda a cada build e invalida a cache da página offline.
  perl -pi -e "s/__BUILD_ID__/$BUILD_ID/g" "$WORK/apps/$app/out/sw.js"
  grep -q "__BUILD_ID__\"" "$WORK/apps/$app/out/sw.js" && { echo "sw.js sem versão"; exit 1; }
  (cd "$WORK/apps/$app/out" && zip -qr "$OUT/vaggo-$app.zip" . -x '*.DS_Store')
  du -sh "$OUT/vaggo-$app.zip" | cut -f1
done
