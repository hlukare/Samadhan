-- Seed the 16 canonical complaint categories with their Ops Spec §5 resolution class.
-- Idempotent: re-runnable via ON CONFLICT.
--
-- Codes must match the enum in:
--   contracts/kafka/complaints.triaged.v1.schema.json   (classification.category / primary_intent)
--   contracts/openapi/ai-service.v1.yaml                (TriageClassification.category / primary_intent)
--
-- Class mapping rationale:
--   account_query, statement_request, general_query, fees_charges       → A (informational, AI replies directly)
--   upi/atm/card/neft-imps disputes, internet/mobile banking issues,
--     loan/deposit grievances, branch_service                            → B (AI acks; ops actioner does the work in M2)
--   kyc_issue, fraud_suspected                                           → C (always HITL — never auto-send)
--   other                                                                → C (safety net — escalate when in doubt)

INSERT INTO complaint_categories (code, display_name, resolution_class, default_severity, rbi_reportable_default) VALUES
    ('upi_dispute',             'UPI Dispute',                'B', 'P1', TRUE),
    ('atm_dispute',             'ATM Dispute',                'B', 'P1', TRUE),
    ('card_dispute',            'Card Dispute',               'B', 'P1', TRUE),
    ('neft_imps_dispute',       'NEFT / IMPS Dispute',        'B', 'P1', TRUE),
    ('account_query',           'Account Query',              'A', 'P3', FALSE),
    ('kyc_issue',               'KYC Issue',                  'C', 'P2', FALSE),
    ('loan_grievance',          'Loan Grievance',             'B', 'P2', TRUE),
    ('deposit_grievance',       'Deposit Grievance',          'B', 'P2', TRUE),
    ('fraud_suspected',         'Fraud Suspected',            'C', 'P0', TRUE),
    ('internet_banking_issue',  'Internet Banking Issue',     'B', 'P2', FALSE),
    ('mobile_banking_issue',    'Mobile Banking Issue',       'B', 'P2', FALSE),
    ('branch_service',          'Branch Service',             'B', 'P2', FALSE),
    ('fees_charges',            'Fees & Charges',             'A', 'P3', FALSE),
    ('statement_request',       'Statement Request',          'A', 'P4', FALSE),
    ('general_query',           'General Query',              'A', 'P4', FALSE),
    ('other',                   'Other (Specialist Review)',  'C', 'P2', FALSE)
ON CONFLICT (code) DO UPDATE SET
    display_name           = EXCLUDED.display_name,
    resolution_class       = EXCLUDED.resolution_class,
    default_severity       = EXCLUDED.default_severity,
    rbi_reportable_default = EXCLUDED.rbi_reportable_default;
