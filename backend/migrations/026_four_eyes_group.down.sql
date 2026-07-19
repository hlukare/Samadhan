ALTER TABLE four_eyes_requests DROP CONSTRAINT IF EXISTS four_eyes_scope_chk;
ALTER TABLE four_eyes_requests DROP COLUMN IF EXISTS incident_id;
ALTER TABLE four_eyes_requests ALTER COLUMN ticket_id SET NOT NULL;
ALTER TABLE four_eyes_requests DROP CONSTRAINT IF EXISTS four_eyes_requests_action_type_check;
ALTER TABLE four_eyes_requests ADD  CONSTRAINT four_eyes_requests_action_type_check
  CHECK (action_type IN ('manual_merge_override','close_without_reply','audit_redaction_edit',
                         'large_refund','class_b_auto_send_borderline'));
