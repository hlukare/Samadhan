-- M3: dedup-hardening schema deltas.
-- See docs/SAMADHAN-Operations-Spec.md §3 (Dedup & Unify) and Appendix A.5 M3.

-- ---------- tickets — child/related links + multi-label + assurance --------

ALTER TABLE tickets
    ADD COLUMN IF NOT EXISTS parent_ticket_id   UUID REFERENCES tickets(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS related_ticket_id  UUID REFERENCES tickets(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS secondary_intents  JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS ambiguous_identity BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS assurance_tier     VARCHAR(20) NOT NULL DEFAULT 'STUB'
        CHECK (assurance_tier IN ('ANONYMOUS','STUB','VERIFIED'));

CREATE INDEX IF NOT EXISTS idx_tickets_parent   ON tickets(parent_ticket_id) WHERE parent_ticket_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_tickets_related  ON tickets(related_ticket_id) WHERE related_ticket_id IS NOT NULL;

-- Status 'merged' = this ticket was absorbed into its parent (Ops Spec §3 rule 3).
-- Drop + recreate the CHECK because Postgres can't extend an enum-style check in place.
ALTER TABLE tickets DROP CONSTRAINT IF EXISTS tickets_status_check;
ALTER TABLE tickets ADD CONSTRAINT tickets_status_check
    CHECK (status IN ('open','triaged','assigned','in_review','awaiting_customer','awaiting_third_party','escalated','resolved','closed','withdrawn','rejected','merged'));

-- ---------- channel_touches — assurance per touch ----------

ALTER TABLE channel_touches
    ADD COLUMN IF NOT EXISTS assurance_tier VARCHAR(20)
        CHECK (assurance_tier IS NULL OR assurance_tier IN ('ANONYMOUS','STUB','VERIFIED'));

-- ---------- complaints_raw_dedup — webhook idempotency log ----------

CREATE TABLE IF NOT EXISTS complaints_raw_dedup (
    dedup_key    CHAR(64) PRIMARY KEY,            -- sha256 hex of (channel + external_id)
    channel      VARCHAR(40) NOT NULL,
    external_id  VARCHAR(255) NOT NULL,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE complaints_raw_dedup IS
    'Idempotency log for inbound channel adapters. Insert-or-skip guards Ops Spec §1 against webhook retries.';
CREATE INDEX IF NOT EXISTS idx_complaints_raw_dedup_seen ON complaints_raw_dedup(first_seen_at);

-- ---------- complaints_shadow — dropped raw events ----------

CREATE TABLE IF NOT EXISTS complaints_shadow (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    channel      VARCHAR(40) NOT NULL,
    external_id  VARCHAR(255),
    reason       VARCHAR(40) NOT NULL
                 CHECK (reason IN ('duplicate','spam','rate_capped','auto_reply','attachment_rejected','not_a_complaint','unparseable')),
    payload      JSONB NOT NULL,
    received_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE complaints_shadow IS
    'Raw events the ingest layer dropped before ticket creation (Ops Spec §1). Kept for forensics + tuning.';
CREATE INDEX IF NOT EXISTS idx_complaints_shadow_reason ON complaints_shadow(reason, received_at);

-- ---------- service_requests — non-complaint intent-gate misses ----------

CREATE TABLE IF NOT EXISTS service_requests (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id            UUID REFERENCES customers(id) ON DELETE SET NULL,
    channel                VARCHAR(40) NOT NULL,
    raw_text               TEXT NOT NULL,
    intent                 VARCHAR(40),
    fulfilled_at           TIMESTAMPTZ,
    masked_response_hash   CHAR(64),
    received_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE service_requests IS
    'Inbound messages classified as service_request (balance / statement / IFSC etc.) — handled directly by AI, never become tickets. Ops Spec §1.';
CREATE INDEX IF NOT EXISTS idx_service_requests_customer ON service_requests(customer_id, received_at);
