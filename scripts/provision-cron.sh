#!/usr/bin/env bash
# Instala (ou repõe) a tarefa de cron que cria o subdomínio e a app de cada barbearia nova.
# Corre no VPS, como o utilizador da conta. Idempotente: não duplica a linha. Para remover: crontab -e.
set -euo pipefail
V="$HOME/vaggo"
LINE="* * * * * set -a; . $V/.env; set +a; $V/bin/provision -docroot $HOME/public_html -domain vaago.online -zip $V/releases/vaggo-customer.zip >> $V/logs/provision.log 2>&1 # vaago-provision"
( crontab -l 2>/dev/null | grep -v "# vaago-provision" || true; echo "$LINE" ) | crontab -
echo "cron instalado:"; crontab -l | grep "# vaago-provision" | sed "s/\.env; set +a;/.env; set +a;/"
