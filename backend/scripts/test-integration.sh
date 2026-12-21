#!/bin/sh
set -eu

project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$project_root"

if [ ! -f .env ]; then
  echo "Crie .env a partir de .env.example antes de executar os testes." >&2
  exit 1
fi

test_db="vaggo_it_$(date +%s)_$$"
created=0

cleanup() {
  if [ "$created" -eq 1 ]; then
    docker compose exec -T postgres sh -c 'dropdb --if-exists -U "$POSTGRES_USER" "$1"' sh "$test_db" >/dev/null
  fi
}
trap cleanup EXIT HUP INT TERM

docker compose up -d postgres >/dev/null
docker compose exec -T postgres sh -c 'createdb -U "$POSTGRES_USER" "$1"' sh "$test_db"
created=1

for migration in backend/migrations/*.up.sql; do
  docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$1" >/dev/null' sh "$test_db" < "$migration"
done

docker build --quiet --target builder -t vaggo-integration-runner backend >/dev/null
docker run --rm --user "$(id -u):$(id -g)" \
  --network container:vaggo-postgres \
  --env-file .env \
  -e VAGGO_TEST_DB="$test_db" \
  -e GOCACHE=/tmp/go-build \
  -v "$project_root/backend:/app" \
  -w /app \
  vaggo-integration-runner \
  go test -count=1 ./...
