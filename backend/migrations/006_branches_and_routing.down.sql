ALTER TABLE agent_queues
    DROP COLUMN IF EXISTS skill_tag,
    DROP COLUMN IF EXISTS shift_window,
    DROP COLUMN IF EXISTS branch_id,
    DROP COLUMN IF EXISTS scope;

ALTER TABLE customers
    DROP COLUMN IF EXISTS tier,
    DROP COLUMN IF EXISTS home_branch_id;

DROP TABLE IF EXISTS branches;
