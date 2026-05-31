#!/usr/bin/env bash
# Standalone (re)generation of the Trends page's Gen-AI root-cause narratives.
# Recomputes the current clusters and asks ai-service to author a narrative for
# each, caching them server-side (keyed by cluster signature) so the /trends
# page renders instantly. Idempotent — safe to re-run.
#
# Usage:  ./seed/demo_trends.sh            # 30-day window
#         TREND_DAYS=90 ./seed/demo_trends.sh
set -euo pipefail

GATEWAY="${GATEWAY_URL:-http://localhost:8080}"
DEX="${DEX_HOST_URL:-http://localhost:5556/dex}"
CLIENT_ID="${DEX_CLIENT_ID:-samadhan-dashboard}"
CLIENT_SECRET="${DEX_CLIENT_SECRET:-samadhan-dashboard-secret-change-in-prod}"
DAYS="${TREND_DAYS:-30}"

token() { # role -> id_token
    curl -sS -X POST "${DEX}/token" \
        -d grant_type=password -d "username=$1@samadhan.local" -d "password=samadhan" \
        -d "scope=openid profile email" -d "client_id=${CLIENT_ID}" -d "client_secret=${CLIENT_SECRET}" \
        | python3 -c "import sys,json;print(json.load(sys.stdin).get('id_token',''))"
}

echo "==> Refreshing root-cause narratives (${DAYS}d window)"
CMP="$(token compliance)"
if [[ -z "${CMP}" ]]; then
    echo "    failed to obtain compliance token from Dex (${DEX})" >&2
    exit 1
fi
curl -sS -X POST "${GATEWAY}/v1/analytics/root-cause/refresh?days=${DAYS}" \
    -H "Authorization: Bearer ${CMP}"
echo
echo "==> Done."
