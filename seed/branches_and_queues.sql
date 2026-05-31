-- M4 seed: 5 metro branches + central queues + per-branch service/wealth queues.
-- Idempotent via ON CONFLICT.
--
-- Ops Spec section 7 routing matrix:
--   Class A -> q_central_contact_centre        (skill-matched)
--   Class B -> q_branch_<city>_service         (from customers.home_branch_id)
--   Class C -> q_central_fraud / q_central_kyc (specialist)
--   tier=WEALTH/VIP override -> q_branch_<city>_wealth

-- ---------------- branches ----------------

INSERT INTO branches (code, name, type, city, state, region) VALUES
    ('BR-MUM-01', 'Mumbai - Camp',          'branch', 'Mumbai',    'Maharashtra',   'west'),
    ('BR-DEL-01', 'Delhi - Connaught Place','branch', 'New Delhi', 'Delhi',         'north'),
    ('BR-BLR-01', 'Bangalore - MG Road',    'branch', 'Bangalore', 'Karnataka',     'south'),
    ('BR-CHN-01', 'Chennai - T Nagar',      'branch', 'Chennai',   'Tamil Nadu',    'south'),
    ('BR-KOL-01', 'Kolkata - Park Street',  'branch', 'Kolkata',   'West Bengal',   'east')
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    city = EXCLUDED.city,
    state = EXCLUDED.state,
    region = EXCLUDED.region;

-- ---------------- central queues ----------------

INSERT INTO agent_queues (name, description, scope, branch_id, skill_tag, skill_required) VALUES
    ('q_central_contact_centre', 'Class A: balance, statement, IFSC, general queries',
     'central', NULL, NULL,   1),
    ('q_central_fraud',          'Class C: fraud / unauthorised txn / suspicious activity',
     'central', NULL, 'fraud', 4),
    ('q_central_kyc',            'Class C: KYC, deceased account, court / regulator orders',
     'central', NULL, 'kyc',   3)
ON CONFLICT (name) DO UPDATE SET
    description    = EXCLUDED.description,
    scope          = EXCLUDED.scope,
    skill_tag      = EXCLUDED.skill_tag,
    skill_required = EXCLUDED.skill_required;

-- ---------------- per-branch queues (service + wealth) ----------------

-- Use the city slug from the branch code (BR-MUM-01 -> mum) so queue names
-- stay whitespace-free and stable across renames.
INSERT INTO agent_queues (name, description, scope, branch_id, skill_tag, skill_required)
SELECT
    'q_branch_' || lower(split_part(b.code, '-', 2)) || '_service' AS name,
    'Class B home-branch queue for ' || b.name AS description,
    'branch'::varchar AS scope,
    b.id AS branch_id,
    NULL::varchar AS skill_tag,
    2 AS skill_required
FROM branches b
WHERE b.type = 'branch'
ON CONFLICT (name) DO UPDATE SET
    description = EXCLUDED.description,
    branch_id   = EXCLUDED.branch_id;

INSERT INTO agent_queues (name, description, scope, branch_id, skill_tag, skill_required)
SELECT
    'q_branch_' || lower(split_part(b.code, '-', 2)) || '_wealth' AS name,
    'Wealth / VIP override queue at ' || b.name AS description,
    'branch'::varchar AS scope,
    b.id AS branch_id,
    'wealth'::varchar AS skill_tag,
    3 AS skill_required
FROM branches b
WHERE b.type = 'branch'
ON CONFLICT (name) DO UPDATE SET
    description = EXCLUDED.description,
    branch_id   = EXCLUDED.branch_id;
