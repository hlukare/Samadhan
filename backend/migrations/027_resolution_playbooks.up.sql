-- Resolution playbooks (re-runnable): the data-driven SOP per complaint
-- category (Ops Spec §5 A/B/C + §12). Surfaced as the ticket/incident
-- next-steps checklist — the "next-best actions" the agent takes to RESOLVE.
CREATE TABLE IF NOT EXISTS resolution_playbooks (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    category         VARCHAR(40) UNIQUE NOT NULL,
    resolution_class VARCHAR(4) NOT NULL CHECK (resolution_class IN ('A','B','C')),
    title            VARCHAR(120) NOT NULL,
    steps            JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
DROP TRIGGER IF EXISTS trg_resolution_playbooks_updated_at ON resolution_playbooks;
CREATE TRIGGER trg_resolution_playbooks_updated_at BEFORE UPDATE ON resolution_playbooks
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Manual check-offs for steps with no auto-signal (signal=manual). Auto-signalled
-- steps derive done-state from ticket facts and are not written here.
CREATE TABLE IF NOT EXISTS ticket_playbook_progress (
    ticket_id    UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    step_key     VARCHAR(60) NOT NULL,
    completed_by UUID REFERENCES users(id) ON DELETE SET NULL,
    completed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    note         TEXT,
    PRIMARY KEY (ticket_id, step_key)
);
