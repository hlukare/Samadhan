-- seed/demo_real_channels.sql
-- A named demo customer wired to YOUR REAL channel handles, so a live Telegram
-- or email round-trip resolves to a known person (not an anonymous stub),
-- carries a home branch/city (shows on the geo dashboards), and survives
-- `make reset`.
--
-- ┌─ HOW TO USE ────────────────────────────────────────────────────────────┐
-- │ 1. Replace the values marked  <<< REPLACE  below with your own.          │
-- │    • phone: digits only, WITH country code, exactly as Telegram sends it │
-- │      on contact-share. For India that is 91 + 10 digits → 919876543210.  │
-- │      No '+', no spaces. (This is also the number you'd use for WhatsApp.) │
-- │    • email: the address you will send the demo complaint FROM.           │
-- │ 2. Re-run `make seed` (idempotent) or it's picked up on `make reset`.    │
-- │ 3. Telegram demo: /start the bot → tap "Share my number" → your number   │
-- │    matches this row → you resolve to "Tanmay Tambat (Demo)".             │
-- └──────────────────────────────────────────────────────────────────────────┘
--
-- NOTE: local working copy has real demo values; the committed version keeps
-- placeholders so your phone/email stay out of git history.
-- Idempotent: ON CONFLICT keeps re-runs and `make reset` safe.

WITH br AS (
    SELECT id, city, state FROM branches WHERE code = 'BR-MUM-01'
),
cust AS (
    INSERT INTO customers (cif, name, tier, is_stub, home_branch_id, home_city, home_state)
    SELECT 'CIF-DEMO-0001', 'Tanmay Tambat (Demo)', 'STANDARD', false, br.id, br.city, br.state
      FROM br
    ON CONFLICT (cif) DO UPDATE SET name = EXCLUDED.name  -- keeps the id stable across re-runs
    RETURNING id
)
INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
SELECT cust.id, v.type,
       pgp_sym_encrypt(v.value, current_setting('app.enc_key')),
       hmac(v.value, current_setting('app.enc_key'), 'sha256'),
       'demo_real_channels', NOW()
  FROM cust, (VALUES
        ('phone', '918669530755'),               -- Telegram shares +country code → 91 + 10 digits
        ('phone', '8669530755'),                 -- bare 10-digit, in case it's shared without country code
        ('email', 'tanmaytambat01@gmail.com')    -- the address you'll send the demo complaint FROM
      ) AS v(type, value)
-- Slice 3b: per-customer conflict (a handle may front several CIFs). On a fresh
-- reset no stub competes; at runtime a leftover stub keeps its row but loses
-- resolution priority to this named customer (identity-svc prefers non-stub).
ON CONFLICT (customer_id, type, value_bidx) DO UPDATE
    SET source      = EXCLUDED.source,
        verified_at = NOW();
