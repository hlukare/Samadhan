-- Trends & Root-Cause analytics: cache table for the Gen-AI root-cause
-- narratives. The /trends page clusters complaints deterministically in SQL at
-- read time (always renders); the LLM-authored one-paragraph narrative per
-- cluster is precomputed (during `make demo-stage` / `make demo-trends`, or via
-- POST /v1/analytics/root-cause/refresh) and cached here, keyed by a stable
-- signature hash of the cluster's signal. A cache miss falls back to the
-- deterministic SQL label, so the page never blocks on a slow LLM.
CREATE TABLE IF NOT EXISTS root_cause_narratives (
    signature      CHAR(64) PRIMARY KEY,          -- sha256(signal_type|key) — stable across runs
    signal_type    VARCHAR(40) NOT NULL,          -- geo_category | shared_beneficiary | incident
    cluster_label  TEXT NOT NULL,                 -- human label at generation time (for audit)
    narrative      TEXT NOT NULL,                 -- LLM root-cause paragraph
    model_name     VARCHAR(80),
    model_version  VARCHAR(80),
    generated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE root_cause_narratives IS
    'Precomputed Gen-AI root-cause narratives for the /trends page, keyed by a stable cluster signature. Cache miss → deterministic SQL label is shown instead. Refreshed via POST /v1/analytics/root-cause/refresh.';
