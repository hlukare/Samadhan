#!/usr/bin/env bash
# Bootstrap the first admin so you can sign in and provision everyone else from
# the dashboard (Staff & roles). Does the two things a fresh tenant needs:
#   1. creates the Auth0 login (email + password) via the Management API
#   2. grants the admin role in the DB (users + user_roles)
#
# Idempotent — safe to re-run (existing login → skipped, role → upsert).
# Run AFTER `make up && make seed` (the users/roles tables must exist).
#
# Usage: ./seed/bootstrap_admin.sh <email> <password>
#   e.g. ./seed/bootstrap_admin.sh you@bank.com 'S0me-Str0ng-Pass'
set -euo pipefail

EMAIL="${1:?usage: bootstrap_admin.sh <email> <password>}"
PASSWORD="${2:?usage: bootstrap_admin.sh <email> <password>}"

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
if [[ -f "${ROOT}/.env" ]]; then
    set -a
    # shellcheck disable=SC1091
    source "${ROOT}/.env"
    set +a
fi

: "${AUTH0_ISSUER:?AUTH0_ISSUER must be set in .env}"
: "${AUTH0_MGMT_CLIENT_ID:?AUTH0_MGMT_CLIENT_ID must be set in .env}"
: "${AUTH0_MGMT_CLIENT_SECRET:?AUTH0_MGMT_CLIENT_SECRET must be set in .env}"
: "${AUTH0_DB_CONNECTION:=Username-Password-Authentication}"
: "${POSTGRES_USER:=samadhan}"
: "${POSTGRES_DB:=samadhan}"

# Tenant domain (no scheme, no trailing slash) from the issuer.
DOMAIN="${AUTH0_ISSUER#https://}"; DOMAIN="${DOMAIN#http://}"; DOMAIN="${DOMAIN%/}"
USERNAME="${EMAIL%@*}"   # display handle; role lookup matches on email

echo "==> Fetching Auth0 Management API token"
TOKEN="$(curl -fsS -X POST "https://${DOMAIN}/oauth/token" \
    -H 'content-type: application/json' \
    -d "{\"client_id\":\"${AUTH0_MGMT_CLIENT_ID}\",\"client_secret\":\"${AUTH0_MGMT_CLIENT_SECRET}\",\"audience\":\"https://${DOMAIN}/api/v2/\",\"grant_type\":\"client_credentials\"}" \
    | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')"
[[ -n "${TOKEN}" ]] || { echo "    failed to obtain token (check AUTH0_MGMT_* creds + scopes)"; exit 1; }

echo "==> Creating Auth0 login ${EMAIL}"
code="$(curl -sS -o /tmp/bootstrap_admin_auth0.json -w '%{http_code}' \
    -X POST "https://${DOMAIN}/api/v2/users" \
    -H "authorization: Bearer ${TOKEN}" -H 'content-type: application/json' \
    -d "{\"email\":\"${EMAIL}\",\"password\":\"${PASSWORD}\",\"connection\":\"${AUTH0_DB_CONNECTION}\",\"email_verified\":true,\"name\":\"${USERNAME}\"}")"
case "${code}" in
    201) echo "    created" ;;
    409) echo "    already exists — leaving it" ;;
    *)   echo "    Auth0 error ${code}: $(cat /tmp/bootstrap_admin_auth0.json)"; exit 1 ;;
esac

echo "==> Granting admin role in DB"
docker compose exec -T postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" \
    -v ON_ERROR_STOP=1 -v email="${EMAIL}" -v username="${USERNAME}" <<'SQL'
INSERT INTO users (external_id, username, display_name, email, status)
VALUES (:'email', :'username', :'username', :'email', 'active')
ON CONFLICT (email) DO UPDATE SET status = 'active', deleted_at = NULL;

INSERT INTO user_roles (user_id, role_id)
SELECT u.id, r.id
  FROM users u, roles r
 WHERE lower(u.email) = lower(:'email') AND r.name = 'admin'
ON CONFLICT DO NOTHING;
SQL

echo "==> Done. Sign in at the dashboard as ${EMAIL} (you'll enroll MFA on first login)."
