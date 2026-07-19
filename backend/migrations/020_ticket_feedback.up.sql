-- Customer satisfaction (CSAT) captured on the public status page.
CREATE TABLE IF NOT EXISTS ticket_feedback (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id   UUID NOT NULL UNIQUE REFERENCES tickets(id) ON DELETE CASCADE,
    rating      SMALLINT NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment     TEXT,
    at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
