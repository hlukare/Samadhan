-- M4: branches table + customer tier/branch + queue scope.
-- See docs/SAMADHAN-Operations-Spec.md section 7 (Routing matrix) and
-- Appendix A.5 M4.
--
-- Class A -> Central contact-centre queue (skill-matched)
-- Class B -> Home-branch queue (from customers.home_branch_id)
-- Class C -> Central specialist queue (Fraud / KYC / Legal)
-- VIP / Wealth override -> Wealth queue (skill_tag=wealth)

CREATE TABLE IF NOT EXISTS branches (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code        VARCHAR(20) UNIQUE NOT NULL,    -- e.g. BR-MUM-01
    name        VARCHAR(120) NOT NULL,
    type        VARCHAR(20) NOT NULL DEFAULT 'branch'
                CHECK (type IN ('branch','regional','zonal','ho')),
    city        VARCHAR(60) NOT NULL,
    state       VARCHAR(60) NOT NULL,
    region      VARCHAR(20),                    -- north/south/east/west/central
    parent_id   UUID REFERENCES branches(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE branches IS
    'UBI organisational tree. branch -> regional -> zonal -> HO via parent_id. '
    'Drives Ops Spec section 7 geo routing + section 8 escalation ladder.';
CREATE INDEX IF NOT EXISTS idx_branches_type   ON branches(type);
CREATE INDEX IF NOT EXISTS idx_branches_parent ON branches(parent_id) WHERE parent_id IS NOT NULL;

ALTER TABLE customers
    ADD COLUMN IF NOT EXISTS home_branch_id UUID REFERENCES branches(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS tier           VARCHAR(20) NOT NULL DEFAULT 'STANDARD'
        CHECK (tier IN ('STANDARD','WEALTH','VIP'));

CREATE INDEX IF NOT EXISTS idx_customers_home_branch ON customers(home_branch_id) WHERE home_branch_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_customers_tier        ON customers(tier);

ALTER TABLE agent_queues
    ADD COLUMN IF NOT EXISTS scope        VARCHAR(20) NOT NULL DEFAULT 'central'
        CHECK (scope IN ('central','branch','regional','zonal','ho')),
    ADD COLUMN IF NOT EXISTS branch_id    UUID REFERENCES branches(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS shift_window JSONB,
    ADD COLUMN IF NOT EXISTS skill_tag    VARCHAR(40);

CREATE INDEX IF NOT EXISTS idx_agent_queues_scope     ON agent_queues(scope);
CREATE INDEX IF NOT EXISTS idx_agent_queues_branch    ON agent_queues(branch_id) WHERE branch_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_agent_queues_skill     ON agent_queues(skill_tag) WHERE skill_tag IS NOT NULL;
