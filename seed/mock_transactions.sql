-- Demo transactions used by the M8 `check_transaction(rrn)` agent tool.
-- RRNs are stable so smoke tests can refer to them by hand. Each line
-- exercises a distinct customer-facing failure mode the agent has to
-- explain in its reply.
--
-- Idempotent — re-run safe.

-- beneficiary_account is encrypted at rest: the literal rows below carry it as
-- plaintext, and the wrapping SELECT encrypts it (+ blind index) on insert.
INSERT INTO mock_transactions (
    rrn, customer_id, txn_type, amount_paise, status, failure_reason,
    beneficiary_vpa, beneficiary_account_enc, beneficiary_account_bidx, beneficiary_ifsc,
    initiated_at, settled_at, reversed_at
)
SELECT rrn, customer_id::uuid, txn_type, amount_paise, status, failure_reason,
       beneficiary_vpa,
       pgp_sym_encrypt(beneficiary_account, current_setting('app.enc_key')),
       hmac(beneficiary_account, current_setting('app.enc_key'), 'sha256'),
       beneficiary_ifsc,
       initiated_at::timestamptz, settled_at::timestamptz, reversed_at::timestamptz
  FROM (VALUES
-- ============================================================================
-- HAND-CURATED RRNs — referenced by smoke tests + demo_tickets.sh by name.
-- ============================================================================

-- UPI, failed at beneficiary bank — classic chargeback scenario.
('UPI-2026-100001', NULL, 'upi', 150000, 'failed_at_beneficiary',
 'Beneficiary bank rejected: invalid VPA',
 'wrong@upi', NULL, NULL,
 '2026-05-17 10:14:00+05:30', NULL, NULL),

-- UPI, debited from remitter but never credited at beneficiary — auto-reversed late.
('UPI-2026-100002', NULL, 'upi', 99900, 'reversed',
 'Auto-reversed by NPCI on T+1; benefited bank settlement gap',
 'genuine@axisbank', NULL, NULL,
 '2026-05-16 09:02:00+05:30', NULL, '2026-05-17 09:05:00+05:30'),

-- UPI, success.
('UPI-2026-100003', NULL, 'upi', 50000, 'success', NULL,
 'merchant@ybl', NULL, NULL,
 '2026-05-17 11:30:00+05:30', '2026-05-17 11:30:02+05:30', NULL),

-- IMPS, failed (beneficiary IFSC invalid).
('IMPS-2026-200001', NULL, 'imps', 1000000, 'failed_at_beneficiary',
 'Beneficiary IFSC invalid',
 NULL, '0123456789012', 'WRNGIFSC123',
 '2026-05-17 13:45:00+05:30', NULL, NULL),

-- IMPS, success.
('IMPS-2026-200002', NULL, 'imps', 250000, 'success', NULL,
 NULL, '9988776655443', 'UBIN0530166',
 '2026-05-15 08:10:00+05:30', '2026-05-15 08:10:04+05:30', NULL),

-- NEFT, pending (typical for inter-bank > 8pm cutoff).
('NEFT-2026-300001', NULL, 'neft', 5000000, 'pending',
 'Initiated after NEFT batch cutoff; will settle next batch',
 NULL, '1122334455667', 'HDFC0000123',
 '2026-05-17 21:05:00+05:30', NULL, NULL),

-- ATM, cash not dispensed but account debited — TAT compensation due.
('ATM-2026-400001', NULL, 'atm_withdrawal', 500000, 'failed_at_remitter',
 'ATM journal: dispenser error code 32; cash not dispensed',
 NULL, NULL, NULL,
 '2026-05-14 19:22:00+05:30', NULL, NULL),

-- Card POS, success.
('POS-2026-500001', NULL, 'card_pos', 230000, 'success', NULL,
 NULL, NULL, NULL,
 '2026-05-16 18:40:00+05:30', '2026-05-16 18:40:01+05:30', NULL),

-- Card e-comm, failed timeout.
('ECOM-2026-500002', NULL, 'card_ecom', 175000, 'failed_timeout',
 '3DS verification timed out at issuer',
 NULL, NULL, NULL,
 '2026-05-17 16:11:00+05:30', NULL, NULL),

-- UPI, success small.
('UPI-2026-100004', NULL, 'upi', 12000, 'success', NULL,
 'shop@paytm', NULL, NULL,
 '2026-05-17 08:15:00+05:30', '2026-05-17 08:15:01+05:30', NULL),

-- ============================================================================
-- DEMO BATCH — referenced by seed/demo_tickets.sh complaint bodies.
-- ============================================================================
-- UPI failed-at-beneficiary spread across cities for cluster-detector.
('UPI-2026-100005', NULL, 'upi', 200000, 'failed_at_beneficiary',
 'Beneficiary bank rejected: account closed',
 'shop@okhdfc', NULL, NULL,
 '2026-05-18 09:12:00+05:30', NULL, NULL),
('UPI-2026-100006', NULL, 'upi', 75000, 'failed_at_beneficiary',
 'Beneficiary bank rejected: invalid VPA',
 'merchant@okaxis', NULL, NULL,
 '2026-05-18 09:18:00+05:30', NULL, NULL),
('UPI-2026-100007', NULL, 'upi', 125000, 'failed_at_beneficiary',
 'Beneficiary bank timeout',
 'fruitwala@upi', NULL, NULL,
 '2026-05-18 09:25:00+05:30', NULL, NULL),
('UPI-2026-100008', NULL, 'upi', 60000, 'reversed',
 'Auto-reversed by NPCI on T+1',
 'kirana@paytm', NULL, NULL,
 '2026-05-18 10:02:00+05:30', NULL, '2026-05-19 10:05:00+05:30'),
('UPI-2026-100009', NULL, 'upi', 100000, 'success', NULL,
 'cab@phonepe', NULL, NULL,
 '2026-05-18 10:30:00+05:30', '2026-05-18 10:30:01+05:30', NULL),

-- IMPS demo batch.
('IMPS-2026-200003', NULL, 'imps', 5000000, 'failed_at_beneficiary',
 'Beneficiary account dormant',
 NULL, '5544332211009', 'HDFC0000456',
 '2026-05-18 11:05:00+05:30', NULL, NULL),
('IMPS-2026-200004', NULL, 'imps', 700000, 'pending',
 'Awaiting NPCI confirmation',
 NULL, '4433221100998', 'ICIC0000123',
 '2026-05-19 11:30:00+05:30', NULL, NULL),

-- NEFT demo batch.
('NEFT-2026-300002', NULL, 'neft', 12500000, 'success', NULL,
 NULL, '1010101010101', 'SBIN0000567',
 '2026-05-17 14:00:00+05:30', '2026-05-17 14:30:00+05:30', NULL),
('NEFT-2026-300003', NULL, 'neft', 3000000, 'failed_at_beneficiary',
 'Beneficiary account number invalid',
 NULL, '0000000000000', 'AXIS0000111',
 '2026-05-18 15:10:00+05:30', NULL, NULL),

-- ATM demo batch.
('ATM-2026-400002', NULL, 'atm_withdrawal', 1000000, 'failed_at_remitter',
 'ATM journal: stuck cash error 64',
 NULL, NULL, NULL,
 '2026-05-17 22:14:00+05:30', NULL, NULL),
('ATM-2026-400003', NULL, 'atm_withdrawal', 200000, 'success', NULL,
 NULL, NULL, NULL,
 '2026-05-18 06:40:00+05:30', '2026-05-18 06:40:00+05:30', NULL),
('ATM-2026-400004', NULL, 'atm_withdrawal', 300000, 'failed_at_remitter',
 'ATM journal: PIN mismatch but partial cash dispensed',
 NULL, NULL, NULL,
 '2026-05-18 12:18:00+05:30', NULL, NULL),

-- Card POS demo batch.
('POS-2026-500003', NULL, 'card_pos', 50000, 'failed_timeout',
 'POS terminal timeout at acquirer',
 NULL, NULL, NULL,
 '2026-05-18 13:22:00+05:30', NULL, NULL),
('POS-2026-500004', NULL, 'card_pos', 89000, 'success', NULL,
 NULL, NULL, NULL,
 '2026-05-18 19:10:00+05:30', '2026-05-18 19:10:01+05:30', NULL),
('POS-2026-500005', NULL, 'card_pos', 450000, 'failed_at_remitter',
 'Issuer declined: limit exceeded',
 NULL, NULL, NULL,
 '2026-05-18 20:05:00+05:30', NULL, NULL),

-- Card e-comm demo batch.
('ECOM-2026-500006', NULL, 'card_ecom', 250000, 'failed_at_remitter',
 'Issuer declined: insufficient balance',
 NULL, NULL, NULL,
 '2026-05-18 16:45:00+05:30', NULL, NULL),
('ECOM-2026-500007', NULL, 'card_ecom', 95000, 'success', NULL,
 NULL, NULL, NULL,
 '2026-05-18 17:30:00+05:30', '2026-05-18 17:30:02+05:30', NULL),
('ECOM-2026-500008', NULL, 'card_ecom', 350000, 'reversed',
 'Merchant cancelled order; refund initiated',
 NULL, NULL, NULL,
 '2026-05-15 11:00:00+05:30', NULL, '2026-05-17 11:00:00+05:30'),

-- Auto-debit / standing-instruction demo batch.
('SI-2026-600001', NULL, 'card_ecom', 99900, 'failed_at_remitter',
 'Mandate expired',
 NULL, NULL, NULL,
 '2026-05-18 06:00:00+05:30', NULL, NULL),
('SI-2026-600002', NULL, 'card_ecom', 250000, 'success', NULL,
 NULL, NULL, NULL,
 '2026-05-17 06:00:00+05:30', '2026-05-17 06:00:02+05:30', NULL),

-- Bill payment demo batch.
('BP-2026-700001', NULL, 'upi', 180000, 'failed_at_beneficiary',
 'Biller portal timeout',
 'biller@phonepe', NULL, NULL,
 '2026-05-18 18:00:00+05:30', NULL, NULL),
('BP-2026-700002', NULL, 'upi', 220000, 'success', NULL,
 'electricity@paytm', NULL, NULL,
 '2026-05-18 19:00:00+05:30', '2026-05-18 19:00:01+05:30', NULL)
) AS v(rrn, customer_id, txn_type, amount_paise, status, failure_reason,
       beneficiary_vpa, beneficiary_account, beneficiary_ifsc,
       initiated_at, settled_at, reversed_at)
ON CONFLICT (rrn) DO NOTHING;
