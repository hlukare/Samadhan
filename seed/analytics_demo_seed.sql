-- ============================================================================
-- Analytics demo seed — rich synthetic complaints for the BI layer
-- ============================================================================
-- WHY: the base seed creates only a handful of complaints with NO geo/branch,
-- so the analytics filter + drill-down (city -> branch -> agent -> customer,
-- tier segments, category/channel breakdowns, 90-day trends) has nothing to
-- show. This script:
--   1. Backfills geo on existing real tickets from their customer's home branch.
--   2. Generates ~2,000 synthetic complaints spread realistically across
--      cities, branches, categories, channels, severities, tiers, agents and
--      the last 90 days (recent-skewed) + one deliberate surge for root-cause.
--   3. Creates a conversation + one inbound channel_touch per synthetic ticket
--      so the channel-mix chart / channel filter have real data.
--
-- SAFE TO RE-RUN: idempotent. All synthetic rows are tagged (ticket_no LIKE
-- 'SAM-AN-%', conversations.external_thread_id LIKE 'AN-%') and removed first.
-- Deterministic: setseed() makes random() repeatable run-to-run.
--
-- Apply:  make analytics-seed         (see seed/ANALYTICS_BACKFILL.md)
-- ============================================================================

BEGIN;

SELECT setseed(0.42);

-- ---- 0. idempotency: retire previously-generated synthetic rows -----------
-- The platform NEVER hard-deletes tickets: audit_events is append-only with a
-- RESTRICT FK, so any ticket the pipeline has audited cannot be removed. We
-- follow the system's own design and SOFT-DELETE (deleted_at) instead — that
-- instantly drops them from every analytics query (baseFilter: deleted_at IS
-- NULL) and from the scheduler's scan (also deleted_at IS NULL). Each run also
-- best-effort hard-deletes the never-processed subset (cascade clears children)
-- so orphans don't grow unbounded. Per-run tag on ticket_no avoids any unique
-- collision with retired rows.
UPDATE tickets
   SET deleted_at = NOW(), updated_at = NOW()
 WHERE ticket_no LIKE 'SAM-AN-%' AND deleted_at IS NULL;

-- hard-delete the ones with no append-only / RESTRICT children (CASCADE clears
-- the rest of their children automatically)
DELETE FROM tickets t
 WHERE t.ticket_no LIKE 'SAM-AN-%'
   AND NOT EXISTS (SELECT 1 FROM audit_events      ae WHERE ae.ticket_id = t.id)
   AND NOT EXISTS (SELECT 1 FROM outbound_messages om WHERE om.ticket_id = t.id)
   AND NOT EXISTS (SELECT 1 FROM annexure_a_reports ar WHERE ar.ticket_id = t.id);

DELETE FROM conversations
 WHERE external_thread_id LIKE 'AN-%'
   AND NOT EXISTS (SELECT 1 FROM channel_touches ct WHERE ct.conversation_id = conversations.id);

-- ---- 1. backfill geo on existing REAL tickets -----------------------------
-- Geo is canonicalised from the customer's home branch so the
-- branch -> city -> state hierarchy is always self-consistent.
UPDATE tickets t
   SET geo_city  = b.city,
       geo_state = b.state
  FROM customers c
  JOIN branches  b ON b.id = c.home_branch_id
 WHERE t.customer_id = c.id
   AND (t.geo_city IS NULL OR t.geo_state IS NULL);

-- ---- 2. generate synthetic complaints -------------------------------------
WITH agents AS (
    SELECT array_agg(id) AS ids, count(*)::int AS c
      FROM users WHERE deleted_at IS NULL
),
-- md5-shuffled, deterministically ordered customer list (even city spread)
cust AS (
    SELECT c.id AS customer_id, b.id AS branch_id, b.city, b.state,
           row_number() OVER (ORDER BY md5(c.id::text)) AS rn
      FROM customers c
      JOIN branches  b ON b.id = c.home_branch_id
     WHERE c.deleted_at IS NULL
),
ncust AS (SELECT count(*)::int AS n FROM cust),
-- 2,000 base rows + 200-row UPI surge in Mumbai over the last 7 days
seq AS (
    SELECT generate_series(1, 2000) AS n, false AS surge
    UNION ALL
    SELECT generate_series(2001, 2200) AS n, true AS surge
),
gen AS (
    SELECT
        s.n,
        s.surge,
        cu.customer_id,
        cu.city,
        cu.state,
        random() AS r_cat,
        random() AS r_sev,
        random() AS r_sent,
        random() AS r_chan,
        random() AS r_status,
        random() AS r_age,
        random() AS r_breach,
        -- per-row deterministic index so all agents are used (a scalar
        -- subquery with random() would be cached by the planner -> few agents).
        ag.ids[1 + (abs(hashtext(s.n::text || cu.customer_id::text)) % ag.c)] AS agent_id
      FROM seq s
      JOIN ncust ON true
      CROSS JOIN agents ag
      -- Concentrate the 2,200 complaints onto a ~600-customer pool (hashed, so
      -- deterministic) instead of 1:1. This creates realistic REPEAT
      -- complainers (~3-4 each, some VIP/WEALTH with many) so the customer
      -- report shows a real complaint history and the "flight risk" story lands.
      JOIN cust cu
        ON cu.rn = 1 + (abs(hashtext('cust' || s.n::text)) % LEAST(ncust.n, 600))
),
shaped AS (
    SELECT
        n, surge, customer_id, state, agent_id,
        -- surge rows are forced to Mumbai/UPI/recent for the root-cause demo
        CASE WHEN surge THEN 'Mumbai' ELSE city END AS geo_city,
        CASE WHEN surge THEN 'Maharashtra' ELSE state END AS geo_state,
        CASE
            WHEN surge THEN 'upi_dispute'
            ELSE (ARRAY[
                'upi_dispute','upi_dispute','card_dispute','fraud_suspected',
                'neft_imps_dispute','atm_dispute','mobile_banking_issue',
                'internet_banking_issue','account_query','fees_charges',
                'loan_grievance','kyc_issue','deposit_grievance',
                'branch_service','statement_request','other'
            ])[1 + floor(r_cat * 16)::int]
        END AS category,
        -- severity weighted toward P2/P3
        (CASE
            WHEN r_sev < 0.05 THEN 'P0'
            WHEN r_sev < 0.20 THEN 'P1'
            WHEN r_sev < 0.55 THEN 'P2'
            WHEN r_sev < 0.85 THEN 'P3'
            ELSE 'P4'
        END) AS severity,
        r_sent, r_chan, r_status, r_age, r_breach,
        -- recent-skewed age; surge rows clustered into the last 7 days
        CASE
            WHEN surge THEN NOW() - make_interval(days => (r_age * 7)::int,
                                                   hours => floor(random() * 24)::int)
            ELSE NOW() - make_interval(days => floor(r_age * r_age * 90)::int,
                                       hours => floor(random() * 24)::int)
        END AS opened_at
      FROM gen
)
, ins_tickets AS (
    INSERT INTO tickets (
        ticket_no, customer_id, kind, status, category, category_id, severity, sentiment,
        primary_language, geo_city, geo_state, assigned_to, assigned_at,
        assurance_tier, opened_at, resolved_at, closed_at,
        sla_resolution_deadline, sla_breach_count, updated_at
    )
    SELECT
        -- per-run tag (now() is stable within the txn) avoids unique-collision
        -- with soft-deleted rows from previous runs.
        'SAM-AN-' || to_char(now(), 'MMDDHH24MI') || '-' || lpad(n::text, 5, '0'),
        customer_id,
        'complaint',
        -- TERMINAL ONLY: synthetic tickets are completed history. Non-terminal
        -- statuses would be picked up by the scheduler (SLA escalation +
        -- supervisor reassignment), overwriting these distributions. The live
        -- queue (open/escalated/at-risk) is driven by the real seeded tickets.
        (CASE WHEN r_status < 0.6 THEN 'resolved' ELSE 'closed' END),
        category,
        -- category_id FK so resolution_class metrics (auto-resolution, A/B/C mix) work
        (SELECT id FROM complaint_categories cc WHERE cc.code = shaped.category),
        severity,
        -- sentiment correlated with severity: worse severity -> angrier
        (CASE
            WHEN severity IN ('P0','P1') THEN
                (ARRAY['angry','frustrated','anxious','frustrated'])[1 + floor(r_sent * 4)::int]
            WHEN severity = 'P2' THEN
                (ARRAY['frustrated','anxious','neutral','frustrated'])[1 + floor(r_sent * 4)::int]
            ELSE
                (ARRAY['neutral','neutral','polite','appreciative'])[1 + floor(r_sent * 4)::int]
        END),
        'en-IN',
        geo_city,
        geo_state,
        agent_id,
        opened_at,
        'VERIFIED',
        opened_at,
        -- resolved_at: every terminal ticket has one, after opened_at
        opened_at + make_interval(hours => 1 + floor(random() * 96)::int),
        -- closed_at: only for 'closed' status, on/after resolved_at
        CASE
            WHEN r_status >= 0.6
            THEN opened_at + make_interval(hours => 96 + floor(random() * 72)::int)
            ELSE NULL
        END,
        -- SLA resolution deadline scaled by severity
        opened_at + make_interval(hours => (CASE severity
            WHEN 'P0' THEN 4 WHEN 'P1' THEN 8 WHEN 'P2' THEN 24
            WHEN 'P3' THEN 48 ELSE 72 END)),
        -- ~15% breached
        CASE WHEN r_breach < 0.15 THEN 1 ELSE 0 END,
        NOW()
    FROM shaped
    RETURNING id, ticket_no, customer_id, opened_at, category
)
-- ---- 3. one conversation + inbound channel_touch per synthetic ticket -----
, ins_conv AS (
    INSERT INTO conversations (customer_id, channel, external_thread_id)
    SELECT
        customer_id,
        (ARRAY['whatsapp','whatsapp','email','telegram','internet_banking',
               'mobile_app','twitter','ivr'])[1 + (abs(hashtext(id::text)) % 8)],
        'AN-' || ticket_no
    FROM ins_tickets
    RETURNING id AS conv_id, external_thread_id, channel, customer_id
)
INSERT INTO channel_touches (
    ticket_id, conversation_id, channel, direction, raw_content, received_at
)
SELECT
    t.id,
    cv.conv_id,
    cv.channel,
    'in',
    -- realistic per-category complaint text so the customer report / ticket
    -- list reads like real grievances rather than a placeholder.
    CASE t.category
        WHEN 'upi_dispute'            THEN 'UPI payment was debited but the beneficiary was not credited; requesting reversal.'
        WHEN 'card_dispute'           THEN 'A card transaction I do not recognise appears on my statement; please investigate.'
        WHEN 'fraud_suspected'        THEN 'Suspected fraudulent transaction on my account; please block and refund.'
        WHEN 'neft_imps_dispute'      THEN 'NEFT/IMPS transfer failed but the amount was debited; beneficiary not credited.'
        WHEN 'atm_dispute'            THEN 'ATM did not dispense cash but my account was debited.'
        WHEN 'mobile_banking_issue'   THEN 'Mobile banking app keeps failing when I try to transact.'
        WHEN 'internet_banking_issue' THEN 'Unable to log in / complete transactions on net banking.'
        WHEN 'kyc_issue'              THEN 'My KYC update is pending and the account is partially frozen.'
        WHEN 'loan_grievance'         THEN 'Discrepancy in my loan EMI / statement that needs correction.'
        WHEN 'deposit_grievance'      THEN 'Interest / maturity amount on my deposit looks incorrect.'
        WHEN 'fees_charges'           THEN 'Unexpected charges were debited; requesting an explanation and reversal.'
        WHEN 'account_query'          THEN 'Query regarding my account balance / statement.'
        WHEN 'branch_service'         THEN 'Poor service experience at the branch; raising a complaint.'
        WHEN 'statement_request'      THEN 'Requesting an account statement for the recent period.'
        ELSE 'Raising a grievance regarding my account.'
    END,
    t.opened_at
FROM ins_tickets t
JOIN ins_conv cv ON cv.external_thread_id = 'AN-' || t.ticket_no;

COMMIT;

-- ---- verification (printed when run interactively) -------------------------
SELECT 'synthetic complaints'      AS metric, count(*)::text AS value FROM tickets WHERE ticket_no LIKE 'SAM-AN-%'
UNION ALL SELECT 'distinct cities',  count(DISTINCT geo_city)::text  FROM tickets WHERE ticket_no LIKE 'SAM-AN-%'
UNION ALL SELECT 'distinct categories', count(DISTINCT category)::text FROM tickets WHERE ticket_no LIKE 'SAM-AN-%'
UNION ALL SELECT 'with channel touch', count(*)::text FROM channel_touches ct JOIN tickets t ON t.id=ct.ticket_id WHERE t.ticket_no LIKE 'SAM-AN-%'
UNION ALL SELECT 'resolved',         count(*)::text FROM tickets WHERE ticket_no LIKE 'SAM-AN-%' AND status='resolved'
UNION ALL SELECT 'breached',         count(*)::text FROM tickets WHERE ticket_no LIKE 'SAM-AN-%' AND sla_breach_count>0;
