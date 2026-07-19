-- Supervisor/critic verdict on a drafted reply (grounded/safe/resolves/issues/verdict).
-- Populated by the AI drafter's critic layer; gates auto-send and surfaces in the UI.
ALTER TABLE draft_replies ADD COLUMN IF NOT EXISTS review JSONB;
