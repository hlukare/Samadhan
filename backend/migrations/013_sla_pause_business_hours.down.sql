DROP TABLE IF EXISTS business_holidays;
DROP INDEX IF EXISTS idx_tickets_sla_paused;
ALTER TABLE tickets DROP COLUMN IF EXISTS sla_warn_at;
ALTER TABLE tickets DROP COLUMN IF EXISTS sla_paused_at;
