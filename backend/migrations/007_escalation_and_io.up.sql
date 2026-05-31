-- M5: escalation triggers + Internal Ombudsman + 4-eyes co-sign + draft edits.
-- See docs/SAMADHAN-Operations-Spec.md section 8 (Escalation) and Appendix A.5 M5.
--
-- Ladder (Ops Spec section 8):
--   agent -> senior_agent -> supervisor -> ops_manager -> compliance
--           -> branch_head -> internal_ombudsman -> (external RBI IO)
--
-- Trigger reasons (Ops Spec section 8):
--   sla_breach_imminent / sla_breach   (existing)
--   manual_supervisor / manual_agent   (existing)
--   customer_request                   (existing — "I want a supervisor")
--   regulatory_priority                (existing — regulator keyword)
--   fraud_suspected                    (existing)
--   class_c_unpicked                   (new — class C ticket sat > 15 min)
--   low_ai_confidence                  (new — auto_send_score < 0.5)
--   reopen_repeated                    (new — 2+ reopens of the same ticket)
--   customer_rejection                 (new — final response rejected by customer)
--   legal_threat                       (new — consumer-court / legal-notice keyword)

-- ---------- widen escalations to match the section 8 ladder ----------

ALTER TABLE escalations
    ALTER COLUMN to_user_id DROP NOT NULL;

ALTER TABLE escalations
    ADD COLUMN IF NOT EXISTS escalation_to_role VARCHAR(40)
        CHECK (escalation_to_role IS NULL OR escalation_to_role IN (
            'senior_agent','supervisor','ops_manager','compliance',
            'branch_head','internal_ombudsman','external_rbi_io'));

ALTER TABLE escalations DROP CONSTRAINT IF EXISTS escalations_reason_check;
ALTER TABLE escalations ADD CONSTRAINT escalations_reason_check
    CHECK (reason IN (
        'sla_breach_imminent','sla_breach','severity_increase',
        'manual_supervisor','manual_agent','customer_request',
        'regulatory_priority','fraud_suspected',
        'class_c_unpicked','low_ai_confidence','reopen_repeated',
        'customer_rejection','legal_threat'));

ALTER TABLE escalations DROP CONSTRAINT IF EXISTS escalations_escalation_level_check;
ALTER TABLE escalations ADD CONSTRAINT escalations_escalation_level_check
    CHECK (escalation_level BETWEEN 1 AND 7);

CREATE INDEX IF NOT EXISTS idx_escalations_ticket_at ON escalations(ticket_id, at DESC);

-- ---------- internal_ombudsman_reviews ----------
-- RBI mandates banks above a size threshold have an internal IO who reviews
-- complaints rejected by the bank BEFORE the customer can approach the
-- external RBI Banking Ombudsman. Each row is one review pass.

CREATE TABLE IF NOT EXISTS internal_ombudsman_reviews (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    requested_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    requested_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    reviewer_id     UUID REFERENCES users(id) ON DELETE SET NULL,
    decision        VARCHAR(20)
                    CHECK (decision IS NULL OR decision IN ('pending','upheld','reversed','partially_reversed')),
    decided_at      TIMESTAMPTZ,
    rationale       TEXT,
    customer_notified_at TIMESTAMPTZ
);
COMMENT ON TABLE internal_ombudsman_reviews IS
    'Internal Ombudsman pass (Ops Spec section 8). Created when a customer '
    'rejects the bank-side final resolution. Decision upheld -> customer may approach external RBI IO.';
CREATE INDEX IF NOT EXISTS idx_io_reviews_ticket_at ON internal_ombudsman_reviews(ticket_id, requested_at DESC);
CREATE INDEX IF NOT EXISTS idx_io_reviews_pending   ON internal_ombudsman_reviews(decision)
    WHERE decision IS NULL OR decision = 'pending';

-- ---------- four_eyes_requests ----------
-- Ops Spec section 8 lists actions that require supervisor co-sign:
--   manual ticket merge override, close-without-reply, audit redaction edit,
--   refunds > 50k, borderline class-B auto-send approval.
-- Each row is one pending approval; supervisor approves/denies it before
-- the action is committed.

CREATE TABLE IF NOT EXISTS four_eyes_requests (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    action_type     VARCHAR(40) NOT NULL
                    CHECK (action_type IN (
                        'manual_merge_override','close_without_reply',
                        'audit_redaction_edit','large_refund','class_b_auto_send_borderline')),
    action_payload  JSONB NOT NULL DEFAULT '{}'::jsonb,
    requested_by    UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    requested_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    status          VARCHAR(20) NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending','approved','denied','withdrawn','expired')),
    approver_id     UUID REFERENCES users(id) ON DELETE SET NULL,
    approved_at     TIMESTAMPTZ,
    note            TEXT
);
COMMENT ON TABLE four_eyes_requests IS
    'Supervisor co-sign queue. Ops Spec section 8 hard rule: certain actions never '
    'commit without a second pair of eyes.';
CREATE INDEX IF NOT EXISTS idx_four_eyes_pending ON four_eyes_requests(status, requested_at)
    WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_four_eyes_ticket  ON four_eyes_requests(ticket_id, requested_at DESC);

-- ---------- draft_edits ----------
-- Captures agent edits to AI-generated draft replies (Ops Spec section 10).
-- Weekly batch reviewed offline; corrections feed the fine-tune corpus.

CREATE TABLE IF NOT EXISTS draft_edits (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    draft_id        UUID NOT NULL REFERENCES draft_replies(id) ON DELETE CASCADE,
    edited_by       UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    before_text     TEXT NOT NULL,
    after_text      TEXT NOT NULL,
    edit_kind       VARCHAR(20) NOT NULL DEFAULT 'rewrite'
                    CHECK (edit_kind IN ('rewrite','tone_softening','factual_fix','translation_fix','rejection')),
    at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE draft_edits IS
    'Agent corrections to AI-generated drafts. Audit + future fine-tune corpus.';
CREATE INDEX IF NOT EXISTS idx_draft_edits_draft ON draft_edits(draft_id, at);
CREATE INDEX IF NOT EXISTS idx_draft_edits_at    ON draft_edits(at);
