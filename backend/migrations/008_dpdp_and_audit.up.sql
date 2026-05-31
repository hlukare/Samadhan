-- M6: DPDP erasure + audit-chain tombstones + PII matrix enforcement.
-- See docs/SAMADHAN-Operations-Spec.md sections 11.1 (PII matrix), 11.3 (DPDP
-- erasure), 11.4 (always-on audit guarantees) and Appendix A.5 M6.
--
-- Flow:
--   1. Compliance officer calls POST /v1/customers/{id}/erasure-request
--      -> customers.erasure_requested_at = NOW()
--      -> audit_events row (scope=system, action=erasure_requested) appended
--   2. After legal-hold window, the redaction-job binary sweeps eligible rows
--      -> wipes PII across channel_touches / draft_replies / tickets / identities / customers
--      -> writes one redaction_log row per (table, column) batch
--      -> writes a tombstone audit_events row that links to the redaction batch
--   3. Gateway responses pass through pii.MaskCustomer per role (Ops Spec 11.1)
--
-- audit_events itself is untouched; the hash chain is opaque to this migration.
-- We only add a link FROM redaction_log -> audit_events so a compliance
-- reviewer can prove the redaction was chained.

-- ---------- customers: erasure timestamps ----------

ALTER TABLE customers
    ADD COLUMN IF NOT EXISTS erasure_requested_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS erasure_completed_at TIMESTAMPTZ;

COMMENT ON COLUMN customers.erasure_requested_at IS
    'DPDP erasure trigger (Ops Spec 11.3). Set by compliance via POST /v1/customers/{id}/erasure-request.';
COMMENT ON COLUMN customers.erasure_completed_at IS
    'When the scheduled redaction job finished wiping this customer''s PII. NULL until the legal-hold window elapses and the job runs.';

CREATE INDEX IF NOT EXISTS idx_customers_erasure_pending
    ON customers(erasure_requested_at)
    WHERE erasure_requested_at IS NOT NULL AND erasure_completed_at IS NULL;

-- ---------- redaction_log ----------
-- One row per (customer, table, column-batch) wiped by the redaction job.
-- Enables forensic accounting: "show me what was redacted for customer X".
-- The audit_event_id is the hash-chained tombstone written in the same tx —
-- if the chain is verified later, the redaction is provably non-repudiable.

CREATE TABLE IF NOT EXISTS redaction_log (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id     UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    table_name      VARCHAR(80) NOT NULL,
    column_name     VARCHAR(80),                     -- NULL when the entire row is deleted (e.g. identities)
    redaction_kind  VARCHAR(20) NOT NULL
                    CHECK (redaction_kind IN ('field_wipe','row_delete','tombstone')),
    rows_affected   INTEGER NOT NULL DEFAULT 0 CHECK (rows_affected >= 0),
    audit_event_id  UUID REFERENCES audit_events(id) ON DELETE RESTRICT,
    performed_by    UUID REFERENCES users(id) ON DELETE SET NULL,   -- NULL = system / scheduled
    performed_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE redaction_log IS
    'Forensic log of DPDP redactions (Ops Spec 11.3). One row per (customer, table, column-batch). '
    'audit_event_id links to the hash-chained tombstone proving the redaction.';
CREATE INDEX IF NOT EXISTS idx_redaction_log_customer ON redaction_log(customer_id, performed_at DESC);
CREATE INDEX IF NOT EXISTS idx_redaction_log_audit    ON redaction_log(audit_event_id)
    WHERE audit_event_id IS NOT NULL;
