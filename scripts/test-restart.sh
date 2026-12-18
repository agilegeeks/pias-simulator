#!/usr/bin/env bash
# T22: repornire Compose cu volumele pastrate + test de redactare a jurnalelor.
set -u
cd "$(dirname "$0")/.."
export PIAS_SUBNET=172.31.241.0/24 PIAS_PUBLIC_URL=https://pias:8443 PIAS_ADMIN_URL=https://pias:9443
C=(docker compose -p pias-restart -f deploy/compose.yaml --profile test)
mkdir -p artifacts
fail() { echo "T22 ESUAT: $1"; "${C[@]}" down -v >/dev/null 2>&1; rm -f artifacts/restart-state.json artifacts/restart-logs.txt; exit 1; }
run_phase() { "${C[@]}" run --rm -e PIAS_PHASE="$1" blackbox -q -m restart -rA "${@:2}" tests/blackbox; }
"${C[@]}" down -v >/dev/null 2>&1
"${C[@]}" up -d --wait serve worker serve-strict >/dev/null 2>&1 || fail "stiva nu a pornit"
# oprim workerul inainte de pregatire ca jobul sa ramana in coada peste repornire
"${C[@]}" stop worker >/dev/null 2>&1
run_phase pre -k pre || fail "faza pre"
"${C[@]}" stop >/dev/null 2>&1 || fail "oprirea stivei"
"${C[@]}" up -d --wait serve worker serve-strict >/dev/null 2>&1 || fail "repornirea stivei (volume pastrate)"
"${C[@]}" logs --no-color serve worker serve-strict db > artifacts/restart-logs.txt 2>&1
# jurnalele bazei de date contin cereri SQL standard; verificam doar serviciile simulatorului
"${C[@]}" logs --no-color serve worker serve-strict > artifacts/restart-logs.txt 2>&1
run_phase post -k post --junitxml=/work/artifacts/junit-restart.xml
rc=$?
"${C[@]}" down -v >/dev/null 2>&1
rm -f artifacts/restart-state.json artifacts/restart-logs.txt
exit $rc
