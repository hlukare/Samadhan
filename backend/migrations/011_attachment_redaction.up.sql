-- P1b: attachment policy.
--
-- redaction_log now also records MinIO object deletions. The original column
-- sizes were sized for Postgres column names (~63 chars max); MinIO keys
-- run longer (`attachments/<channel>/yyyy/mm/dd/<64-char sha>.<ext>` is
-- ~85 chars). Widen column_name to a TEXT-equivalent and extend the
-- redaction_kind whitelist with the three MinIO-side outcomes.

ALTER TABLE redaction_log
    ALTER COLUMN column_name TYPE VARCHAR(512);

ALTER TABLE redaction_log
    DROP CONSTRAINT IF EXISTS redaction_log_redaction_kind_check;

ALTER TABLE redaction_log
    ADD CONSTRAINT redaction_log_redaction_kind_check
    CHECK (redaction_kind IN (
        'field_wipe',
        'row_delete',
        'tombstone',
        'object_deleted',
        'object_delete_failed',
        'object_delete_skipped'
    ));
