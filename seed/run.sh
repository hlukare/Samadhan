#!/usr/bin/env bash
# SAMADHAN — seed data loader
# Applies migrations and inserts the minimal data needed for `make up`
# to land in a useful state (Dex test users mirrored into our `users` table,
# plus the default queues already seeded by 001_initial).
#
# Idempotent: safe to re-run.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# Load .env if present
if [[ -f "${ROOT}/.env" ]]; then
    set -a
    # shellcheck disable=SC1091
    source "${ROOT}/.env"
    set +a
fi

: "${POSTGRES_HOST_PORT:=15432}"
: "${POSTGRES_USER:=samadhan}"
: "${POSTGRES_PASSWORD:?POSTGRES_PASSWORD must be set}"
: "${POSTGRES_DB:=samadhan}"

# Host-side DSN (script runs OUTSIDE the docker network)
DSN="postgresql://${POSTGRES_USER}:${POSTGRES_PASSWORD}@localhost:${POSTGRES_HOST_PORT}/${POSTGRES_DB}?sslmode=disable"

echo "==> Applying migrations"
if command -v migrate >/dev/null 2>&1; then
    migrate -path "${ROOT}/backend/migrations" -database "${DSN}" up
else
    # Fallback: apply each *.up.sql exactly once, tracked in schema_migrations.
    # Table layout matches golang-migrate so installing the real CLI later
    # picks up state correctly.
    echo "    (migrate CLI not found; applying via docker exec with version tracking)"
    docker exec -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -v ON_ERROR_STOP=1 <<'SQL' >/dev/null
CREATE TABLE IF NOT EXISTS schema_migrations (
    version BIGINT  PRIMARY KEY,
    dirty   BOOLEAN NOT NULL DEFAULT FALSE
);
-- Backfill: if our core tables already exist, mark earlier migrations applied
-- so re-runs on a pre-existing cluster don't try to re-apply them.
DO $$
BEGIN
    IF to_regclass('public.users') IS NOT NULL THEN
        INSERT INTO schema_migrations(version) VALUES (1) ON CONFLICT DO NOTHING;
    END IF;
    IF to_regclass('public.ticket_no_seq')::text = 'ticket_no_seq'
       OR EXISTS (SELECT 1 FROM pg_class WHERE relname = 'ticket_no_seq') THEN
        INSERT INTO schema_migrations(version) VALUES (2) ON CONFLICT DO NOTHING;
    END IF;
    IF to_regclass('public.complaint_categories') IS NOT NULL THEN
        INSERT INTO schema_migrations(version) VALUES (3) ON CONFLICT DO NOTHING;
    END IF;
    IF to_regclass('public.ops_actions') IS NOT NULL THEN
        INSERT INTO schema_migrations(version) VALUES (4) ON CONFLICT DO NOTHING;
    END IF;
    IF to_regclass('public.complaints_raw_dedup') IS NOT NULL THEN
        INSERT INTO schema_migrations(version) VALUES (5) ON CONFLICT DO NOTHING;
    END IF;
END
$$;
SQL

    : >/tmp/samadhan-migrate.log
    for f in "${ROOT}"/backend/migrations/*.up.sql; do
        base=$(basename "${f}")
        version=${base%%_*}            # leading digits, e.g. "001"
        version_n=$((10#${version}))   # strip zero-padding
        already=$(docker exec samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -tAc \
            "SELECT 1 FROM schema_migrations WHERE version = ${version_n}")
        if [[ "${already}" == "1" ]]; then
            echo "    -> ${base} (already applied; skip)"
            continue
        fi
        echo "    -> ${base}"
        docker exec -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -v ON_ERROR_STOP=1 \
            < "${f}" >> /tmp/samadhan-migrate.log 2>&1 || {
            echo "Migration ${base} failed. Tail of log:"
            tail -30 /tmp/samadhan-migrate.log
            exit 1
        }
        docker exec samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -c \
            "INSERT INTO schema_migrations(version) VALUES (${version_n}) ON CONFLICT DO NOTHING;" \
            >/dev/null
    done
fi

echo "==> Seeding Dex-mirrored users"
docker exec -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" <<'SQL'
INSERT INTO users (id, external_id, username, display_name, email, status)
VALUES
    ('11111111-1111-1111-1111-111111111111', '00000000-0000-0000-0000-000000000001', 'agent',      'Demo Agent',      'agent@samadhan.local',      'active'),
    ('22222222-2222-2222-2222-222222222222', '00000000-0000-0000-0000-000000000002', 'supervisor', 'Demo Supervisor', 'supervisor@samadhan.local', 'active'),
    ('33333333-3333-3333-3333-333333333333', '00000000-0000-0000-0000-000000000003', 'compliance', 'Demo Compliance', 'compliance@samadhan.local', 'active'),
    ('44444444-4444-4444-4444-444444444444', '00000000-0000-0000-0000-000000000004', 'admin',      'Demo Admin',      'admin@samadhan.local',      'active')
ON CONFLICT (external_id) DO NOTHING;

INSERT INTO user_roles (user_id, role_id)
SELECT u.id, r.id
FROM users u, roles r
WHERE (u.username, r.name) IN (
    ('agent',      'agent'),
    ('supervisor', 'supervisor'),
    ('compliance', 'compliance'),
    ('admin',      'admin')
)
ON CONFLICT (user_id, role_id) DO NOTHING;
SQL

echo "==> Seeding complaint_categories (Ops Spec §5)"
docker exec -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -v ON_ERROR_STOP=1 \
    < "${ROOT}/seed/complaint_categories.sql"

echo "==> Seeding branches + queues (Ops Spec §7)"
docker exec -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -v ON_ERROR_STOP=1 \
    < "${ROOT}/seed/branches_and_queues.sql"

echo "==> Seeding RBI master circulars (Master Plan §5 RAG corpus)"
docker exec -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -v ON_ERROR_STOP=1 \
    < "${ROOT}/seed/rbi_circulars.sql"

echo "==> Seeding mock transactions (M8 check_transaction tool)"
docker exec -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -v ON_ERROR_STOP=1 \
    < "${ROOT}/seed/mock_transactions.sql"

echo "==> Seeding 5 000 demo customers (M11 cluster-detector population)"
docker exec -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -v ON_ERROR_STOP=1 \
    < "${ROOT}/seed/demo_customers.sql"

echo "==> Seed complete"
docker exec samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -c \
    "SELECT username, display_name, email FROM users ORDER BY username;"
docker exec samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -c \
    "SELECT code, resolution_class, default_severity FROM complaint_categories ORDER BY resolution_class, code;"
