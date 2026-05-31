-- M2: ops_actions + promised_actions.
-- See docs/SAMADHAN-Operations-Spec.md §5 (Resolution Classes — class B) and §9.
--
-- ops_actions tracks downstream banking actions that a class-B triage
-- request kicks off (chargeback, card_block, NEFT trace, loan review, ...).
-- The ai-service / ticket-svc emits an ops.action.requested.v1 event; a
-- mock ops-actioner closes it with ops.action.completed.v1. Every state
-- transition writes here.
--
-- promised_actions tracks deferred commitments made in a reply ("we'll
-- credit by 5pm tomorrow"). SLA engine will watch the deadline column.
-- For M2 this table exists but is empty — populated once the AI drafting
-- pipeline lands (later milestone).

CREATE TABLE IF NOT EXISTS ops_actions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    kind            VARCHAR(40) NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'requested'
                    CHECK (status IN ('requested','authorised','in_progress','completed','failed','cancelled')),
    request_payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    result_payload  JSONB,
    authorised_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    authorised_at   TIMESTAMPTZ,
    requested_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at    TIMESTAMPTZ,
    failed_reason   TEXT
);

COMMENT ON TABLE ops_actions IS
    'Lifecycle of a downstream banking action emitted by class-B triage. '
    'Authoritative state — Kafka events are the transport but this table is the system of record.';

CREATE INDEX IF NOT EXISTS idx_ops_actions_ticket  ON ops_actions(ticket_id, requested_at);
CREATE INDEX IF NOT EXISTS idx_ops_actions_pending ON ops_actions(status, requested_at)
    WHERE status NOT IN ('completed','failed','cancelled');

CREATE TABLE IF NOT EXISTS promised_actions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    kind            VARCHAR(40) NOT NULL,
    description     TEXT,
    deadline        TIMESTAMPTZ NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending','fulfilled','breached','cancelled')),
    fulfilled_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE promised_actions IS
    'Deferred-action promises made in customer replies. Watched by the SLA engine; '
    'missed deadlines auto-escalate (Ops Spec §6).';

CREATE INDEX IF NOT EXISTS idx_promised_actions_deadline ON promised_actions(deadline)
    WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_promised_actions_ticket   ON promised_actions(ticket_id);
