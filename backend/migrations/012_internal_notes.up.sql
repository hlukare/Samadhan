-- Internal notes: agent-only private comments on a ticket. Not customer-
-- facing, never dispatched. Part of the manual agent workspace.
CREATE TABLE internal_notes (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    author_user_id  UUID REFERENCES users(id) ON DELETE SET NULL,
    author_role     VARCHAR(40),
    body            TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_internal_notes_ticket ON internal_notes(ticket_id, created_at);

COMMENT ON TABLE internal_notes IS 'Agent-only private comments on a ticket (manual workspace). Never customer-facing.';
