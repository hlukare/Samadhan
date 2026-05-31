-- M1: complaint_categories lookup + tickets.category_id FK.
-- See docs/SAMADHAN-Operations-Spec.md §5 (Resolution Classes) and Appendix A.5.
--
-- resolution_class drives runtime behaviour:
--   A — Auto-resolvable           AI replies informationally
--   B — Auto-ack + ops action     AI acks; downstream ops actioner does the work
--   C — Always HITL               AI never sends; specialist + 4-eyes
--
-- Carried on the complaints.triaged.v1 event so downstream routers do not
-- need a DB round-trip.

CREATE TABLE IF NOT EXISTS complaint_categories (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code                VARCHAR(40) UNIQUE NOT NULL,  -- matches the enum in contracts/kafka + openapi
    display_name        VARCHAR(120) NOT NULL,
    resolution_class    CHAR(1) NOT NULL CHECK (resolution_class IN ('A', 'B', 'C')),
    default_severity    VARCHAR(4) NOT NULL CHECK (default_severity IN ('P0', 'P1', 'P2', 'P3', 'P4')),
    rbi_reportable_default BOOLEAN NOT NULL DEFAULT FALSE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE complaint_categories IS
    'Lookup for the 16 canonical complaint intent codes used by triage. '
    'resolution_class gates auto-send (Ops Spec §5); default_severity is the '
    'floor before rule-engine adjustments (Ops Spec §4).';

CREATE INDEX IF NOT EXISTS idx_complaint_categories_class ON complaint_categories(resolution_class);

ALTER TABLE tickets
    ADD COLUMN IF NOT EXISTS category_id UUID REFERENCES complaint_categories(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_tickets_category_id ON tickets(category_id) WHERE category_id IS NOT NULL;
