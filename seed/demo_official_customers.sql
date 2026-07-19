-- seed/demo_official_customers.sql
-- Editable demo customers for a live bank-official walkthrough. Tagged
-- created_via='admin_ui' so they appear in the frontend "Demo customers" screen
-- (edit phone/email/accounts there before the demo) and are picked up by
-- `make export-customers`. Values here are PLACEHOLDERS — no real PII — so this
-- file is safe to commit; overwrite phone/email from the UI for a live channel.
--
-- Coverage:
--   off-01 STANDARD (Mumbai)  — 1 account
--   off-02 WEALTH   (Delhi)   — 1 account (high balance, wealth queue)
--   off-03 VIP      (Bangalore) — 1 account
--   off-04 STANDARD (Chennai) — 2 accounts → showcases the "reply last 4" pick
--   off-05 + off-06 SHARE ONE PHONE (Kolkata/Mumbai) → multi-CIF (Slice 3b):
--          OTP verifies the number, last-4 binds to the right person's account.
-- Idempotent (ON CONFLICT). Requires migration 024 (per-customer identity
-- uniqueness) so off-05/06 can share a phone.

INSERT INTO customers (cif, name, tier, is_stub, home_branch_id, home_city, home_state, created_via)
SELECT v.cif, v.name, v.tier, false, b.id, b.city, b.state, 'admin_ui'
  FROM (VALUES
    ('CIF-DEMO-OFF-01', 'Aarav Sharma (Demo)',   'STANDARD', 'BR-MUM-01'),
    ('CIF-DEMO-OFF-02', 'Priya Nair (Demo)',     'WEALTH',   'BR-DEL-01'),
    ('CIF-DEMO-OFF-03', 'Vikram Rao (Demo)',     'VIP',      'BR-BLR-01'),
    ('CIF-DEMO-OFF-04', 'Sneha Iyer (Demo)',     'STANDARD', 'BR-CHN-01'),
    ('CIF-DEMO-OFF-05', 'Rahul Das (Demo)',      'STANDARD', 'BR-KOL-01'),
    ('CIF-DEMO-OFF-06', 'Anita Das (Demo)',      'STANDARD', 'BR-MUM-01')
  ) AS v(cif, name, tier, branch_code)
  JOIN branches b ON b.code = v.branch_code
ON CONFLICT (cif) DO UPDATE
    SET name = EXCLUDED.name, tier = EXCLUDED.tier,
        home_branch_id = EXCLUDED.home_branch_id,
        home_city = EXCLUDED.home_city, home_state = EXCLUDED.home_state;

-- Identities (temp placeholders). off-05 and off-06 deliberately SHARE the same
-- phone (multi-CIF). Edit to real values from the UI for a live demo.
INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
SELECT c.id, v.type,
       pgp_sym_encrypt(v.value, current_setting('app.enc_key')),
       hmac(v.value, current_setting('app.enc_key'), 'sha256'),
       'admin_ui', NOW()
  FROM (VALUES
    ('CIF-DEMO-OFF-01', 'phone', '9000000001'),
    ('CIF-DEMO-OFF-01', 'email', 'demo-user1@example.invalid'),
    ('CIF-DEMO-OFF-02', 'phone', '9000000002'),
    ('CIF-DEMO-OFF-02', 'email', 'demo-user2@example.invalid'),
    ('CIF-DEMO-OFF-03', 'phone', '9000000003'),
    ('CIF-DEMO-OFF-03', 'email', 'demo-user3@example.invalid'),
    ('CIF-DEMO-OFF-04', 'phone', '9000000004'),
    ('CIF-DEMO-OFF-04', 'email', 'demo-user4@example.invalid'),
    ('CIF-DEMO-OFF-05', 'phone', '9000000056'),   -- SHARED with off-06
    ('CIF-DEMO-OFF-05', 'email', 'demo-user5@example.invalid'),
    ('CIF-DEMO-OFF-06', 'phone', '9000000056'),   -- SHARED with off-05 (multi-CIF)
    ('CIF-DEMO-OFF-06', 'email', 'demo-user6@example.invalid')
  ) AS v(cif, type, value)
  JOIN customers c ON c.cif = v.cif
ON CONFLICT (customer_id, type, value_bidx) DO UPDATE
    SET source = EXCLUDED.source, verified_at = NOW();

-- Accounts + balances (mock_accounts). Distinct last-4 where disambiguation
-- matters: off-04's two accounts, and the off-05/06 shared-phone pair.
INSERT INTO mock_accounts (cif, account_number, account_type, balance_paise, source)
VALUES
    ('CIF-DEMO-OFF-01', '505000011001', 'savings',     5231075,    'admin_ui'),  -- ₹52,310.75
    ('CIF-DEMO-OFF-02', '505000022001', 'savings',     128765050,  'admin_ui'),  -- ₹12,87,650.50
    ('CIF-DEMO-OFF-03', '505000033001', 'current',     450000000,  'admin_ui'),  -- ₹45,00,000.00
    ('CIF-DEMO-OFF-04', '505000044001', 'savings',     1875025,    'admin_ui'),  -- ₹18,750.25  (last-4 4001)
    ('CIF-DEMO-OFF-04', '505000044002', 'deposit',     50000000,   'admin_ui'),  -- ₹5,00,000.00 (last-4 4002)
    ('CIF-DEMO-OFF-05', '505000055551', 'savings',     999900,     'admin_ui'),  -- ₹9,999.00   (last-4 5551)
    ('CIF-DEMO-OFF-06', '505000066662', 'savings',     2500000,    'admin_ui')   -- ₹25,000.00  (last-4 6662)
ON CONFLICT (account_number) DO UPDATE
    SET cif = EXCLUDED.cif, account_type = EXCLUDED.account_type,
        balance_paise = EXCLUDED.balance_paise, source = EXCLUDED.source;
