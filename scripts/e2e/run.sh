#!/usr/bin/env bash
# Testes de ponta a ponta da Vaago: API real + Postgres 16 + apps estáticas + Chromium (Playwright).
# Nada toca em produção: tudo corre em contentores e portas locais descartáveis.
#
# Requisitos: Docker, python3 com `playwright` (pip install playwright && playwright install chromium)
#             e os zips das apps em dist-vps/ (scripts/build-static.sh) — se faltarem, constrói-os.
# Uso:        scripts/e2e/run.sh [filtro]     (o filtro corre só os testes cujo nome o contém)
#             E2E_BROWSER=webkit scripts/e2e/run.sh    (motor do Safari; por defeito chromium)
#             E2E_DESKTOP=1 scripts/e2e/run.sh         (janela de computador em vez de telemóvel)
set -euo pipefail
cd "$(dirname "$0")/../.."
ROOT="$PWD"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/vaggo-e2e.XXXXXX")"
NET=vaggo-e2e; PG=vaggo-e2e-pg; API=vaggo-e2e-api
DB_URL="postgres://postgres:pw@$PG:5432/vaggo_e2e?sslmode=disable"
PIDS=()

cleanup() {
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null || true; done
  docker rm -f "$API" "$PG" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT
cleanup_old() { docker rm -f "$API" "$PG" >/dev/null 2>&1 || true; docker network rm "$NET" >/dev/null 2>&1 || true; }
cleanup_old

echo "→ apps estáticas"
for a in customer business admin; do
  if [ ! -f "dist-vps/vaggo-$a.zip" ]; then APPS="$a" scripts/build-static.sh >/dev/null; fi
  mkdir -p "$WORK/$a" && unzip -oq "dist-vps/vaggo-$a.zip" -d "$WORK/$a"
done

echo "→ binários Go (a partir do código atual)"
mkdir -p "$WORK/bin"
docker run --rm -v "$ROOT/backend":/src -v "$WORK/bin":/out -w /src -e CGO_ENABLED=0 -e GOOS=linux golang:1.24 \
  sh -c 'for c in api migrate bootstrap; do go build -o /out/$c ./cmd/$c || exit 1; done' 2>&1 | grep -v downloading || true
[ -x "$WORK/bin/api" ] || { echo "falhou a compilação"; exit 1; }

echo "→ Postgres + migrações + dados de teste"
docker network create "$NET" >/dev/null
docker run -d --name "$PG" --network "$NET" -e POSTGRES_PASSWORD=pw -e POSTGRES_DB=vaggo_e2e postgres:16 >/dev/null
for i in $(seq 1 40); do docker exec "$PG" pg_isready -U postgres >/dev/null 2>&1 && break; sleep 1; done
sleep 2
run_go() { docker run --rm --network "$NET" -v "$WORK/bin":/bin2 -e DATABASE_URL="$DB_URL" "${@:2}" golang:1.24 /bin2/"$1"; }
run_go migrate >/dev/null
run_go bootstrap -e ADMIN_EMAIL=admin@e2e.test -e ADMIN_PASSWORD='AdminE2E-2026!' -e TENANT_SLUG=e2e-barber \
  -e TENANT_NAME='Barbearia E2E' -e TENANT_PHONE=+351910000000 -e TENANT_ADDRESS='Rua de Teste 1' -e TENANT_CITY=Lisboa \
  -e OWNER_EMAIL=dono@e2e.test -e OWNER_PASSWORD='DonoE2E-2026!!' -e OWNER_NAME='Dono E2E' >/dev/null
docker exec -i "$PG" psql -U postgres -d vaggo_e2e -q < scripts/e2e/seed.sql >/dev/null

echo "→ API"
docker run -d --name "$API" --network "$NET" -p 127.0.0.1:18480:8480 -v "$WORK/bin":/bin2 \
  -e DATABASE_URL="$DB_URL" -e API_PORT=8480 -e APP_ENV=development -e SESSION_SECRET=e2e-secret-e2e-secret-e2e-secret \
  -e ALLOW_DEV_TENANT_HEADER=true -e PLATFORM_BASE_DOMAIN=vaago.test golang:1.24 /bin2/api >/dev/null
for i in $(seq 1 40); do curl -sf -m2 localhost:18480/readyz >/dev/null && break; sleep 1; done
curl -sf -m2 localhost:18480/readyz >/dev/null || { docker logs "$API" | tail -20; echo "API não arrancou"; exit 1; }

echo "→ servidores das apps"
python3 scripts/e2e/server.py "$WORK/customer" 18190 127.0.0.1:18480 e2e-barber >"$WORK/srv-c.log" 2>&1 & PIDS+=($!)
python3 scripts/e2e/server.py "$WORK/business" 18191 127.0.0.1:18480 e2e-barber >"$WORK/srv-b.log" 2>&1 & PIDS+=($!)
python3 scripts/e2e/server.py "$WORK/admin" 18192 127.0.0.1:18480 e2e-barber >"$WORK/srv-a.log" 2>&1 & PIDS+=($!)
sleep 2

echo "→ testes"
python3 "${E2E_SCRIPT:-scripts/e2e/e2e.py}" "$@"
