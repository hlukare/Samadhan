-- SLA pause-on-customer-blocker + business-hours/holiday-aware clocks
-- (Ops Spec section 4: "SLA clock pauses only when the customer is the blocker"
--  and resolution/response windows are consumed in business time, not 24x7).
--
-- The scheduler is the single owner of these columns. sla_resolution_deadline /
-- sla_response_deadline already existed but were never populated; the scheduler
-- now fills them (the rest of the stack reads sla_resolution_deadline).

-- When the clock is paused (ticket sitting in awaiting_customer), the moment we
-- stopped consuming SLA time. NULL means the clock is running.
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS sla_paused_at TIMESTAMPTZ;

-- Pre-computed point at which the resolution clock is 75% consumed, in business
-- time. Stored (rather than derived) because the deadline is no longer a linear
-- function of opened_at once nights / weekends / holidays are skipped.
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS sla_warn_at TIMESTAMPTZ;

COMMENT ON COLUMN tickets.sla_paused_at IS 'Set while the SLA clock is paused on a customer blocker (status awaiting_customer); NULL when running. Owned by the scheduler.';
COMMENT ON COLUMN tickets.sla_warn_at   IS 'Business-time point at which the resolution clock crosses the breach-warning fraction. Owned by the scheduler.';

CREATE INDEX IF NOT EXISTS idx_tickets_sla_paused ON tickets(sla_paused_at) WHERE sla_paused_at IS NOT NULL;

-- Bank holiday calendar. Business-day arithmetic in the scheduler skips any date
-- present here (in addition to weekends). Editable by ops without a redeploy.
CREATE TABLE IF NOT EXISTS business_holidays (
    holiday_date DATE PRIMARY KEY,
    name         TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE business_holidays IS 'Bank holiday calendar. SLA business-time clocks skip these dates (plus weekends).';

-- A handful of 2026 holidays so the demo can show the clock skipping them.
INSERT INTO business_holidays (holiday_date, name) VALUES
    ('2026-01-26', 'Republic Day'),
    ('2026-03-06', 'Holi'),
    ('2026-05-01', 'Maharashtra Day'),
    ('2026-05-28', 'Bakri Id'),
    ('2026-08-15', 'Independence Day'),
    ('2026-10-02', 'Gandhi Jayanti'),
    ('2026-11-08', 'Diwali')
ON CONFLICT (holiday_date) DO NOTHING;
