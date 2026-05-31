-- P1b reversal.

ALTER TABLE redaction_log
    DROP CONSTRAINT IF EXISTS redaction_log_redaction_kind_check;

ALTER TABLE redaction_log
    ADD CONSTRAINT redaction_log_redaction_kind_check
    CHECK (redaction_kind IN ('field_wipe', 'row_delete', 'tombstone'));

ALTER TABLE redaction_log
    ALTER COLUMN column_name TYPE VARCHAR(80);
