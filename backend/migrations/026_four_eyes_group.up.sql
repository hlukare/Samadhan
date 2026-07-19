-- Four-eyes goes group-scoped: a bulk_group_reply co-sign covers an incident
-- (a group of tickets), so ticket_id becomes nullable and an incident_id is added.
ALTER TABLE four_eyes_requests DROP CONSTRAINT IF EXISTS four_eyes_requests_action_type_check;
ALTER TABLE four_eyes_requests ADD  CONSTRAINT four_eyes_requests_action_type_check
  CHECK (action_type IN ('manual_merge_override','close_without_reply','audit_redaction_edit',
                         'large_refund','class_b_auto_send_borderline','bulk_group_reply'));
ALTER TABLE four_eyes_requests ALTER COLUMN ticket_id DROP NOT NULL;
ALTER TABLE four_eyes_requests ADD COLUMN IF NOT EXISTS incident_id UUID REFERENCES incidents(id) ON DELETE CASCADE;
ALTER TABLE four_eyes_requests DROP CONSTRAINT IF EXISTS four_eyes_scope_chk;
ALTER TABLE four_eyes_requests ADD  CONSTRAINT four_eyes_scope_chk CHECK (ticket_id IS NOT NULL OR incident_id IS NOT NULL);
