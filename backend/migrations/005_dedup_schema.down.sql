DROP TABLE IF EXISTS service_requests;
DROP TABLE IF EXISTS complaints_shadow;
DROP TABLE IF EXISTS complaints_raw_dedup;

ALTER TABLE channel_touches DROP COLUMN IF EXISTS assurance_tier;

ALTER TABLE tickets
    DROP COLUMN IF EXISTS assurance_tier,
    DROP COLUMN IF EXISTS ambiguous_identity,
    DROP COLUMN IF EXISTS secondary_intents,
    DROP COLUMN IF EXISTS related_ticket_id,
    DROP COLUMN IF EXISTS parent_ticket_id;

ALTER TABLE tickets DROP CONSTRAINT IF EXISTS tickets_status_check;
ALTER TABLE tickets ADD CONSTRAINT tickets_status_check
    CHECK (status IN ('open','triaged','assigned','in_review','awaiting_customer','awaiting_third_party','escalated','resolved','closed','withdrawn','rejected'));
