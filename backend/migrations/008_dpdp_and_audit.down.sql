-- M6 reversal.

DROP TABLE IF EXISTS redaction_log;

DROP INDEX IF EXISTS idx_customers_erasure_pending;
ALTER TABLE customers
    DROP COLUMN IF EXISTS erasure_completed_at,
    DROP COLUMN IF EXISTS erasure_requested_at;
