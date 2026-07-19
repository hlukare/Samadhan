-- Conversation layer (re-runnable). A conversation is the per-channel chat
-- session; tickets are grievances raised within one. Chit-chat / requests are
-- ticketless touches on a conversation, so channel_touches.ticket_id becomes
-- nullable and every touch gains a conversation_id.
CREATE TABLE IF NOT EXISTS conversations (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id         UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    channel             VARCHAR(40) NOT NULL,
    external_thread_id  VARCHAR(255),
    status              VARCHAR(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active','idle')),
    assurance_tier      VARCHAR(20) NOT NULL DEFAULT 'STUB' CHECK (assurance_tier IN ('ANONYMOUS','STUB','VERIFIED')),
    verified_until      TIMESTAMPTZ,
    opened_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_activity_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_conversations_lookup ON conversations(customer_id, channel, external_thread_id, last_activity_at DESC);
DROP TRIGGER IF EXISTS trg_conversations_updated_at ON conversations;
CREATE TRIGGER trg_conversations_updated_at BEFORE UPDATE ON conversations
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE channel_touches ADD COLUMN IF NOT EXISTS conversation_id UUID REFERENCES conversations(id) ON DELETE CASCADE;
ALTER TABLE tickets          ADD COLUMN IF NOT EXISTS conversation_id UUID REFERENCES conversations(id) ON DELETE SET NULL;
ALTER TABLE auth_challenges  ADD COLUMN IF NOT EXISTS conversation_id UUID REFERENCES conversations(id) ON DELETE CASCADE;

-- kind CHECK +chitchat
ALTER TABLE tickets DROP CONSTRAINT IF EXISTS tickets_kind_check;
ALTER TABLE tickets ADD  CONSTRAINT tickets_kind_check CHECK (kind IN ('complaint','request','chitchat'));

-- Backfill: one conversation per (customer, channel, thread) seen in touches.
INSERT INTO conversations (customer_id, channel, external_thread_id, status, assurance_tier, opened_at, last_activity_at)
SELECT t.customer_id, ct.channel, ct.external_thread_id, 'idle', 'STUB', MIN(ct.received_at), MAX(ct.received_at)
FROM channel_touches ct JOIN tickets t ON t.id = ct.ticket_id
WHERE ct.conversation_id IS NULL
GROUP BY t.customer_id, ct.channel, ct.external_thread_id;

UPDATE channel_touches ct SET conversation_id = c.id
FROM conversations c, tickets t
WHERE ct.conversation_id IS NULL AND ct.ticket_id = t.id
  AND c.customer_id = t.customer_id AND c.channel = ct.channel
  AND c.external_thread_id IS NOT DISTINCT FROM ct.external_thread_id;

UPDATE tickets t SET conversation_id = sub.conversation_id
FROM (SELECT DISTINCT ON (ticket_id) ticket_id, conversation_id
        FROM channel_touches WHERE ticket_id IS NOT NULL
       ORDER BY ticket_id, received_at ASC) sub
WHERE t.conversation_id IS NULL AND t.id = sub.ticket_id;

-- Enforce: every touch belongs to a conversation; ticket_id may now be null.
ALTER TABLE channel_touches ALTER COLUMN conversation_id SET NOT NULL;
ALTER TABLE channel_touches ALTER COLUMN ticket_id DROP NOT NULL;
ALTER TABLE auth_challenges ALTER COLUMN ticket_id DROP NOT NULL;

-- Re-key live-challenge uniqueness onto the conversation.
DROP INDEX IF EXISTS uq_auth_challenge_live;
CREATE UNIQUE INDEX uq_auth_challenge_live ON auth_challenges(conversation_id) WHERE status = 'pending';
