-- Slice 3a (design §4): authenticated balance-fetch.
-- auth_challenges = the multi-turn OTP/knowledge state, keyed to the conversation
-- (ticket). mock_accounts = demo backing store for balances (mirrors
-- mock_transactions — "prod swaps for the Finacle RPC"). tickets.verified_until
-- = VERIFIED expiry (reuses the existing assurance_tier).

CREATE TABLE IF NOT EXISTS auth_challenges (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id        UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    channel          VARCHAR(40) NOT NULL,
    otp_hash         TEXT NOT NULL,                         -- never store the plaintext code
    candidate_cifs   JSONB NOT NULL DEFAULT '[]'::jsonb,    -- CIFs behind the handle (≥1)
    stage            VARCHAR(20) NOT NULL DEFAULT 'otp'
                     CHECK (stage IN ('otp','knowledge','done')),
    attempts         INTEGER NOT NULL DEFAULT 0,
    status           VARCHAR(20) NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending','verified','failed','expired')),
    verified_cif     VARCHAR(32),
    verified_account VARCHAR(40),
    expires_at       TIMESTAMPTZ NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE auth_challenges IS
    'Slice 3 (design §5): per-conversation OTP/knowledge challenge state. otp_hash is a hash, never the code. One live (pending) row per ticket.';

-- At most one live challenge per conversation (Ops: no stacking).
CREATE UNIQUE INDEX IF NOT EXISTS uq_auth_challenge_live
    ON auth_challenges(ticket_id) WHERE status = 'pending';

CREATE TABLE IF NOT EXISTS mock_accounts (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cif             VARCHAR(32) NOT NULL,
    account_number  VARCHAR(40) UNIQUE NOT NULL,
    account_type    VARCHAR(20) NOT NULL DEFAULT 'savings'
                    CHECK (account_type IN ('savings','current','loan','deposit')),
    balance_paise   BIGINT NOT NULL DEFAULT 0,
    currency        CHAR(3) NOT NULL DEFAULT 'INR',
    status          VARCHAR(20) NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active','dormant','closed')),
    source          VARCHAR(40),                            -- 'admin_ui' | 'seed'
    opened_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE mock_accounts IS
    'Demo-only account/balance backing store (Slice 3). Populated via the admin "Demo customers" screen; prod swaps for the Finacle RPC. A CIF may have several rows (multi-account).';
CREATE INDEX IF NOT EXISTS idx_mock_accounts_cif ON mock_accounts(cif);

ALTER TABLE tickets
    ADD COLUMN IF NOT EXISTS verified_until TIMESTAMPTZ;    -- VERIFIED expiry (assurance_tier already exists)
