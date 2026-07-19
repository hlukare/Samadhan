-- Resolution playbooks: the data-driven SOP per complaint category (Ops Spec
-- §5 A/B/C + §12 case flows). These are the "next-best actions" surfaced as a
-- checklist on every ticket/incident — what the agent does to RESOLVE, not just
-- reply. A bank would configure these; we seed sensible RBI-grounded defaults.
--
-- Each step: {key, label, role, signal, detail}. `signal` auto-completes the
-- step from ticket state; 'manual' steps are checked off by the handler. Any
-- step is also manually checkable (override / mark-not-applicable).
--
-- Signals the backend understands:
--   otp_verified · reply_sent · ops_requested · ops_completed · card_block
--   four_eyes_approved · status_resolved · annexure · io_review · manual
--
-- Idempotent: ON CONFLICT (category) updates steps in place.

WITH flow_steps(flow, steps) AS (VALUES
  -- Class A — informational. Answer, don't action; no money moves.
  ('A', $$[
    {"key":"verify_identity","label":"Verify identity if account data is requested","role":"agent","signal":"otp_verified","detail":"OTP / last-4 before disclosing any account info. Skip for generic queries (branch hours, IFSC)."},
    {"key":"answer","label":"Answer via read-only lookup (no money movement)","role":"agent","signal":"reply_sent","detail":"Use balance/statement/IFSC tools; mask PII per role. AI may auto-send if purely informational."},
    {"key":"close","label":"Resolve (auto-closes after 7 days of silence)","role":"agent","signal":"status_resolved","detail":"Mark resolved once the query is answered."}
  ]$$::jsonb),

  -- Class B — dispute → downstream ops action. The reply is communication; the
  -- ops_action (chargeback / trace) is the actual resolution. AI never moves money.
  ('B', $$[
    {"key":"ack","label":"Acknowledge with the complaint reference","role":"agent","signal":"reply_sent","detail":"Numbered ack is sent automatically on lodgement."},
    {"key":"investigate","label":"Investigate: pull the transaction and cite the RBI rule","role":"agent","signal":"manual","detail":"check_transaction(RRN) + retrieve_policy; confirm the failure point and the applicable circular (e.g. UPI MD para 7.2)."},
    {"key":"raise_action","label":"Raise the downstream action (chargeback / trace)","role":"agent","signal":"ops_requested","detail":"Emits ops.action.requested; the bank system (Finacle/NPCI) executes it."},
    {"key":"cosign","label":"4-eyes co-sign if the refund exceeds rupees 50,000","role":"supervisor","signal":"four_eyes_approved","detail":"Required for money movement over the limit (Ops Spec §8). Tick to mark not-applicable."},
    {"key":"verify_done","label":"Verify the action completed before promising the customer","role":"agent","signal":"ops_completed","detail":"Confirm the ops action returned completed with a reference number."},
    {"key":"resolve_reply","label":"Send the resolution reply (+ delay compensation if applicable)","role":"agent","signal":"status_resolved","detail":"State the outcome and any RB-IOS compensation (rupees 100/day delay). Mark final."}
  ]$$::jsonb),

  -- Class C fraud — never auto; specialist + 4-eyes; card-block is the one
  -- allowed auto-action.
  ('C_FRAUD', $$[
    {"key":"card_block","label":"Block the card / channel immediately (automatic)","role":"system","signal":"card_block","detail":"Auto ops.action card_block on fraud — the only allowed auto-action."},
    {"key":"ack","label":"Acknowledge; advise NOT to share OTP / PIN / CVV","role":"agent","signal":"reply_sent","detail":"Reassure the customer; never request credentials back."},
    {"key":"investigate","label":"Investigate the disputed transaction(s)","role":"agent","signal":"manual","detail":"Identify channel + counterparty; check the 2FA/OTP trail and device."},
    {"key":"liability","label":"Assess customer liability per RBI (zero if reported within 3 days)","role":"agent","signal":"manual","detail":"Apply the RBI limited-liability circular; record the determination as a note."},
    {"key":"refund","label":"Raise refund / provisional credit with 4-eyes co-sign","role":"supervisor","signal":"four_eyes_approved","detail":"Money movement needs a checker; provisional credit within the mandated timeline."},
    {"key":"regulatory","label":"File the regulatory record (RBI-reportable)","role":"compliance","signal":"manual","detail":"Ensure it lands in the DSB/MIS return; Annexure-A on the final response."},
    {"key":"resolve_reply","label":"Send the resolution reply with outcome + compensation","role":"agent","signal":"status_resolved","detail":"State the credited amount and timelines."},
    {"key":"io","label":"If the customer rejects the resolution, route to Internal Ombudsman","role":"compliance","signal":"io_review","detail":"Auto-invoked when the bank's final response is rejected."}
  ]$$::jsonb),

  -- Class C KYC / deceased / mandate — specialist, document-driven.
  ('C_KYC', $$[
    {"key":"ack","label":"Acknowledge and list the documents required","role":"agent","signal":"reply_sent","detail":"Specify the exact KYC / re-KYC documents or steps."},
    {"key":"verify_docs","label":"Verify the submitted documents","role":"agent","signal":"manual","detail":"Validate against CKYC / branch records."},
    {"key":"update_record","label":"Raise the KYC update action","role":"agent","signal":"ops_requested","detail":"Routed to KYC ops; AI never edits the master record directly."},
    {"key":"cosign","label":"4-eyes for a sensitive change (deceased / mandate)","role":"supervisor","signal":"four_eyes_approved","detail":"Tick to mark not-applicable."},
    {"key":"resolve_reply","label":"Confirm completion to the customer","role":"agent","signal":"status_resolved","detail":"State what changed and the effective date."}
  ]$$::jsonb),

  -- Class C other / general grievance.
  ('C_OTHER', $$[
    {"key":"ack","label":"Acknowledge and clarify the grievance","role":"agent","signal":"reply_sent","detail":"Ask for specifics if the complaint is ambiguous."},
    {"key":"investigate","label":"Investigate with the relevant team","role":"agent","signal":"manual","detail":"Route or consult as needed; record findings as a note."},
    {"key":"cosign","label":"4-eyes if a privileged action is required","role":"supervisor","signal":"four_eyes_approved","detail":"Tick to mark not-applicable."},
    {"key":"resolve_reply","label":"Send the resolution reply","role":"agent","signal":"status_resolved","detail":"Close the loop with the customer."}
  ]$$::jsonb)
),
cat_flow(category, resolution_class, title, flow) AS (VALUES
  ('account_query',         'A','Account query — informational',      'A'),
  ('statement_request',     'A','Statement request — informational',  'A'),
  ('general_query',         'A','General query — informational',      'A'),
  ('fees_charges',          'A','Fees & charges query — informational','A'),
  ('upi_dispute',           'B','UPI dispute — chargeback',           'B'),
  ('atm_dispute',           'B','ATM dispute — chargeback',           'B'),
  ('card_dispute',          'B','Card dispute — chargeback',          'B'),
  ('neft_imps_dispute',     'B','NEFT/IMPS dispute — trace',          'B'),
  ('internet_banking_issue','B','Internet banking issue',             'B'),
  ('mobile_banking_issue',  'B','Mobile banking issue',               'B'),
  ('loan_grievance',        'B','Loan grievance',                     'B'),
  ('deposit_grievance',     'B','Deposit grievance',                  'B'),
  ('branch_service',        'B','Branch service grievance',           'B'),
  ('fraud_suspected',       'C','Suspected fraud — specialist + 4-eyes','C_FRAUD'),
  ('kyc_issue',             'C','KYC / mandate — specialist',         'C_KYC'),
  ('other',                 'C','General grievance',                  'C_OTHER')
)
INSERT INTO resolution_playbooks (category, resolution_class, title, steps)
SELECT cf.category, cf.resolution_class, cf.title, fs.steps
  FROM cat_flow cf
  JOIN flow_steps fs ON fs.flow = cf.flow
ON CONFLICT (category) DO UPDATE SET
    resolution_class = EXCLUDED.resolution_class,
    title            = EXCLUDED.title,
    steps            = EXCLUDED.steps,
    updated_at       = NOW();
