-- Slice 2 (design §4): query vs complaint as a first-class kind.
-- A complaint alleges a deficiency in service; a request is a pure query.
-- Requests are auto-closed and excluded from grievance queues / complaint
-- counts / RBI reporting. Default 'complaint' so existing rows stay grievances
-- (bias to complaint).
ALTER TABLE tickets
    ADD COLUMN IF NOT EXISTS kind VARCHAR(20) NOT NULL DEFAULT 'complaint'
    CHECK (kind IN ('complaint','request'));

-- Grievance views filter on kind=complaint; index the common case.
CREATE INDEX IF NOT EXISTS idx_tickets_kind ON tickets(kind);
