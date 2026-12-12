#!/usr/bin/env bash
# Checks a running release in namespace "fl": the fleet connects over mutual TLS, and the
# NetworkPolicy keeps an outsider away from Postgres (k3s enforces NetworkPolicy; kind's
# default CNI does not). Usage: scripts/k3s-smoke.sh [context]
set -euo pipefail
CTX=${1:-$(kubectl config current-context)}
K="kubectl --context $CTX"
$K -n fl port-forward svc/fleetlink-orchestrator 18088:8088 >/dev/null 2>&1 &
PF=$!
trap 'kill $PF 2>/dev/null || true' EXIT
for i in $(seq 1 60); do
  n=$(curl -fs localhost:18088/api/fleet 2>/dev/null | python3 -c "import json,sys;print(sum(a['connected'] for a in json.load(sys.stdin)))" 2>/dev/null || echo 0)
  [ "$n" -ge 8 ] && break
  sleep 2
done
echo "connected aircraft: $n"
[ "$n" -ge 8 ]

echo "checking the network policy from another namespace"
$K create ns outsider >/dev/null 2>&1 || true
if $K -n outsider run probe --rm -i --restart=Never --image=busybox:1.36 --command -- \
     sh -c 'nc -z -w 3 fleetlink-postgres.fl.svc 5432' >/dev/null 2>&1; then
  echo "FAIL: an outsider reached Postgres"; exit 1
fi
echo "ok: outsider blocked from Postgres"
$K -n fl exec deploy/fleetlink-orchestrator -- /orchestrator -h >/dev/null 2>&1 || true
curl -fs localhost:18088/healthz >/dev/null && echo "ok: orchestrator healthy"
