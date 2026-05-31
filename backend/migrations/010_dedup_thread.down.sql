-- M19 reversal.

DROP INDEX IF EXISTS idx_channel_touches_thread;
DROP INDEX IF EXISTS idx_tickets_open_thread;
ALTER TABLE tickets         DROP COLUMN IF EXISTS external_thread_id;
ALTER TABLE channel_touches DROP COLUMN IF EXISTS external_thread_id;
