#!/usr/bin/env bash
# Ruleaza o suita black-box pe o stiva izolata (proiect pias-test, retea interna, volume noi).
# Utilizare: scripts/run-suite.sh smoke|contract|e2e|all [argumente pytest]
set -u
cd "$(dirname "$0")/.."
suite="${1:-smoke}"; shift || true
export PIAS_SUBNET=172.31.241.0/24 PIAS_PUBLIC_URL=https://pias:8443 PIAS_ADMIN_URL=https://pias:9443
C=(docker compose -p pias-test -f deploy/compose.yaml --profile test)
case "$suite" in
  smoke)    marker="smoke" ;;
  contract) marker="contract" ;;
  e2e)      marker="not restart" ;;
  all)      marker="not restart" ;;
  *) echo "suita necunoscuta: $suite"; exit 2 ;;
esac
mkdir -p artifacts
"${C[@]}" down -v >/dev/null 2>&1
if ! "${C[@]}" up -d --wait --scale worker=2 serve worker serve-strict card; then
  echo "Stiva nu a pornit:"; "${C[@]}" logs --tail 40 serve worker migrate seed init-pki; "${C[@]}" down -v >/dev/null 2>&1; exit 1
fi
args=(-q -p no:cacheprovider --junitxml=/work/artifacts/junit-"$suite".xml -rA)
[ -n "$marker" ] && args+=(-m "$marker")
"${C[@]}" run --rm blackbox "${args[@]}" "$@" tests/blackbox
rc=$?
[ "$rc" -ne 0 ] && { echo "--- erori in jurnalele serviciilor ---"; "${C[@]}" logs --no-color serve worker 2>&1 | grep -E '"level":"(ERROR|WARN)"' | tail -15; }
"${C[@]}" down -v >/dev/null 2>&1
exit $rc
