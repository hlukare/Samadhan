-- M11 seed: 5 000 demo customers distributed across the 5 metro branches.
--
-- Idempotent: customers are keyed by `cif` (UNIQUE) — re-running this
-- script inserts only the customers that don't already exist. The
-- identities (type, value) UNIQUE keeps the phone / email / vpa rows
-- deduplicated the same way.
--
-- Distribution:
--   tier:           STANDARD 95% · WEALTH 4% · VIP 1%
--   home_branch:    round-robin over the 5 metro branches
--   phone:          9100 0000 001 .. 9100 0005 000  (deterministic from i)
--   email:          ~70% of customers
--   vpa:            ~40% of customers
--
-- Phones are deliberately deterministic so smoke tests can hit a known
-- pre-seeded number and exercise the cluster-detector against a known
-- home_city.

WITH name_pool(idx, first_name, last_name) AS (
    VALUES
        (0,  'Aarav',  'Sharma'), (1,  'Vivaan', 'Verma'),
        (2,  'Aditya', 'Iyer'),   (3,  'Vihaan', 'Patel'),
        (4,  'Arjun',  'Rao'),    (5,  'Sai',    'Nair'),
        (6,  'Reyansh','Mehta'),  (7,  'Ayaan',  'Reddy'),
        (8,  'Krishna','Joshi'),  (9,  'Ishaan', 'Banerjee'),
        (10, 'Aanya',  'Sharma'), (11, 'Ananya', 'Verma'),
        (12, 'Diya',   'Iyer'),   (13, 'Aadhya', 'Patel'),
        (14, 'Aarohi', 'Rao'),    (15, 'Riya',   'Nair'),
        (16, 'Saanvi', 'Mehta'),  (17, 'Anika',  'Reddy'),
        (18, 'Pari',   'Joshi'),  (19, 'Myra',   'Banerjee'),
        (20, 'Rohit',  'Kapoor'), (21, 'Neha',   'Sinha'),
        (22, 'Karan',  'Bose'),   (23, 'Pooja',  'Kulkarni')
),
branch_ring AS (
    SELECT id, code, city, state,
           row_number() OVER (ORDER BY code) - 1 AS pos,
           count(*) OVER ()                       AS total
      FROM branches WHERE type = 'branch'
),
gen AS (
    SELECT i FROM generate_series(1, 5000) AS s(i)
),
rows AS (
    SELECT
        'CIF' || lpad(g.i::text, 9, '0')                       AS cif,
        np.first_name || ' ' || np.last_name                   AS name,
        br.id                                                  AS home_branch_id,
        br.city                                                AS home_city,
        br.state                                               AS home_state,
        CASE
            WHEN g.i % 100 = 0 THEN 'VIP'
            WHEN g.i % 25  = 0 THEN 'WEALTH'
            ELSE 'STANDARD'
        END                                                    AS tier,
        '9100' || lpad(g.i::text, 7, '0')                      AS phone,
        CASE WHEN g.i % 10 < 7
             THEN lower(np.first_name) || '.' || lower(np.last_name)
                  || g.i::text || '@example.in'
             ELSE NULL
        END                                                    AS email,
        CASE WHEN g.i % 10 < 4
             THEN lower(np.first_name) || g.i::text || '@ubin'
             ELSE NULL
        END                                                    AS vpa
      FROM gen g
      JOIN branch_ring br ON br.pos = ((g.i - 1) % br.total)
      JOIN name_pool   np ON np.idx = ((g.i - 1) % 24)
),
ins_customers AS (
    INSERT INTO customers (
        cif, name, tier, home_branch_id, home_city, home_state,
        preferred_language, created_via
    )
    SELECT cif, name, tier, home_branch_id, home_city, home_state,
           'en-IN', 'demo_seed'
      FROM rows
    ON CONFLICT (cif) DO NOTHING
    RETURNING id, cif
),
paired AS (
    SELECT ic.id AS customer_id, r.phone, r.email, r.vpa
      FROM ins_customers ic
      JOIN rows r ON r.cif = ic.cif
),
ins_phone AS (
    INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
    SELECT customer_id, 'phone',
           pgp_sym_encrypt(phone, current_setting('app.enc_key')),
           hmac(phone, current_setting('app.enc_key'), 'sha256'),
           'demo_seed', NOW()
      FROM paired
    ON CONFLICT (customer_id, type, value_bidx) DO NOTHING
    RETURNING 1
),
ins_email AS (
    INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
    SELECT customer_id, 'email',
           pgp_sym_encrypt(email, current_setting('app.enc_key')),
           hmac(email, current_setting('app.enc_key'), 'sha256'),
           'demo_seed', NOW()
      FROM paired WHERE email IS NOT NULL
    ON CONFLICT (customer_id, type, value_bidx) DO NOTHING
    RETURNING 1
),
ins_vpa AS (
    INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
    SELECT customer_id, 'vpa',
           pgp_sym_encrypt(vpa, current_setting('app.enc_key')),
           hmac(vpa, current_setting('app.enc_key'), 'sha256'),
           'demo_seed', NOW()
      FROM paired WHERE vpa IS NOT NULL
    ON CONFLICT (customer_id, type, value_bidx) DO NOTHING
    RETURNING 1
)
SELECT
    (SELECT count(*) FROM ins_customers) AS customers_added,
    (SELECT count(*) FROM ins_phone)     AS phones_added,
    (SELECT count(*) FROM ins_email)     AS emails_added,
    (SELECT count(*) FROM ins_vpa)       AS vpas_added;
