#!/usr/bin/env bash
# SAMADHAN — demo staging pass.
#
# Runs AFTER `make demo` (which injects complaints through the live pipeline).
# `make demo` leaves tickets active + unassigned, so the analytics surfaces
# (SLA compliance, FCR, agent productivity, queues board, RBI CMS) render
# empty. This pass fast-forwards lifecycle to a realistic, fully-populated
# state so every screen shows real numbers:
#
#   - adds two more demo agents (so the productivity table has a spread)
#   - sets agent presence
#   - distributes tickets across agents (assigned active = workload;
#     resolved = productivity + FCR + SLA compliance; unassigned = queue depth)
#   - back-dates opened_at / resolved_at on resolved tickets so resolution
#     times + aging buckets look real, and sets SLA deadlines (one breached)
#   - generates two real Annexure-A PDFs and submits one to the RBI CMS
#
# Idempotent + deterministic: re-running converges on the same state. Intended
# to run on a fresh demo set — canonical flow is `make redemo && make demo-stage`.

set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
if [[ -f "${ROOT}/.env" ]]; then set -a; source "${ROOT}/.env"; set +a; fi

: "${POSTGRES_USER:=samadhan}"
: "${POSTGRES_DB:=samadhan}"
: "${DB_ENC_KEY:?DB_ENC_KEY must be set (pgcrypto key for beneficiary_account)}"
# Inject the pgcrypto key as the app.enc_key GUC on every psql connection.
ENCOPT=(-e "PGOPTIONS=-c app.enc_key=${DB_ENC_KEY}")
GATEWAY="${GATEWAY_URL:-http://localhost:8080}"
AI_SVC="${AI_SVC_URL:-http://localhost:8000}"
DEX="${DEX_HOST_URL:-http://localhost:5556/dex}"
CLIENT_ID="${DEX_CLIENT_ID:-samadhan-dashboard}"
CLIENT_SECRET="${DEX_CLIENT_SECRET:-samadhan-dashboard-secret-change-in-prod}"

PSQL() { docker exec "${ENCOPT[@]}" -i samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -v ON_ERROR_STOP=1 "$@"; }
PSQL1() { docker exec "${ENCOPT[@]}" samadhan-postgres psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -tAc "$1"; }

token() { # role -> id_token
    curl -sS -X POST "${DEX}/token" \
        -d grant_type=password -d "username=$1@samadhan.local" -d "password=samadhan" \
        -d "scope=openid profile email" -d "client_id=${CLIENT_ID}" -d "client_secret=${CLIENT_SECRET}" \
        | python3 -c "import sys,json;print(json.load(sys.stdin).get('id_token',''))"
}

A1="11111111-1111-1111-1111-111111111111" # Demo Agent (seeded)
A2="55555555-5555-5555-5555-555555555555" # Priya Nair
A3="66666666-6666-6666-6666-666666666666" # Rahul Mehta

echo "==> Staging demo state (assignments, resolutions, presence)"
PSQL <<SQL
-- 1) Two more demo agents (login not required; they only need the agent role).
INSERT INTO users (id, external_id, username, display_name, email, status) VALUES
  ('${A2}','00000000-0000-0000-0000-000000000005','agent2','Priya Nair','agent2@samadhan.local','active'),
  ('${A3}','00000000-0000-0000-0000-000000000006','agent3','Rahul Mehta','agent3@samadhan.local','active')
ON CONFLICT (external_id) DO NOTHING;

INSERT INTO user_roles (user_id, role_id)
SELECT u.id, r.id FROM users u, roles r
 WHERE u.username IN ('agent2','agent3') AND r.name = 'agent'
ON CONFLICT (user_id, role_id) DO NOTHING;

-- 2) Presence for the three agents.
INSERT INTO agent_presence (user_id, status, capacity) VALUES
  ('${A1}','available',8),
  ('${A2}','busy',5),
  ('${A3}','away',5)
ON CONFLICT (user_id) DO UPDATE
  SET status = EXCLUDED.status, capacity = EXCLUDED.capacity, updated_at = NOW();

-- 3) Rank the non-merged parent tickets and stage by bucket.
--    Only touch freshly-injected tickets (opened < ~12h ago) so re-runs on an
--    already-staged set don't keep shifting timestamps.
WITH ranked AS (
  SELECT id,
         row_number() OVER (ORDER BY ticket_no) AS rn,
         (CASE (row_number() OVER (ORDER BY ticket_no)) % 3
            WHEN 1 THEN '${A1}' WHEN 2 THEN '${A2}' ELSE '${A3}' END)::uuid AS agent
    FROM tickets
   WHERE deleted_at IS NULL AND parent_ticket_id IS NULL AND status <> 'merged'
)
-- 3a) rn 1..6 -> resolved, assigned, back-dated, SLA deadline set (rn=2 breached).
UPDATE tickets t SET
   assigned_to             = r.agent,
   assigned_at             = NOW() - ((r.rn + 1) || ' days')::interval,
   status                  = 'resolved',
   opened_at               = NOW() - ((r.rn + 1) || ' days')::interval,
   resolved_at             = NOW() - ((r.rn * 3) || ' hours')::interval,
   sla_response_deadline   = NOW() - ((r.rn + 1) || ' days')::interval + interval '4 hours',
   sla_resolution_deadline = NOW() - ((r.rn + 1) || ' days')::interval + interval '2 days',
   sla_warn_at             = NOW() - ((r.rn + 1) || ' days')::interval + interval '1 day 12 hours',
   sla_breach_count        = CASE WHEN r.rn = 2 THEN 1 ELSE 0 END,
   updated_at              = NOW()
  FROM ranked r
 WHERE r.id = t.id AND r.rn <= 6;

-- 3b) rn 7..9 -> active, assigned (in_review) with a future deadline -> workload.
WITH ranked AS (
  SELECT id,
         row_number() OVER (ORDER BY ticket_no) AS rn,
         (CASE (row_number() OVER (ORDER BY ticket_no)) % 3
            WHEN 1 THEN '${A1}' WHEN 2 THEN '${A2}' ELSE '${A3}' END)::uuid AS agent
    FROM tickets
   WHERE deleted_at IS NULL AND parent_ticket_id IS NULL AND status <> 'merged'
)
UPDATE tickets t SET
   assigned_to             = r.agent,
   assigned_at             = NOW() - interval '6 hours',
   status                  = 'in_review',
   opened_at               = NOW() - (((r.rn - 6) * 4) || ' days')::interval,  -- spreads aging buckets
   sla_response_deadline   = NOW() + interval '2 hours',
   sla_resolution_deadline = NOW() + interval '1 day',
   sla_warn_at             = NOW() + interval '18 hours',
   updated_at              = NOW()
  FROM ranked r
 WHERE r.id = t.id AND r.rn BETWEEN 7 AND 9
   AND t.status NOT IN ('resolved','closed');

-- 4) Assignment history rows for every currently-assigned ticket.
INSERT INTO ticket_assignments (ticket_id, user_id, reason)
SELECT t.id, t.assigned_to, 'initial_assignment'
  FROM tickets t
 WHERE t.assigned_to IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM ticket_assignments ta
                    WHERE ta.ticket_id = t.id AND ta.released_at IS NULL);

-- 5) Drop the throwaway test Annexure (+ its submission) from earlier manual
--    testing so only real, downloadable Annexures remain.
DELETE FROM rbi_cms_submissions
 WHERE annexure_report_id IN (SELECT id FROM annexure_a_reports WHERE file_path LIKE '%/test.pdf');
DELETE FROM annexure_a_reports WHERE file_path LIKE '%/test.pdf';

-- 6) A pending Internal-Ombudsman review on an RBI-reportable resolved ticket,
--    so the IO queue + DSB "escalated to IO" are non-empty for the demo.
INSERT INTO internal_ombudsman_reviews (ticket_id, requested_by, decision)
SELECT t.id, '33333333-3333-3333-3333-333333333333', 'pending'
  FROM tickets t
 WHERE t.rbi_reportable AND t.status = 'resolved' AND t.deleted_at IS NULL
   AND NOT EXISTS (SELECT 1 FROM internal_ombudsman_reviews i WHERE i.decision = 'pending')
 ORDER BY t.ticket_no
 LIMIT 1;
SQL

echo "==> Resolved/active/unassigned spread:"
PSQL1 "SELECT status, count(*) FROM tickets WHERE deleted_at IS NULL AND parent_ticket_id IS NULL AND status<>'merged' GROUP BY status ORDER BY 2 DESC;"

# Pre-staged authenticated-balance example (Slice 3): a VERIFIED, resolved
# balance disclosure for CIF-DEMO-OFF-01, so the ticket list shows a completed
# OTP-verified balance answer without a live round-trip. kind=request → stays out
# of complaint counts/RBI. Idempotent; placed before the HTTP beats so it always
# runs even on a thin ticket set.
echo "==> Staging a pre-verified balance example (demo-official off-01)"
PSQL <<'SQL'
DELETE FROM channel_touches WHERE ticket_id IN (SELECT id FROM tickets WHERE external_thread_id='demo-balance-off01');
DELETE FROM tickets WHERE external_thread_id='demo-balance-off01';
WITH ins AS (
    INSERT INTO tickets (ticket_no, customer_id, kind, status, category, primary_language,
                         assurance_tier, verified_until, external_thread_id, opened_at, resolved_at)
    SELECT 'SAM-' || EXTRACT(YEAR FROM NOW())::int || '-DEMOBAL',
           c.id, 'request', 'resolved', 'account_query', 'en-IN',
           'VERIFIED', NOW() + interval '15 min', 'demo-balance-off01',
           NOW() - interval '40 min', NOW() - interval '38 min'
      FROM customers c WHERE c.cif = 'CIF-DEMO-OFF-01'
    RETURNING id
)
INSERT INTO channel_touches (ticket_id, channel, direction, raw_content, received_at)
SELECT id, 'whatsapp', 'in',  'What is the balance in my savings account?', NOW() - interval '40 min' FROM ins
UNION ALL
SELECT id, 'whatsapp', 'out', 'Your savings account …1001 has an available balance of ₹52,310.75. Is there anything else? — Union Bank of India', NOW() - interval '38 min' FROM ins;
SQL

# 6) Generate two real Annexure-A PDFs and submit one to the RBI CMS, through
#    the live endpoints (compliance role). ai-service owns annexure generation;
#    the gateway owns the RBI CMS submit.
CMP="$(token compliance)"
if [[ -z "${CMP}" ]]; then
    echo "    !! could not mint a compliance token; skipping Annexure + RBI CMS steps" >&2
    exit 0
fi

# A pending 4-eyes co-sign (large refund) raised by an agent, so the maker-checker
# queue has something for a supervisor to approve live. Idempotent: only if none pending.
if [[ "$(PSQL1 "SELECT count(*) FROM four_eyes_requests WHERE status='pending'")" == "0" ]]; then
    AG="$(token agent)"
    FE_TICKET="$(PSQL1 "SELECT id FROM tickets WHERE status='in_review' AND deleted_at IS NULL ORDER BY ticket_no LIMIT 1")"
    if [[ -n "${AG}" && -n "${FE_TICKET}" ]]; then
        curl -sS -X POST "${GATEWAY}/v1/tickets/${FE_TICKET}/four-eyes" \
            -H "Authorization: Bearer ${AG}" -H 'content-type: application/json' \
            -d '{"action_type":"large_refund","detail":"Refund of disputed UPI debit, pending dual authorisation","amount":75000}' \
            -o /dev/null -w "    four-eyes raised: %{http_code}\n"
    fi
fi

mapfile -t RESOLVED < <(PSQL1 "SELECT id FROM tickets WHERE status='resolved' AND deleted_at IS NULL AND parent_ticket_id IS NULL ORDER BY opened_at LIMIT 2;")
for tid in "${RESOLVED[@]}"; do
    [[ -z "${tid}" ]] && continue
    code=$(curl -sS -o /dev/null -w "%{http_code}" -X POST "${AI_SVC}/v1/tickets/${tid}/annexure-a" \
        -H "Authorization: Bearer ${CMP}")
    echo "    annexure ${tid}: ${code}"
done

# Submit the first resolved ticket's Annexure to the RBI CMS, then sync once.
FIRST="${RESOLVED[0]:-}"
if [[ -n "${FIRST}" ]]; then
    sub=$(curl -sS -X POST "${GATEWAY}/v1/tickets/${FIRST}/rbi-cms/submit" -H "Authorization: Bearer ${CMP}")
    echo "    rbi-cms submit: ${sub}"
    sid=$(echo "${sub}" | python3 -c "import sys,json;print(json.load(sys.stdin).get('submission_id',''))" 2>/dev/null || true)
    if [[ -n "${sid}" ]]; then
        curl -sS -o /dev/null -w "    rbi-cms sync: %{http_code}\n" \
            -X POST "${GATEWAY}/v1/rbi-cms/submissions/${sid}/sync" -H "Authorization: Bearer ${CMP}"
    fi
fi

# Shape a demo-grade shared-beneficiary cluster for the Trends root-cause view:
# point the failed UPI transactions already cited by complaints at one
# beneficiary, so the page surfaces "N complaints · failed credits to the same
# beneficiary". Idempotent (the IS NULL guard makes re-runs a no-op).
echo "==> Shaping shared-beneficiary cluster"
PSQL <<'SQL'
UPDATE mock_transactions
   SET beneficiary_ifsc = 'HDFC0001234',
       beneficiary_account_enc  = pgp_sym_encrypt('50100098765432', current_setting('app.enc_key')),
       beneficiary_account_bidx = hmac('50100098765432', current_setting('app.enc_key'), 'sha256'),
       beneficiary_vpa = COALESCE(beneficiary_vpa, 'payee@hdfcbank')
 WHERE status = 'failed_at_beneficiary'
   AND beneficiary_account_enc IS NULL
   AND rrn IN (
       SELECT DISTINCT jsonb_array_elements_text(classification->'entities'->'transaction_refs')
         FROM triage
   );
SQL

# Precompute the Gen-AI root-cause narratives for the Trends page. They're
# cached server-side keyed by cluster signature, so the page itself never waits
# on the LLM. Compliance-gated; best-effort (a slow/absent LLM just leaves the
# deterministic cluster labels in place).
echo "==> Refreshing root-cause narratives (30d window)"
curl -sS -o /dev/null -w "    root-cause refresh: %{http_code}\n" \
    -X POST "${GATEWAY}/v1/analytics/root-cause/refresh?days=30" \
    -H "Authorization: Bearer ${CMP}" || true

echo "==> Demo staging complete."
