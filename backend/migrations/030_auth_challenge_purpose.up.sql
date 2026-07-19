-- Status-check intent (ticketless): the OTP challenge must remember WHY it was
-- issued so the post-verify step knows whether to disclose a balance or the
-- customer's ticket status. Without this, handleAuthReply is hardwired to
-- answerBalance. 'balance' is the existing behaviour; 'status' is the new path.
ALTER TABLE auth_challenges
    ADD COLUMN IF NOT EXISTS purpose VARCHAR(40) NOT NULL DEFAULT 'balance'
        CHECK (purpose IN ('balance','status'));
