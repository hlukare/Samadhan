-- Agent presence / availability for workload balancing and claim-next.
-- A row per agent records their self-set availability; absence of a row means
-- 'offline'. Live workload is computed on read (count of open assigned tickets)
-- rather than stored, so it can never drift. The reassign / claim-next flows
-- reuse the existing ticket_assignments table (its reason enum already covers
-- 'initial_assignment' and 'reassignment_manual').
CREATE TABLE IF NOT EXISTS agent_presence (
    user_id           UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    status            VARCHAR(20) NOT NULL DEFAULT 'available'
                      CHECK (status IN ('available','busy','away','offline')),
    capacity          INTEGER NOT NULL DEFAULT 5 CHECK (capacity >= 0),
    status_changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE agent_presence IS 'Agent self-set availability for claim-next + workload balancing. No row = offline. Workload is computed on read, not stored.';
COMMENT ON COLUMN agent_presence.capacity IS 'Soft cap on concurrent open tickets the agent will take; surfaced for load balancing, not hard-enforced.';
