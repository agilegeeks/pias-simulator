#!/usr/bin/env bash
# Teste Go de integrare cu un PostgreSQL 18 efemer (partajeaza spatiul de retea al bazei de date).
set -u
cd "$(dirname "$0")/.."
PG=pias-it-pg-$$
docker run -d --rm --name "$PG" -e POSTGRES_USER=pias -e POSTGRES_PASSWORD=itpass -e POSTGRES_DB=pias postgres:18 >/dev/null || exit 1
trap 'docker stop "$PG" >/dev/null 2>&1' EXIT
for _ in $(seq 1 60); do docker exec "$PG" pg_isready -U pias -d pias >/dev/null 2>&1 && break; sleep 1; done
sleep 2
docker run --rm --network "container:$PG" -v "$PWD":/src -v pias-gomod:/go/pkg/mod -v pias-gocache:/root/.cache/go-build -w /src \
  -e PIAS_TEST_DSN="postgres://pias:itpass@127.0.0.1:5432/pias?sslmode=disable" pias-devtools:dev \
  sh -c 'go test -race -count=1 -p 1 -v ./internal/reports/ ./internal/store/ ./internal/scenarios/ ./internal/card/ ./internal/sipe/ 2>&1' | tee artifacts/go-integration.log | grep -E "^(=== RUN|--- |PASS|FAIL|ok|panic)" | grep -v "=== RUN"
exit "${PIPESTATUS[0]}"
