#!/usr/bin/env bash
# Publica no VPS (vaago.online): frontends estáticos (zips) e/ou binários da API.
#   scripts/deploy-vps.sh web   -> reconstrói os 3 zips e extrai-os nas pastas dos subdomínios
#   scripts/deploy-vps.sh api   -> recompila api/worker/migrate e reinicia (aplica migrações)
#   scripts/deploy-vps.sh site  -> proxy PHP, .htaccess da raiz (com cópia de segurança), fonte e imagem de partilha
#   scripts/deploy-vps.sh all   -> web + api + site
# Subdomínio da app do cliente de uma nova barbearia: ver deploy/vps/README.md
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
HOST=${VPS_HOST:-vaagonline@162.240.163.208}; PORT=${VPS_PORT:-22022}
SSH=(ssh -p "$PORT" -o BatchMode=yes "$HOST"); SCP=(scp -q -P "$PORT" -o BatchMode=yes)
what=${1:-all}
if [[ $what == web || $what == all ]]; then
  "$ROOT/scripts/build-static.sh"
  "${SCP[@]}" "$ROOT"/dist-vps/vaggo-{business,admin,customer}.zip "$HOST:vaggo/releases/"
  "${SSH[@]}" 'cd ~/public_html
    unzip -oq ~/vaggo/releases/vaggo-business.zip -d app.vaago.online
    unzip -oq ~/vaggo/releases/vaggo-admin.zip -d admin.vaago.online
    # a mesma app do cliente serve todas as barbearias; cada subdomínio tem a sua cópia
    for d in *.vaago.online; do case $d in app.*|admin.*) ;; *) unzip -oq ~/vaggo/releases/vaggo-customer.zip -d "$d";; esac; done
    echo "web publicado"'
fi
if [[ $what == site || $what == all ]]; then
  # Home comercial (index.html, style.css, script.js, motion.js, pricing.js) e páginas públicas. Não toca em pitch/ nem no resto de assets/.
  "${SCP[@]}" "$ROOT/deploy/vps/home/index.html" "$ROOT/deploy/vps/home/style.css" "$ROOT/deploy/vps/home/script.js" "$HOST:vaggo/releases/"
  "${SCP[@]}" "$ROOT/deploy/vps/home/assets/motion.js" "$ROOT/deploy/vps/home/assets/pricing.js" "$HOST:vaggo/releases/"
  "${SCP[@]}" "$ROOT/deploy/vps/api-proxy.php" "$HOST:vaggo/releases/_api.php"
  "${SCP[@]}" "$ROOT/deploy/vps/htaccess-home" "$HOST:vaggo/releases/htaccess-home"
  "${SCP[@]}" "$ROOT/deploy/vps/home/assets/og-vaago.png" "$HOST:vaggo/releases/og-vaago.png"
  "${SCP[@]}" "$ROOT/deploy/vps/home/assets/fonts/plus-jakarta-sans-latin.woff2" "$HOST:vaggo/releases/plus-jakarta-sans-latin.woff2"
  "${SSH[@]}" 'set -e; cd ~/public_html; R=$HOME/vaggo/releases
    B=$(date +%Y%m%d-%H%M%S)
    cp -p .htaccess ".htaccess.bak-$B"
    # cópia de segurança da home anterior (um único comando para repor)
    mkdir -p "$HOME/vaggo/backups/home-$B"; cp -p index.html style.css script.js "$HOME/vaggo/backups/home-$B/"; cp -p assets/motion.js "$HOME/vaggo/backups/home-$B/"
    cp "$R/index.html" index.html.new; mv -f index.html.new index.html
    cp "$R/style.css" style.css.new; mv -f style.css.new style.css
    cp "$R/script.js" script.js.new; mv -f script.js.new script.js
    cp "$R/motion.js" assets/motion.js.new; mv -f assets/motion.js.new assets/motion.js
    cp "$R/pricing.js" assets/pricing.js.new; mv -f assets/pricing.js.new assets/pricing.js
    mkdir -p assets/fonts
    cp "$R/og-vaago.png" assets/og-vaago.png; cp "$R/plus-jakarta-sans-latin.woff2" assets/fonts/plus-jakarta-sans-latin.woff2
    cp "$R/_api.php" _api.php.new; mv -f _api.php.new _api.php
    cp "$R/htaccess-home" .htaccess.new; mv -f .htaccess.new .htaccess
    echo "site publicado"'
fi
if [[ $what == api || $what == all ]]; then
  GO=${GO:-go}
  mkdir -p "$ROOT/dist-vps/bin"
  for c in api worker migrate bootstrap; do
    (cd "$ROOT/backend" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO" build -ldflags="-s -w" -o "$ROOT/dist-vps/bin/$c" "./cmd/$c")
    "${SCP[@]}" "$ROOT/dist-vps/bin/$c" "$HOST:vaggo/bin/$c.new"
  done
  "${SSH[@]}" 'V=$HOME/vaggo; cd $V/bin; for c in api worker migrate bootstrap; do chmod 700 $c.new; mv -f $c.new $c; done
    set -a; . $V/.env; set +a; $V/bin/migrate
    pkill -u $(id -u) -x api; pkill -u $(id -u) -x worker; sleep 1
    setsid $V/bin/supervise.sh </dev/null >/dev/null 2>&1 &
    sleep 8; curl -s -m5 localhost:8480/readyz; echo'
fi
