-- M8: LangGraph agent loop (Master Plan §5 + §8, Ops Spec §6 auto-send gate).
--
-- Each ticket may have multiple agent runs (initial run after triage,
-- plus manual re-runs from the dashboard). Latest succeeded run is the
-- one drafting (M9) consumes.
--
-- Three rows of state per run:
--   1. status lifecycle (pending -> running -> succeeded | failed | timeout)
--   2. trace JSONB: ordered list of {step, kind, tool_name, input, output, latency_ms, at}
--   3. findings JSONB: structured outputs the agent collected from tools

CREATE TABLE IF NOT EXISTS agent_runs (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id           UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    status              VARCHAR(20) NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending','running','succeeded','failed','timeout')),
    started_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at        TIMESTAMPTZ,
    tool_calls          INTEGER NOT NULL DEFAULT 0 CHECK (tool_calls >= 0),
    max_tool_calls      INTEGER NOT NULL DEFAULT 8 CHECK (max_tool_calls > 0),
    tokens_input        INTEGER NOT NULL DEFAULT 0 CHECK (tokens_input >= 0),
    tokens_output       INTEGER NOT NULL DEFAULT 0 CHECK (tokens_output >= 0),
    findings            JSONB NOT NULL DEFAULT '{}'::jsonb,
    trace               JSONB NOT NULL DEFAULT '[]'::jsonb,
    confidence          NUMERIC(5,4) CHECK (confidence IS NULL OR confidence BETWEEN 0 AND 1),
    rationale           TEXT,
    error               TEXT,
    model_name          VARCHAR(120),
    model_version       VARCHAR(60),
    prompt_version      VARCHAR(60),
    provider            VARCHAR(30),
    triggered_by        VARCHAR(40) NOT NULL DEFAULT 'kafka'
                        CHECK (triggered_by IN ('kafka','manual','api'))
);
COMMENT ON TABLE agent_runs IS
    'LangGraph agent execution log. One row per run; latest succeeded row '
    'is what drafting consumes. trace JSONB carries the step-by-step LLM + '
    'tool-call audit so the dashboard can render the reasoning path.';
CREATE INDEX IF NOT EXISTS idx_agent_runs_ticket_at
    ON agent_runs(ticket_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_runs_status
    ON agent_runs(status, started_at DESC)
    WHERE status IN ('pending','running');

-- ---------------------------------------------------------------------------
-- Mock transactions — backs the `check_transaction(rrn)` agent tool.
--
-- In production this is replaced by a Finacle / NPCI lookup. For the
-- hackathon demo we seed a handful of representative txns (UPI failed at
-- beneficiary, IMPS reversed, ATM dispense-fail, etc.) keyed by RRN /
-- reference number so the agent can deterministically resolve any
-- complaint that names one of them.
-- ---------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS mock_transactions (
    rrn                 VARCHAR(40) PRIMARY KEY,
    customer_id         UUID REFERENCES customers(id) ON DELETE SET NULL,
    txn_type            VARCHAR(20) NOT NULL
                        CHECK (txn_type IN ('upi','imps','neft','rtgs','card_pos','card_ecom','atm_withdrawal')),
    amount_paise        BIGINT NOT NULL CHECK (amount_paise > 0),
    currency            CHAR(3) NOT NULL DEFAULT 'INR',
    status              VARCHAR(30) NOT NULL
                        CHECK (status IN (
                            'success',
                            'failed_at_beneficiary',
                            'failed_at_remitter',
                            'failed_timeout',
                            'reversed',
                            'pending'
                        )),
    failure_reason      TEXT,
    beneficiary_vpa     VARCHAR(120),
    beneficiary_account VARCHAR(20),
    beneficiary_ifsc    VARCHAR(11),
    initiated_at        TIMESTAMPTZ NOT NULL,
    settled_at          TIMESTAMPTZ,
    reversed_at         TIMESTAMPTZ
);
COMMENT ON TABLE mock_transactions IS
    'Demo-only stand-in for Finacle / NPCI transaction lookup. The agent tool '
    'check_transaction(rrn) queries this; prod swaps it for a real RPC.';
CREATE INDEX IF NOT EXISTS idx_mock_transactions_customer
    ON mock_transactions(customer_id, initiated_at DESC)
    WHERE customer_id IS NOT NULL;
