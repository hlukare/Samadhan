-- Realistic branch staffing: agents, supervisors, queue memberships, presence.
--
-- Turns the routing matrix (seed/branches_and_queues.sql) into a staffed org so
-- ticket-svc's auto-assignment (autoAssign, least-loaded available agent) has
-- real people to push work to. Without this, every queue is empty and tickets
-- sit unassigned waiting for claim-next.
--
-- Model (matches the chosen "auto-push to least-loaded" assignment policy):
--   • 2 agents per metro branch (10) — staff their branch service + wealth
--     (senior only) queues, and share the central contact-centre (Class A) pool.
--   • 3 central specialists — 2 fraud, 1 KYC — staff the Class C queues.
--   • 2 supervisors — oversee + reassign (NOT in the auto-assign pool, so they
--     are never auto-handed a ticket; they pull/redistribute deliberately).
--
-- Eligibility for auto-assign = role 'agent' ∩ active queue_membership for the
-- ticket's queue ∩ presence 'available' ∩ skill_level ≥ queue.skill_required ∩
-- workload < capacity. Presence below keeps ≥1 available agent per queue so a
-- fresh complaint always lands on someone; the rest is load-balanced.
--
-- Idempotent (ON CONFLICT). Two agents (asha, divya) also have Dex logins
-- (ops/dex/config.yaml) so you can sign in as a branch agent and see "my"
-- auto-assigned tickets; the rest are assignment targets only (no login needed).

-- ---------------- users: branch agents, specialists, supervisors ----------------

INSERT INTO users (id, external_id, username, display_name, email, status) VALUES
    -- Mumbai (BR-MUM-01)
    ('aaaa1111-0000-0000-0000-000000000001','aaaa1111-0000-0000-0000-000000000001','asha',    'Asha Menon (Mumbai)',        'asha@samadhan.local',    'active'),
    ('aaaa1111-0000-0000-0000-000000000002','aaaa1111-0000-0000-0000-000000000002','rohan',   'Rohan Shetty (Mumbai)',      'rohan@samadhan.local',   'active'),
    -- Delhi (BR-DEL-01)
    ('aaaa2222-0000-0000-0000-000000000001','aaaa2222-0000-0000-0000-000000000001','kabir',   'Kabir Singh (Delhi)',        'kabir@samadhan.local',   'active'),
    ('aaaa2222-0000-0000-0000-000000000002','aaaa2222-0000-0000-0000-000000000002','naina',   'Naina Gupta (Delhi)',        'naina@samadhan.local',   'active'),
    -- Bangalore (BR-BLR-01)
    ('aaaa3333-0000-0000-0000-000000000001','aaaa3333-0000-0000-0000-000000000001','divya',   'Divya Rao (Bangalore)',      'divya@samadhan.local',   'active'),
    ('aaaa3333-0000-0000-0000-000000000002','aaaa3333-0000-0000-0000-000000000002','arjun',   'Arjun Bhat (Bangalore)',     'arjun@samadhan.local',   'active'),
    -- Chennai (BR-CHN-01)
    ('aaaa4444-0000-0000-0000-000000000001','aaaa4444-0000-0000-0000-000000000001','lakshmi', 'Lakshmi Iyer (Chennai)',     'lakshmi@samadhan.local', 'active'),
    ('aaaa4444-0000-0000-0000-000000000002','aaaa4444-0000-0000-0000-000000000002','karthik', 'Karthik Subramanian (Chennai)','karthik@samadhan.local','active'),
    -- Kolkata (BR-KOL-01)
    ('aaaa5555-0000-0000-0000-000000000001','aaaa5555-0000-0000-0000-000000000001','sourav',  'Sourav Ghosh (Kolkata)',     'sourav@samadhan.local',  'active'),
    ('aaaa5555-0000-0000-0000-000000000002','aaaa5555-0000-0000-0000-000000000002','ananya',  'Ananya Bose (Kolkata)',      'ananya@samadhan.local',  'active'),
    -- Central specialists
    ('bbbb1111-0000-0000-0000-000000000001','bbbb1111-0000-0000-0000-000000000001','vikram',  'Vikram Sethi (Fraud)',       'vikram@samadhan.local',  'active'),
    ('bbbb1111-0000-0000-0000-000000000002','bbbb1111-0000-0000-0000-000000000002','meera',   'Meera Joshi (Fraud)',        'meera@samadhan.local',   'active'),
    ('bbbb2222-0000-0000-0000-000000000001','bbbb2222-0000-0000-0000-000000000001','sunil',   'Sunil Verma (KYC)',          'sunil@samadhan.local',   'active'),
    -- Supervisors (reassign/oversee; not auto-assigned)
    ('cccc1111-0000-0000-0000-000000000001','cccc1111-0000-0000-0000-000000000001','deepak',  'Deepak Nair (West Supervisor)','deepak@samadhan.local','active'),
    ('cccc1111-0000-0000-0000-000000000002','cccc1111-0000-0000-0000-000000000002','ritu',    'Ritu Malhotra (Central Supervisor)','ritu@samadhan.local','active')
ON CONFLICT (external_id) DO NOTHING;

-- Roles
INSERT INTO user_roles (user_id, role_id)
SELECT u.id, r.id
  FROM users u
  JOIN roles r ON r.name = (CASE WHEN u.username IN ('deepak','ritu') THEN 'supervisor' ELSE 'agent' END)
 WHERE u.username IN (
    'asha','rohan','kabir','naina','divya','arjun','lakshmi','karthik','sourav','ananya',
    'vikram','meera','sunil','deepak','ritu')
ON CONFLICT (user_id, role_id) DO NOTHING;

-- ---------------- queue memberships (who staffs which queue, at what skill) ----------------

INSERT INTO queue_memberships (user_id, queue_id, skill_level, active)
SELECT u.id, q.id, m.skill, TRUE
  FROM (VALUES
    -- Mumbai
    ('asha','q_branch_mum_service',3),   ('asha','q_branch_mum_wealth',3),   ('asha','q_central_contact_centre',2),
    ('rohan','q_branch_mum_service',3),  ('rohan','q_central_contact_centre',2),
    -- Delhi
    ('kabir','q_branch_del_service',3),  ('kabir','q_branch_del_wealth',3),  ('kabir','q_central_contact_centre',2),
    ('naina','q_branch_del_service',3),  ('naina','q_central_contact_centre',2),
    -- Bangalore
    ('divya','q_branch_blr_service',3),  ('divya','q_branch_blr_wealth',3),  ('divya','q_central_contact_centre',2),
    ('arjun','q_branch_blr_service',3),  ('arjun','q_central_contact_centre',2),
    -- Chennai
    ('lakshmi','q_branch_chn_service',3),('lakshmi','q_branch_chn_wealth',3),('lakshmi','q_central_contact_centre',2),
    ('karthik','q_branch_chn_service',3),('karthik','q_central_contact_centre',2),
    -- Kolkata
    ('sourav','q_branch_kol_service',3), ('sourav','q_branch_kol_wealth',3), ('sourav','q_central_contact_centre',2),
    ('ananya','q_branch_kol_service',3), ('ananya','q_central_contact_centre',2),
    -- Specialists
    ('vikram','q_central_fraud',4),      ('vikram','q_central_kyc',3),
    ('meera','q_central_fraud',4),       ('meera','q_central_kyc',3),
    ('sunil','q_central_kyc',3),         ('sunil','q_central_contact_centre',2)
  ) AS m(uname, qname, skill)
  JOIN users u        ON u.username = m.uname
  JOIN agent_queues q ON q.name = m.qname
ON CONFLICT (user_id, queue_id) DO UPDATE
  SET skill_level = EXCLUDED.skill_level, active = TRUE;

-- ---------------- presence (most available; one busy + one away for realism) ----------------
-- Each branch keeps its senior available, so every queue can take a new ticket.

INSERT INTO agent_presence (user_id, status, capacity)
SELECT u.id, s.status, s.capacity
  FROM (VALUES
    ('asha','available',6),  ('rohan','busy',5),
    ('kabir','available',6), ('naina','away',5),
    ('divya','available',6), ('arjun','available',6),
    ('lakshmi','available',6),('karthik','available',6),
    ('sourav','available',6),('ananya','available',6),
    ('vikram','available',5),('meera','available',5),('sunil','available',5)
  ) AS s(uname, status, capacity)
  JOIN users u ON u.username = s.uname
ON CONFLICT (user_id) DO UPDATE
  SET status = EXCLUDED.status, capacity = EXCLUDED.capacity, updated_at = NOW();
