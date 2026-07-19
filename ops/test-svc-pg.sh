#!/usr/bin/env bash
# Run service tests that WRITE to Postgres against an EPHEMERAL throwaway DB.
#
# WHY: audit_events is append-only (immutable trigger), and several FKs to
# tickets are RESTRICT — so a test that exercises an audit-writing path CANNOT
# be cleaned up afterwards. Such tests must NEVER run against a shared/dev
# database. This spins a fresh Postgres, applies the schema + one minimal
# customer, runs the given `go test` args from backend/, then tears it down.
#
# Usage:
#   ops/test-svc-pg.sh ./cmd/ticket-svc/ -run TestMaterialize -v
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CID="samadhan-test-pg-$$"

echo "==> ephemeral postgres (${CID})"
docker run --rm -d --name "${CID}" -e POSTGRES_PASSWORD=test -e POSTGRES_DB=test -P postgres:16-alpine >/dev/null
trap 'docker stop "${CID}" >/dev/null 2>&1 || true' EXIT

for _ in $(seq 1 40); do
  docker exec "${CID}" psql -U postgres -d test -c 'select 1' >/dev/null 2>&1 && break
  sleep 0.5
done

docker exec -i "${CID}" psql -U postgres -d test -q -v ON_ERROR_STOP=1 < "${ROOT}/contracts/schema.sql" >/dev/null
# ticket_no_seq lives in migration 002, not the consolidated schema.sql.
docker exec "${CID}" psql -U postgres -d test -q -c "CREATE SEQUENCE IF NOT EXISTS ticket_no_seq AS INTEGER START WITH 1 MINVALUE 1" >/dev/null
# customers_check: is_stub OR cif present — a stub needs neither cif nor branch.
docker exec "${CID}" psql -U postgres -d test -q -c "INSERT INTO customers (is_stub, created_via, preferred_language) VALUES (true, 'test', 'en-IN')" >/dev/null

PORT="$(docker port "${CID}" 5432/tcp | head -1 | sed 's/.*://')"
export TEST_PG_DSN="postgresql://postgres:test@localhost:${PORT}/test"
echo "==> schema + seed applied; TEST_PG_DSN on :${PORT} — running tests"
cd "${ROOT}/backend" && go test "$@"
