-- 021: real Telegram ingestion. Add 'telegram' to the channel + identity-type
-- enums. Drop + recreate the CHECKs because Postgres can't extend an enum-style
-- check in place (same approach as 005). Inline CHECKs from 001 are anonymous,
-- so Postgres named them <table>_<column>_check.

ALTER TABLE channel_touches DROP CONSTRAINT IF EXISTS channel_touches_channel_check;
ALTER TABLE channel_touches ADD CONSTRAINT channel_touches_channel_check
    CHECK (channel IN ('whatsapp','email','ivr','rbi_cms','twitter','branch','letter','internet_banking','mobile_app','atm','sms','twitter_dm','ivr_callback','telegram'));

-- Telegram chat_id is stored as an identity (type='telegram', value=chat_id) so
-- the dispatcher resolves the reply destination exactly like phone/email.
ALTER TABLE identities DROP CONSTRAINT IF EXISTS identities_type_check;
ALTER TABLE identities ADD CONSTRAINT identities_type_check
    CHECK (type IN ('phone','email','vpa','account_number','twitter_handle','branch_walk_in_id','telegram'));
