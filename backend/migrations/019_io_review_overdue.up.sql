-- Allow the scheduler to escalate Internal Ombudsman reviews left undecided
-- past the mandated window (RBI IO Directions decision timeline).
ALTER TABLE escalations DROP CONSTRAINT IF EXISTS escalations_reason_check;
ALTER TABLE escalations ADD CONSTRAINT escalations_reason_check CHECK (reason IN (
    'sla_breach_imminent','sla_breach','severity_increase',
    'manual_supervisor','manual_agent','customer_request',
    'regulatory_priority','fraud_suspected',
    'class_c_unpicked','low_ai_confidence','reopen_repeated',
    'customer_rejection','legal_threat','io_review_overdue'));
