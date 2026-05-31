DROP TABLE IF EXISTS draft_edits;
DROP TABLE IF EXISTS four_eyes_requests;
DROP TABLE IF EXISTS internal_ombudsman_reviews;

ALTER TABLE escalations DROP COLUMN IF EXISTS escalation_to_role;

ALTER TABLE escalations ALTER COLUMN to_user_id SET NOT NULL;

ALTER TABLE escalations DROP CONSTRAINT IF EXISTS escalations_reason_check;
ALTER TABLE escalations ADD CONSTRAINT escalations_reason_check
    CHECK (reason IN ('sla_breach_imminent','sla_breach','severity_increase','manual_supervisor','manual_agent','customer_request','regulatory_priority','fraud_suspected'));

ALTER TABLE escalations DROP CONSTRAINT IF EXISTS escalations_escalation_level_check;
ALTER TABLE escalations ADD CONSTRAINT escalations_escalation_level_check
    CHECK (escalation_level BETWEEN 1 AND 5);
