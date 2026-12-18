#!/usr/bin/env bash
# make demo-mf: scenariul MF intr-un proiect Compose dedicat (pias-demo), cu volume noi si retea interna.
# Neinteractiv, fara secrete tastate; nu atinge instanta de dezvoltare (proiectul `pias`).
set -u
cd "$(dirname "$0")/.."
export PIAS_SUBNET=172.31.242.0/24 PIAS_PUBLIC_URL=https://pias:8443 PIAS_ADMIN_URL=https://pias:9443
C=(docker compose -p pias-demo -f deploy/compose.yaml --profile test)
mkdir -p artifacts
rm -f artifacts/demo-mf.json
"${C[@]}" down -v >/dev/null 2>&1
if ! "${C[@]}" up -d --wait serve worker serve-strict >/dev/null 2>&1; then
  echo "DEMO ESUAT: stiva nu a pornit"; "${C[@]}" logs --no-color --tail 30 2>&1 | tail -30; "${C[@]}" down -v >/dev/null 2>&1; exit 1
fi
internal=$(docker network inspect pias-demo_back --format '{{.Internal}}' 2>/dev/null || echo unknown)
echo "Retea izolata (internal): $internal"
"${C[@]}" run --rm -e PIAS_NETWORK_INTERNAL="$internal" --entrypoint python blackbox tests/blackbox/demo_mf.py 2>&1 | grep -v "^ Container\|^ Network\|^ Volume"
rc=${PIPESTATUS[0]}
"${C[@]}" down -v >/dev/null 2>&1
if [ "$rc" -eq 0 ] && [ -s artifacts/demo-mf.json ]; then echo "artifact: artifacts/demo-mf.json"; else echo "demo-mf: ESUAT (cod $rc)"; rc=1; fi
exit $rc
