#!/usr/bin/env bash
# T26: Playwright (viewer si operator) pe stiva izolata pias-test, cu retea interna si volume noi.
# Utilizare: scripts/test-web.sh [argumente playwright]
set -u
cd "$(dirname "$0")/.."
export PIAS_SUBNET=172.31.241.0/24 PIAS_PUBLIC_URL=https://pias:8443 PIAS_ADMIN_URL=https://pias:9443
C=(docker compose -p pias-test -f deploy/compose.yaml --profile test)
mkdir -p artifacts/ui artifacts/web-results
"${C[@]}" down -v >/dev/null 2>&1
if ! "${C[@]}" up -d --wait serve worker card; then
  echo "Stiva nu a pornit:"; "${C[@]}" logs --tail 40 serve worker card migrate seed init-pki; "${C[@]}" down -v >/dev/null 2>&1; exit 1
fi
# pachete sintetice (CMS + ZIP + Base64) pentru T17 din UI, generate cu clientul Python independent
if ! "${C[@]}" run --rm --no-deps --entrypoint python blackbox /work/tests/blackbox/ui_fixture.py; then
  echo "Pregatirea fixture-urilor a esuat"; "${C[@]}" down -v >/dev/null 2>&1; exit 1
fi
docker run --rm --init --ipc=host --network pias-test_back \
  -v pias-test_pki:/pki:ro \
  -v "$PWD/web/e2e":/app/e2e:ro \
  -v "$PWD/artifacts":/artifacts \
  -v "$PWD/artifacts/web-results":/app/test-results \
  -e PIAS_JUNIT=/artifacts/junit-web.xml \
  -e PIAS_ADMIN_URL=https://pias:9443 \
  pias-e2e:dev "$@"
rc=$?
[ "$rc" -ne 0 ] && { echo "--- erori in jurnalele serviciilor ---"; "${C[@]}" logs --no-color serve worker card 2>&1 | grep -E '"level":"(ERROR|WARN)"' | tail -15; }
"${C[@]}" down -v >/dev/null 2>&1
exit $rc
