-- RBI CMS two-way: track the outbound submission of an Annexure-A to the RBI
-- Complaint Management System and the status synced back from it. (The inbound
-- direction — RBI CMS -> us — already exists via ingestion-rbi-cms.) The
-- annexure_a_reports stub columns (submitted_to_rbi / submitted_at /
-- rbi_acknowledgement_no) are kept in sync for the ticket-detail view; this
-- table carries the richer lifecycle (status, last_synced_at, errors).
CREATE TABLE IF NOT EXISTS rbi_cms_submissions (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id          UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    annexure_report_id UUID REFERENCES annexure_a_reports(id) ON DELETE SET NULL,
    cms_submission_id  VARCHAR(120),
    status             VARCHAR(30) NOT NULL DEFAULT 'submitted'
                       CHECK (status IN ('submitted','received','under_review','resolved','closed','failed')),
    submitted_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    submitted_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_synced_at     TIMESTAMPTZ,
    error_message      TEXT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (ticket_id)
);

CREATE INDEX IF NOT EXISTS idx_rbi_cms_submissions_status ON rbi_cms_submissions(status);

COMMENT ON TABLE rbi_cms_submissions IS 'Outbound Annexure-A submissions to the RBI CMS + synced status. One per ticket (re-submit updates).';
