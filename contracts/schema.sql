-- =============================================================================
-- SAMADHAN — Postgres schema (v1.0)
-- =============================================================================
-- This file is the single source of truth for the OLTP database.
-- Apply via golang-migrate. Migrations live in backend-go/migrations/.
-- This file is the SHAPE; the migrations are the HISTORY.
--
-- Conventions:
--   * Postgres 16+
--   * All IDs: UUID v4 (note: UUID v7 — time-sortable — is a non-breaking future
--     optimisation; column type stays UUID).
--   * All timestamps: TIMESTAMPTZ (UTC).
--   * All JSON: JSONB (indexable). Never JSON.
--   * Enums: VARCHAR with CHECK constraint (forward-compatible without ALTER TYPE).
--   * Soft delete: deleted_at TIMESTAMPTZ where retention required.
--   * Money: integer paise (1/100 INR), never floats. Currency in separate column.
--   * snake_case throughout. Plural table names.
--   * Every table: created_at NOT NULL DEFAULT NOW().
--     updated_at where mutation expected, maintained by trigger.
--   * Foreign keys: ON DELETE behaviour explicit; never default.
--
-- Cross-references:
--   * Master plan §10 — table inventory + key schema decisions
--   * contracts/kafka/*.schema.json — event payloads must align with these columns
--   * contracts/openapi/ai-service.v1.yaml — REST schemas align too
-- =============================================================================

-- -----------------------------------------------------------------------------
-- Extensions
-- -----------------------------------------------------------------------------
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";       -- gen_random_uuid alternative
CREATE EXTENSION IF NOT EXISTS pgcrypto;          -- digest(), future field encryption
CREATE EXTENSION IF NOT EXISTS pg_trgm;           -- trigram search for fuzzy identity match
CREATE EXTENSION IF NOT EXISTS btree_gin;         -- composite indexes on JSONB

-- -----------------------------------------------------------------------------
-- Trigger function: maintain updated_at
-- -----------------------------------------------------------------------------
CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- =============================================================================
-- B. IDENTITY & ACCESS (4 tables) — created first; tickets reference users
-- =============================================================================

CREATE TABLE users (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    external_id     VARCHAR(255) UNIQUE NOT NULL,    -- Dex / AD subject claim
    username        VARCHAR(120) UNIQUE NOT NULL,
    display_name    VARCHAR(255) NOT NULL,
    email           VARCHAR(255) UNIQUE NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active','disabled','locked','pending')),
    last_login_at   TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ
);
COMMENT ON TABLE users IS 'Internal bank staff (agents, supervisors, compliance, admins). Mirror of Dex; external_id is the Dex/AD subject.';
CREATE TRIGGER trg_users_updated_at BEFORE UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE roles (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name            VARCHAR(64) UNIQUE NOT NULL
                    CHECK (name IN ('agent','supervisor','compliance','admin','ops')),
    description     TEXT,
    permissions     JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE roles IS 'RBAC role definitions. permissions is JSON array of permission strings consumed by OPA.';
CREATE TRIGGER trg_roles_updated_at BEFORE UPDATE ON roles
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE user_roles (
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id         UUID NOT NULL REFERENCES roles(id) ON DELETE RESTRICT,
    granted_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    granted_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    PRIMARY KEY (user_id, role_id)
);
COMMENT ON TABLE user_roles IS 'M:N user↔role mapping.';

CREATE TABLE auth_events (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             UUID REFERENCES users(id) ON DELETE SET NULL,
    username_attempted  VARCHAR(120),
    auth_event_type     VARCHAR(40) NOT NULL
                        CHECK (auth_event_type IN (
                            'login_attempt','login_success','login_failed',
                            'mfa_challenge_issued','mfa_success','mfa_failed',
                            'logout','token_refresh','token_revoked',
                            'password_reset_requested','password_changed',
                            'session_expired','rate_limit_triggered',
                            'permission_denied','privilege_escalation_attempt')),
    success             BOOLEAN NOT NULL,
    failure_reason      VARCHAR(60),
    session_id          UUID,
    jti                 VARCHAR(64),                    -- JWT ID (NOT the token)
    ip                  INET NOT NULL,
    user_agent          TEXT NOT NULL,
    mfa_method          VARCHAR(20)
                        CHECK (mfa_method IS NULL OR mfa_method IN ('totp','sms','email','webauthn')),
    permission_attempted TEXT,
    resource            TEXT,
    geo_country         VARCHAR(60),
    geo_city            VARCHAR(120),
    metadata            JSONB NOT NULL DEFAULT '{}'::jsonb,
    at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE auth_events IS 'Separate from audit_events for compliance retention. NEVER store full tokens or passwords.';

-- =============================================================================
-- C. OPERATIONAL STATE (queues, SLA, assignments, escalations) (6 tables)
-- =============================================================================

CREATE TABLE branches (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code        VARCHAR(20) UNIQUE NOT NULL,
    name        VARCHAR(120) NOT NULL,
    type        VARCHAR(20) NOT NULL DEFAULT 'branch'
                CHECK (type IN ('branch','regional','zonal','ho')),
    city        VARCHAR(60) NOT NULL,
    state       VARCHAR(60) NOT NULL,
    region      VARCHAR(20),
    parent_id   UUID REFERENCES branches(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE branches IS
    'UBI organisational tree. branch -> regional -> zonal -> HO via parent_id. '
    'Drives Ops Spec section 7 geo routing + section 8 escalation ladder.';
CREATE INDEX idx_branches_type   ON branches(type);
CREATE INDEX idx_branches_parent ON branches(parent_id) WHERE parent_id IS NOT NULL;

CREATE TABLE agent_queues (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name            VARCHAR(80) UNIQUE NOT NULL,
    description     TEXT,
    category        VARCHAR(40),       -- matches triage category enum
    product         VARCHAR(40),
    skill_required  INTEGER NOT NULL DEFAULT 1 CHECK (skill_required BETWEEN 1 AND 5),
    -- M4: routing matrix (Ops Spec section 7)
    scope           VARCHAR(20) NOT NULL DEFAULT 'central'
                    CHECK (scope IN ('central','branch','regional','zonal','ho')),
    branch_id       UUID REFERENCES branches(id) ON DELETE SET NULL,
    shift_window    JSONB,
    skill_tag       VARCHAR(40),
    active          BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE agent_queues IS 'Routing targets. scope+branch_id+skill_tag drive Ops Spec section 7 matrix.';
CREATE INDEX idx_agent_queues_scope  ON agent_queues(scope);
CREATE INDEX idx_agent_queues_branch ON agent_queues(branch_id) WHERE branch_id IS NOT NULL;
CREATE INDEX idx_agent_queues_skill  ON agent_queues(skill_tag) WHERE skill_tag IS NOT NULL;
CREATE TRIGGER trg_agent_queues_updated_at BEFORE UPDATE ON agent_queues
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE queue_memberships (
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    queue_id        UUID NOT NULL REFERENCES agent_queues(id) ON DELETE CASCADE,
    skill_level     INTEGER NOT NULL DEFAULT 1 CHECK (skill_level BETWEEN 1 AND 5),
    active          BOOLEAN NOT NULL DEFAULT TRUE,
    joined_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, queue_id)
);
COMMENT ON TABLE queue_memberships IS 'Which agents staff which queues + their skill level.';

CREATE TABLE sla_policies (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name                VARCHAR(120) UNIQUE NOT NULL,
    category            VARCHAR(40),                    -- NULL = applies to all categories
    product             VARCHAR(40),                    -- NULL = all products
    channel             VARCHAR(40),                    -- NULL = all channels
    severity            VARCHAR(4),                     -- NULL = all severities
    response_minutes    INTEGER NOT NULL CHECK (response_minutes > 0),
    resolution_minutes  INTEGER NOT NULL CHECK (resolution_minutes > 0),
    regulatory_days     INTEGER,                        -- RB-IOS 30 days where applicable
    active              BOOLEAN NOT NULL DEFAULT TRUE,
    priority            INTEGER NOT NULL DEFAULT 100,   -- More-specific policy wins (lower number = higher specificity match)
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE sla_policies IS 'Configurable SLAs. Matching: most specific policy (more non-null match fields) wins. priority breaks ties.';
CREATE TRIGGER trg_sla_policies_updated_at BEFORE UPDATE ON sla_policies
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ticket_assignments / escalations / sla_events declared AFTER tickets table

-- =============================================================================
-- D. AI & KNOWLEDGE (3 tables + 2 chunk tables for RAG)
-- =============================================================================

CREATE TABLE rbi_circulars (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    circular_no     VARCHAR(120) UNIQUE NOT NULL,
    title           TEXT NOT NULL,
    source_url      TEXT,
    issued_on       DATE,
    body            TEXT NOT NULL,
    chunk_count     INTEGER NOT NULL DEFAULT 0,
    embedded_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE rbi_circulars IS 'Public RBI master circulars. body kept verbatim; chunks stored separately. Vectors live in Qdrant keyed by chunk_id.';
CREATE TRIGGER trg_rbi_circulars_updated_at BEFORE UPDATE ON rbi_circulars
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE rbi_circular_chunks (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    circular_id     UUID NOT NULL REFERENCES rbi_circulars(id) ON DELETE CASCADE,
    chunk_index     INTEGER NOT NULL,
    passage         TEXT NOT NULL,
    paragraph_ref   VARCHAR(120),                       -- e.g. "Para 7.2"
    char_start      INTEGER,
    char_end        INTEGER,
    token_count     INTEGER,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (circular_id, chunk_index)
);
COMMENT ON TABLE rbi_circular_chunks IS 'Chunked passages of RBI circulars. id is the Qdrant point key. Citations reference this table.';

CREATE TABLE internal_sops (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    sop_no          VARCHAR(120) UNIQUE NOT NULL,
    title           TEXT NOT NULL,
    body            TEXT NOT NULL,
    owning_dept     VARCHAR(80),
    chunk_count     INTEGER NOT NULL DEFAULT 0,
    embedded_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE internal_sops IS 'UBI internal procedures / SOPs. Same shape as rbi_circulars but ownership is internal.';
CREATE TRIGGER trg_internal_sops_updated_at BEFORE UPDATE ON internal_sops
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE internal_sop_chunks (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    sop_id          UUID NOT NULL REFERENCES internal_sops(id) ON DELETE CASCADE,
    chunk_index     INTEGER NOT NULL,
    passage         TEXT NOT NULL,
    paragraph_ref   VARCHAR(120),
    char_start      INTEGER,
    char_end        INTEGER,
    token_count     INTEGER,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (sop_id, chunk_index)
);
COMMENT ON TABLE internal_sop_chunks IS 'Chunked passages of internal SOPs.';

CREATE TABLE llm_call_log (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id           UUID,                            -- may be NULL for warmup / background calls
    purpose             VARCHAR(40) NOT NULL
                        CHECK (purpose IN ('triage','draft','agent_step','embed','rag_rerank','warmup','other')),
    model_name          VARCHAR(120) NOT NULL,
    model_version       VARCHAR(60) NOT NULL,
    prompt_version      VARCHAR(60),
    provider            VARCHAR(30) NOT NULL
                        CHECK (provider IN ('groq','anthropic','openai','ollama-local','vllm-local')),
    prompt_hash         CHAR(64) NOT NULL,               -- SHA-256 hex of full prompt
    input_tokens        INTEGER NOT NULL CHECK (input_tokens >= 0),
    output_tokens       INTEGER NOT NULL CHECK (output_tokens >= 0),
    latency_ms          INTEGER NOT NULL CHECK (latency_ms >= 0),
    cost_micro_usd      INTEGER NOT NULL DEFAULT 0,
    cache_hit           BOOLEAN NOT NULL DEFAULT FALSE,
    error               TEXT,
    at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE llm_call_log IS 'Every LLM call: model, tokens, latency, cost. Cost tracking + reproducibility audit. NEVER log full prompt or response — hash only.';

-- =============================================================================
-- A. OPERATIONAL CORE (9 tables)
-- =============================================================================

CREATE TABLE customers (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cif                 VARCHAR(32) UNIQUE,                  -- nullable for stubs
    is_stub             BOOLEAN NOT NULL DEFAULT FALSE,
    merged_into         UUID REFERENCES customers(id) ON DELETE RESTRICT,
                        -- when a stub is merged into a real customer, this points to the survivor
    name                VARCHAR(255),
    preferred_language  VARCHAR(8) DEFAULT 'en-IN',
    home_city           VARCHAR(120),
    home_state          VARCHAR(120),
    -- M4: geo routing + wealth tier (Ops Spec section 7)
    home_branch_id      UUID REFERENCES branches(id) ON DELETE SET NULL,
    tier                VARCHAR(20) NOT NULL DEFAULT 'STANDARD'
                        CHECK (tier IN ('STANDARD','WEALTH','VIP')),
    created_via         VARCHAR(40),                         -- channel name when stub created
    -- M6: DPDP erasure (Ops Spec §11.3)
    erasure_requested_at TIMESTAMPTZ,                        -- compliance-officer set; redaction-job watches this
    erasure_completed_at TIMESTAMPTZ,                        -- redaction-job stamps on completion
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at          TIMESTAMPTZ,
    CHECK (is_stub = TRUE OR cif IS NOT NULL),               -- non-stub MUST have CIF
    CHECK (merged_into IS NULL OR merged_into <> id)         -- no self-merge
);
COMMENT ON TABLE customers IS 'Customer master. Real customers have CIF. Stubs created for first-time complainers; merged into a real customer when CIF later identified.';
CREATE INDEX idx_customers_home_branch ON customers(home_branch_id) WHERE home_branch_id IS NOT NULL;
CREATE INDEX idx_customers_tier        ON customers(tier);
CREATE TRIGGER trg_customers_updated_at BEFORE UPDATE ON customers
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE identities (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id     UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    type            VARCHAR(32) NOT NULL
                    CHECK (type IN ('phone','email','vpa','account_number','twitter_handle','branch_walk_in_id','telegram')),
    -- PII at rest: value_enc is pgp_sym_encrypt(plaintext, app.enc_key); the
    -- plaintext never lands on disk. value_bidx is hmac(plaintext, key,'sha256')
    -- — a deterministic "blind index" so equality lookups and per-customer
    -- uniqueness work without decrypting. Search/lookup is on value_bidx;
    -- display reads decrypt value_enc with current_setting('app.enc_key').
    value_enc       BYTEA NOT NULL,
    value_bidx      BYTEA NOT NULL,
    source          VARCHAR(40),                             -- channel that proved this identity
    verified_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Slice 3b: per-customer uniqueness (not global) so one phone/email can front
    -- several CIFs (shared family number, joint holders). Resolution picks one
    -- deterministically; the auth handler considers all CIFs behind the handle.
    -- Uniqueness is on the blind index (deterministic), giving the same
    -- guarantee the old UNIQUE(...,value) did.
    UNIQUE (customer_id, type, value_bidx)
);
COMMENT ON TABLE identities IS 'Customer identifier mappings. value encrypted at rest (value_enc) with an HMAC blind index (value_bidx) for lookup/uniqueness. A value MAY map to several customers (Slice 3b multi-CIF); a customer cannot hold the same identity twice.';
CREATE INDEX idx_identities_type_value ON identities(type, value_bidx);

CREATE TABLE incidents (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    severity                VARCHAR(4) NOT NULL CHECK (severity IN ('P0','P1','P2','P3','P4')),
    status                  VARCHAR(20) NOT NULL DEFAULT 'open'
                            CHECK (status IN ('open','investigating','resolved','false_positive')),
    root_cause_hypothesis   TEXT,
    affected_product        VARCHAR(40),
    affected_category       VARCHAR(40),
    geo_city                VARCHAR(120),
    geo_state               VARCHAR(120),
    geo_pincode             VARCHAR(6),
    affected_ticket_count   INTEGER NOT NULL DEFAULT 0,
    affected_customer_count INTEGER NOT NULL DEFAULT 0,
    detection_method        VARCHAR(40)
                            CHECK (detection_method IN ('geo_time_cluster','category_rate_anomaly','transaction_ref_overlap','manual')),
    first_ticket_at         TIMESTAMPTZ,
    detected_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at             TIMESTAMPTZ,
    resolution_notes        TEXT,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE incidents IS 'Parent record for clustered complaints. affected_ticket_count is maintained by a background job to avoid hot-path count(*).';
CREATE TRIGGER trg_incidents_updated_at BEFORE UPDATE ON incidents
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE complaint_categories (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code                    VARCHAR(40) UNIQUE NOT NULL,   -- matches the enum in contracts/kafka + openapi
    display_name            VARCHAR(120) NOT NULL,
    resolution_class        CHAR(1) NOT NULL CHECK (resolution_class IN ('A','B','C')),
    default_severity        VARCHAR(4) NOT NULL CHECK (default_severity IN ('P0','P1','P2','P3','P4')),
    rbi_reportable_default  BOOLEAN NOT NULL DEFAULT FALSE,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE complaint_categories IS
    'Lookup for canonical complaint intent codes. resolution_class (A/B/C) gates auto-send (Ops Spec §5); default_severity is the floor before rule-engine adjustments (Ops Spec §4). Seeded via seed/complaint_categories.sql.';
CREATE INDEX idx_complaint_categories_class ON complaint_categories(resolution_class);

-- Conversation layer: the chat session a customer holds on one channel. Tickets
-- are grievances raised *within* a conversation; chit-chat / requests are
-- ticketless touches on it. Key: (customer_id, channel, external_thread_id),
-- reused within a 7-day idle window.
CREATE TABLE conversations (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id         UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    channel             VARCHAR(40) NOT NULL,
    external_thread_id  VARCHAR(255),                       -- chat_id / wa_id / email token; NULL for IVR/branch
    status              VARCHAR(20) NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active','idle')),
    assurance_tier      VARCHAR(20) NOT NULL DEFAULT 'STUB'
                        CHECK (assurance_tier IN ('ANONYMOUS','STUB','VERIFIED')),
    verified_until      TIMESTAMPTZ,                        -- VERIFIED expiry (moved off tickets)
    opened_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_activity_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE conversations IS
    'Per-channel chat session. Holds verification (assurance_tier/verified_until). Tickets link via tickets.conversation_id; touches via channel_touches.conversation_id.';
CREATE INDEX idx_conversations_lookup ON conversations(customer_id, channel, external_thread_id, last_activity_at DESC);
CREATE TRIGGER trg_conversations_updated_at BEFORE UPDATE ON conversations
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE tickets (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_no               VARCHAR(40) UNIQUE NOT NULL,   -- SAM-2026-000001
    customer_id             UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,

    -- Design §4: complaint (alleged deficiency in service) vs request (pure
    -- query). Requests are auto-closed and excluded from grievance queues /
    -- complaint counts / RBI reporting. Default 'complaint' (bias to complaint).
    kind                    VARCHAR(20) NOT NULL DEFAULT 'complaint'
                            CHECK (kind IN ('complaint','request','chitchat')),

    -- Triage denorms for query speed (authoritative copy in triage table)
    category                VARCHAR(40),
    category_id             UUID REFERENCES complaint_categories(id) ON DELETE SET NULL,
    sub_category            VARCHAR(80),
    product                 VARCHAR(40),
    severity                VARCHAR(4) CHECK (severity IS NULL OR severity IN ('P0','P1','P2','P3','P4')),
    sentiment               VARCHAR(20),
    primary_language        VARCHAR(8),

    -- Dedup (Ops Spec §3)
    parent_ticket_id        UUID REFERENCES tickets(id) ON DELETE SET NULL,
    related_ticket_id       UUID REFERENCES tickets(id) ON DELETE SET NULL,
    secondary_intents       JSONB NOT NULL DEFAULT '[]'::jsonb,
    ambiguous_identity      BOOLEAN NOT NULL DEFAULT FALSE,
    assurance_tier          VARCHAR(20) NOT NULL DEFAULT 'STUB'
                            CHECK (assurance_tier IN ('ANONYMOUS','STUB','VERIFIED')),
    verified_until          TIMESTAMPTZ,                    -- Slice 3: VERIFIED expiry (conversation-scoped auth)
    -- Ops Spec §3 Rule 2: channel-native conversation handle.
    -- WhatsApp: wa_id; email: In-Reply-To Message-Id; RBI CMS: cms_complaint_id.
    external_thread_id      VARCHAR(255),
    conversation_id         UUID REFERENCES conversations(id) ON DELETE SET NULL,  -- the conversation the grievance was raised in

    -- State
    status                  VARCHAR(30) NOT NULL DEFAULT 'open'
                            CHECK (status IN ('open','triaged','assigned','in_review','awaiting_customer','awaiting_third_party','escalated','resolved','closed','withdrawn','rejected','merged')),

    -- Routing
    assigned_to             UUID REFERENCES users(id) ON DELETE SET NULL,
    assigned_at             TIMESTAMPTZ,
    assigned_queue_id       UUID REFERENCES agent_queues(id) ON DELETE SET NULL,

    -- Regulatory
    rbi_reportable          BOOLEAN NOT NULL DEFAULT FALSE,
    rbi_cms_complaint_id    VARCHAR(120),                  -- when ingested from / referenced by CMS portal

    -- Geo
    geo_city                VARCHAR(120),
    geo_state               VARCHAR(120),

    -- Clustering
    incident_id             UUID REFERENCES incidents(id) ON DELETE SET NULL,

    -- SLA
    sla_policy_id           UUID REFERENCES sla_policies(id) ON DELETE SET NULL,
    sla_deadline            TIMESTAMPTZ,                   -- regulatory deadline (RB-IOS 30 days where applicable)
    sla_response_deadline   TIMESTAMPTZ,
    sla_resolution_deadline TIMESTAMPTZ,
    sla_warn_at             TIMESTAMPTZ,                   -- business-time point where the resolution clock hits the breach-warn fraction (scheduler-owned)
    sla_paused_at           TIMESTAMPTZ,                   -- set while the SLA clock is paused on a customer blocker (status awaiting_customer); NULL = running
    sla_breach_count        INTEGER NOT NULL DEFAULT 0,

    -- Lifecycle
    opened_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at             TIMESTAMPTZ,
    closed_at               TIMESTAMPTZ,
    resolution_summary      TEXT,
    resolution_category     VARCHAR(40),

    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at              TIMESTAMPTZ,                   -- soft delete for retention compliance

    CHECK (resolved_at IS NULL OR resolved_at >= opened_at),
    CHECK (closed_at IS NULL OR closed_at >= COALESCE(resolved_at, opened_at))
);
COMMENT ON TABLE tickets IS 'Canonical complaint. category/product/severity/sentiment denormalised here for query speed; authoritative copy on triage table.';
CREATE TRIGGER trg_tickets_updated_at BEFORE UPDATE ON tickets
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE channel_touches (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id               UUID REFERENCES tickets(id) ON DELETE CASCADE,   -- NULL for ticketless touches (chit-chat / request)
    conversation_id         UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    channel                 VARCHAR(40) NOT NULL
                            CHECK (channel IN ('whatsapp','email','ivr','rbi_cms','twitter','branch','letter','internet_banking','mobile_app','atm','sms','twitter_dm','ivr_callback','telegram')),
    direction               VARCHAR(4) NOT NULL CHECK (direction IN ('in','out')),
    external_message_id     VARCHAR(255),                  -- channel-provided ID
    external_thread_id      VARCHAR(255),                  -- Ops Spec §3 Rule 2 (denorm of tickets.external_thread_id)
    raw_content             TEXT NOT NULL,
    language                VARCHAR(8),
    assurance_tier          VARCHAR(20)
                            CHECK (assurance_tier IS NULL OR assurance_tier IN ('ANONYMOUS','STUB','VERIFIED')),
    delivery_status         VARCHAR(20)
                            CHECK (delivery_status IS NULL OR delivery_status IN ('queued','sent','delivered','read','failed','received')),
    attachments             JSONB NOT NULL DEFAULT '[]'::jsonb,
    raw_metadata            JSONB NOT NULL DEFAULT '{}'::jsonb,
    received_at             TIMESTAMPTZ NOT NULL,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE channel_touches IS 'Every inbound and outbound message on a conversation; ticket_id NULL for ticketless (chit-chat / request). raw_metadata is opaque (channel-specific).';

CREATE TABLE complaints_raw_dedup (
    dedup_key    CHAR(64) PRIMARY KEY,
    channel      VARCHAR(40) NOT NULL,
    external_id  VARCHAR(255) NOT NULL,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE complaints_raw_dedup IS
    'Idempotency log for inbound channel adapters (Ops Spec §1). dedup_key = sha256(channel + external_id).';
CREATE INDEX idx_complaints_raw_dedup_seen ON complaints_raw_dedup(first_seen_at);

CREATE TABLE complaints_shadow (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    channel      VARCHAR(40) NOT NULL,
    external_id  VARCHAR(255),
    reason       VARCHAR(40) NOT NULL
                 CHECK (reason IN ('duplicate','spam','rate_capped','auto_reply','attachment_rejected','not_a_complaint','unparseable')),
    payload      JSONB NOT NULL,
    received_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE complaints_shadow IS
    'Raw events dropped by ingest before ticket creation (Ops Spec §1). Forensics + tuning data.';
CREATE INDEX idx_complaints_shadow_reason ON complaints_shadow(reason, received_at);

CREATE TABLE service_requests (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id            UUID REFERENCES customers(id) ON DELETE SET NULL,
    channel                VARCHAR(40) NOT NULL,
    raw_text               TEXT NOT NULL,
    intent                 VARCHAR(40),
    fulfilled_at           TIMESTAMPTZ,
    masked_response_hash   CHAR(64),
    received_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE service_requests IS
    'Inbound messages the intent gate classified as service_request (Ops Spec §1). Answered directly; never become tickets.';
CREATE INDEX idx_service_requests_customer ON service_requests(customer_id, received_at);

CREATE TABLE triage (
    ticket_id               UUID PRIMARY KEY REFERENCES tickets(id) ON DELETE CASCADE,
    triage_id               UUID NOT NULL DEFAULT gen_random_uuid(),
    classification          JSONB NOT NULL,               -- full TriageClassification object
    confidence              NUMERIC(5,4) NOT NULL CHECK (confidence BETWEEN 0 AND 1),
    rbi_reportable          BOOLEAN NOT NULL,
    rbi_reporting_reason    TEXT,
    root_cause_hypothesis   TEXT,
    rationale               TEXT,
    detected_language       VARCHAR(8) NOT NULL,
    model_name              VARCHAR(120) NOT NULL,
    model_version           VARCHAR(60) NOT NULL,
    prompt_version          VARCHAR(60) NOT NULL,
    provider                VARCHAR(30) NOT NULL,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE triage IS 'AI triage output, 1:1 with tickets. classification JSONB is the authoritative source; denorms on tickets are for speed.';

CREATE TABLE draft_replies (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id           UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    body                TEXT NOT NULL,
    subject             TEXT,                              -- email channel only
    language            VARCHAR(8) NOT NULL,
    channel             VARCHAR(40) NOT NULL,
    confidence          NUMERIC(5,4) NOT NULL CHECK (confidence BETWEEN 0 AND 1),
    auto_send           BOOLEAN NOT NULL DEFAULT FALSE,
    auto_send_threshold NUMERIC(5,4),
    sent                BOOLEAN NOT NULL DEFAULT FALSE,
    sent_at             TIMESTAMPTZ,
    sent_by_agent       UUID REFERENCES users(id) ON DELETE SET NULL,    -- NULL for auto-send
    edited_from_draft   UUID REFERENCES draft_replies(id) ON DELETE SET NULL,
                        -- if agent edited an earlier draft, this points to it
    model_name          VARCHAR(120) NOT NULL,
    model_version       VARCHAR(60) NOT NULL,
    prompt_version      VARCHAR(60) NOT NULL,
    provider            VARCHAR(30) NOT NULL,
    tokens_input        INTEGER NOT NULL DEFAULT 0,
    tokens_output       INTEGER NOT NULL DEFAULT 0,
    agent_trace         JSONB,                             -- LangGraph step trace if requested
    review              JSONB,                             -- supervisor/critic verdict (grounded/safe/resolves/issues/verdict)
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Customer satisfaction (CSAT) captured on the public status page after a
-- complaint is resolved/closed. One rating per ticket (latest wins).
CREATE TABLE ticket_feedback (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id   UUID NOT NULL UNIQUE REFERENCES tickets(id) ON DELETE CASCADE,
    rating      SMALLINT NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment     TEXT,
    at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Resolution template / macro library (PS: "suggest resolution templates").
-- Agents insert these into a reply and edit; category NULL = any category.
CREATE TABLE reply_templates (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title       VARCHAR(120) NOT NULL UNIQUE,
    category    VARCHAR(40),                       -- NULL = applies to any category
    language    VARCHAR(8) NOT NULL DEFAULT 'en-IN',
    body        TEXT NOT NULL,
    active      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE draft_replies IS 'AI- or agent-edited reply drafts. sent flag flips when Notification Dispatcher confirms dispatch.';

CREATE TABLE citations (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    draft_id        UUID NOT NULL REFERENCES draft_replies(id) ON DELETE CASCADE,
    circular_id     UUID REFERENCES rbi_circulars(id) ON DELETE RESTRICT,
    circular_chunk_id UUID REFERENCES rbi_circular_chunks(id) ON DELETE RESTRICT,
    sop_id          UUID REFERENCES internal_sops(id) ON DELETE RESTRICT,
    sop_chunk_id    UUID REFERENCES internal_sop_chunks(id) ON DELETE RESTRICT,
    passage         TEXT NOT NULL,
    paragraph_ref   VARCHAR(120),
    relevance       NUMERIC(5,4) CHECK (relevance IS NULL OR relevance BETWEEN 0 AND 1),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Exactly one source must be set (circular OR sop)
    CHECK (
        (circular_id IS NOT NULL AND sop_id IS NULL)
        OR (sop_id IS NOT NULL AND circular_id IS NULL)
    )
);
COMMENT ON TABLE citations IS 'RAG citation references on a draft reply. Exactly one source (circular OR sop) per row.';

CREATE TABLE outbound_messages (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id           UUID NOT NULL REFERENCES tickets(id) ON DELETE RESTRICT,
    draft_id            UUID NOT NULL REFERENCES draft_replies(id) ON DELETE RESTRICT,
    channel             VARCHAR(40) NOT NULL,
    idempotency_key     CHAR(64) UNIQUE NOT NULL,         -- SHA-256 hex
    external_message_id VARCHAR(255),
    status              VARCHAR(20) NOT NULL DEFAULT 'queued'
                        CHECK (status IN ('queued','sent','delivered','read','failed')),
    error_code          VARCHAR(60),
    error_message       TEXT,
    sent_by             VARCHAR(40) NOT NULL DEFAULT 'system',  -- user_id (UUID) or 'system'
    auto_sent           BOOLEAN NOT NULL DEFAULT FALSE,
    queued_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sent_at             TIMESTAMPTZ,
    delivered_at        TIMESTAMPTZ,
    read_at             TIMESTAMPTZ,
    failed_at           TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE outbound_messages IS 'Idempotent dispatch log. idempotency_key = SHA-256(ticket_id || draft_id || channel). Status evolves via delivery webhooks.';
CREATE TRIGGER trg_outbound_messages_updated_at BEFORE UPDATE ON outbound_messages
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ----- Operational state tables that depend on tickets + users -----

CREATE TABLE ticket_assignments (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    queue_id        UUID REFERENCES agent_queues(id) ON DELETE SET NULL,
    assigned_by     UUID REFERENCES users(id) ON DELETE SET NULL,    -- NULL for system
    reason          VARCHAR(40) NOT NULL DEFAULT 'initial_assignment'
                    CHECK (reason IN ('initial_assignment','reassignment_manual','reassignment_skill','reassignment_escalation','reassignment_load_balance')),
    assigned_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    released_at     TIMESTAMPTZ,
    CHECK (released_at IS NULL OR released_at >= assigned_at)
);
COMMENT ON TABLE ticket_assignments IS 'Assignment history. Current assignment = row with released_at IS NULL.';

-- Agent presence / availability for workload balancing and claim-next. No row
-- = offline; live workload is computed on read (count of open assigned tickets).
CREATE TABLE agent_presence (
    user_id           UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    status            VARCHAR(20) NOT NULL DEFAULT 'available'
                      CHECK (status IN ('available','busy','away','offline')),
    capacity          INTEGER NOT NULL DEFAULT 5 CHECK (capacity >= 0),
    status_changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE agent_presence IS 'Agent self-set availability for claim-next + workload balancing. No row = offline. Workload computed on read, not stored.';

CREATE TABLE escalations (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id           UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    from_user_id        UUID REFERENCES users(id) ON DELETE SET NULL,   -- NULL for system-initiated
    to_user_id          UUID REFERENCES users(id) ON DELETE RESTRICT,   -- NULL when targeting a role
    escalation_to_role  VARCHAR(40)
                        CHECK (escalation_to_role IS NULL OR escalation_to_role IN (
                            'senior_agent','supervisor','ops_manager','compliance',
                            'branch_head','internal_ombudsman','external_rbi_io')),
    reason              VARCHAR(40) NOT NULL
                        CHECK (reason IN (
                            'sla_breach_imminent','sla_breach','severity_increase',
                            'manual_supervisor','manual_agent','customer_request',
                            'regulatory_priority','fraud_suspected',
                            'class_c_unpicked','low_ai_confidence','reopen_repeated',
                            'customer_rejection','legal_threat','io_review_overdue')),
    reason_detail       TEXT,
    escalation_level    INTEGER NOT NULL CHECK (escalation_level BETWEEN 1 AND 7),
    at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE escalations IS
    'Each escalation event (Ops Spec section 8 ladder). System-initiated rows have from_user_id=NULL and target a role via escalation_to_role.';
CREATE INDEX idx_escalations_ticket_at ON escalations(ticket_id, at DESC);

CREATE TABLE sla_events (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    sla_policy_id   UUID REFERENCES sla_policies(id) ON DELETE SET NULL,
    event_type      VARCHAR(20) NOT NULL
                    CHECK (event_type IN ('started','paused','resumed','breach_warning','breached','closed')),
    reason          TEXT,
    at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE sla_events IS 'SLA timer lifecycle. Pause/resume for awaiting_customer states. Breach event triggers escalation rules.';

-- Bank holiday calendar. SLA business-time arithmetic in the scheduler skips any
-- date present here (in addition to weekends). Editable by ops without a redeploy.
CREATE TABLE business_holidays (
    holiday_date DATE PRIMARY KEY,
    name         TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE business_holidays IS 'Bank holiday calendar. SLA business-time clocks skip these dates (plus weekends).';

-- M5 — Internal Ombudsman reviews + 4-eyes + draft edits (Ops Spec section 8).

CREATE TABLE internal_ombudsman_reviews (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    requested_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    requested_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    reviewer_id     UUID REFERENCES users(id) ON DELETE SET NULL,
    decision        VARCHAR(20)
                    CHECK (decision IS NULL OR decision IN ('pending','upheld','reversed','partially_reversed')),
    decided_at      TIMESTAMPTZ,
    rationale       TEXT,
    customer_notified_at TIMESTAMPTZ
);
COMMENT ON TABLE internal_ombudsman_reviews IS
    'Internal Ombudsman pass triggered when the customer rejects the bank-side final resolution. Decision upheld means the customer may approach the external RBI Banking Ombudsman.';
CREATE INDEX idx_io_reviews_ticket_at ON internal_ombudsman_reviews(ticket_id, requested_at DESC);
CREATE INDEX idx_io_reviews_pending   ON internal_ombudsman_reviews(decision)
    WHERE decision IS NULL OR decision = 'pending';

CREATE TABLE four_eyes_requests (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID REFERENCES tickets(id) ON DELETE CASCADE,        -- nullable: a bulk request is group-scoped
    incident_id     UUID REFERENCES incidents(id) ON DELETE CASCADE,      -- set for action_type='bulk_group_reply'
    action_type     VARCHAR(40) NOT NULL
                    CHECK (action_type IN (
                        'manual_merge_override','close_without_reply',
                        'audit_redaction_edit','large_refund','class_b_auto_send_borderline',
                        'bulk_group_reply')),
    action_payload  JSONB NOT NULL DEFAULT '{}'::jsonb,
    requested_by    UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    requested_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    status          VARCHAR(20) NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending','approved','denied','withdrawn','expired')),
    approver_id     UUID REFERENCES users(id) ON DELETE SET NULL,
    approved_at     TIMESTAMPTZ,
    note            TEXT,
    CONSTRAINT four_eyes_scope_chk CHECK (ticket_id IS NOT NULL OR incident_id IS NOT NULL)
);
COMMENT ON TABLE four_eyes_requests IS
    'Supervisor co-sign queue (Ops Spec section 8). Hard rule: certain actions never commit without a second pair of eyes.';
CREATE INDEX idx_four_eyes_pending ON four_eyes_requests(status, requested_at) WHERE status = 'pending';
CREATE INDEX idx_four_eyes_ticket  ON four_eyes_requests(ticket_id, requested_at DESC);

CREATE TABLE draft_edits (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    draft_id        UUID NOT NULL REFERENCES draft_replies(id) ON DELETE CASCADE,
    edited_by       UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    before_text     TEXT NOT NULL,
    after_text      TEXT NOT NULL,
    edit_kind       VARCHAR(20) NOT NULL DEFAULT 'rewrite'
                    CHECK (edit_kind IN ('rewrite','tone_softening','factual_fix','translation_fix','rejection')),
    at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE draft_edits IS
    'Agent corrections to AI-generated drafts (Ops Spec section 10 learn loop). Weekly batch reviewed offline; corrections feed the fine-tune corpus.';
CREATE INDEX idx_draft_edits_draft ON draft_edits(draft_id, at);
CREATE INDEX idx_draft_edits_at    ON draft_edits(at);

CREATE TABLE ops_actions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    kind            VARCHAR(40) NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'requested'
                    CHECK (status IN ('requested','authorised','in_progress','completed','failed','cancelled')),
    request_payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    result_payload  JSONB,
    authorised_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    authorised_at   TIMESTAMPTZ,
    requested_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at    TIMESTAMPTZ,
    failed_reason   TEXT
);
COMMENT ON TABLE ops_actions IS
    'Lifecycle of a downstream banking action emitted by class-B triage. '
    'System of record for chargebacks, card blocks, NEFT traces, etc. — Kafka events transport, this table persists.';
CREATE INDEX idx_ops_actions_ticket  ON ops_actions(ticket_id, requested_at);
CREATE INDEX idx_ops_actions_pending ON ops_actions(status, requested_at)
    WHERE status NOT IN ('completed','failed','cancelled');

CREATE TABLE promised_actions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    kind            VARCHAR(40) NOT NULL,
    description     TEXT,
    deadline        TIMESTAMPTZ NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending','fulfilled','breached','cancelled')),
    fulfilled_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE promised_actions IS
    'Deferred-action promises made in replies. SLA engine watches deadline; missed → auto-escalate (Ops Spec §6).';
CREATE INDEX idx_promised_actions_deadline ON promised_actions(deadline) WHERE status = 'pending';
CREATE INDEX idx_promised_actions_ticket   ON promised_actions(ticket_id);

-- =============================================================================
-- E. COMPLIANCE & CUSTOMER OUTCOME (3 tables)
-- =============================================================================

CREATE TABLE customer_feedback (
    ticket_id       UUID PRIMARY KEY REFERENCES tickets(id) ON DELETE CASCADE,
    rating          INTEGER NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment         TEXT,
    at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE customer_feedback IS 'Post-resolution rating. 1:1 with tickets — customer may rate once.';

CREATE TABLE annexure_a_reports (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID NOT NULL REFERENCES tickets(id) ON DELETE RESTRICT,
    file_path       TEXT NOT NULL,                       -- MinIO key
    file_hash       CHAR(64) NOT NULL,                   -- SHA-256 hex
    generated_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    submitted_to_rbi BOOLEAN NOT NULL DEFAULT FALSE,
    submitted_at    TIMESTAMPTZ,
    rbi_acknowledgement_no VARCHAR(120),
    generated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE annexure_a_reports IS 'Generated RB-IOS Ombudsman replies. file_hash enables integrity verification.';

-- RBI CMS two-way: outbound Annexure-A submission to the regulator's Complaint
-- Management System + the status synced back. (Inbound RBI CMS -> us already
-- exists via ingestion-rbi-cms.) One row per ticket; re-submit updates it.
CREATE TABLE rbi_cms_submissions (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id          UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    annexure_report_id UUID REFERENCES annexure_a_reports(id) ON DELETE SET NULL,
    cms_submission_id  VARCHAR(120),
    status             VARCHAR(30) NOT NULL DEFAULT 'submitted'
                       CHECK (status IN ('submitted','received','under_review','resolved','closed','failed')),
    submitted_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    submitted_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_synced_at     TIMESTAMPTZ,
    error_message      TEXT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (ticket_id)
);
CREATE INDEX idx_rbi_cms_submissions_status ON rbi_cms_submissions(status);
COMMENT ON TABLE rbi_cms_submissions IS 'Outbound Annexure-A submissions to the RBI CMS + synced status. One per ticket (re-submit updates).';

CREATE TABLE audit_events (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       UUID REFERENCES tickets(id) ON DELETE RESTRICT,  -- nullable for system/auth/config scope
    scope           VARCHAR(20) NOT NULL
                    CHECK (scope IN ('ticket','system','auth','config','ai_decision')),
    actor_type      VARCHAR(20) NOT NULL
                    CHECK (actor_type IN ('ai','agent','supervisor','compliance','admin','system','customer')),
    actor_id        VARCHAR(255),                         -- user_id UUID, service name, or null
    action          VARCHAR(80) NOT NULL,                 -- documented action verb
    before_state    JSONB,
    after_state     JSONB,
    ip_address      INET,
    user_agent      TEXT,
    reason          TEXT,                                 -- required for override-style actions
    this_hash       CHAR(64) NOT NULL,                    -- SHA-256 hex
    prev_hash       CHAR(64) NOT NULL,                    -- previous event's this_hash; genesis = 64 zeros
    at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Append-only enforcement: deny UPDATE/DELETE via trigger (below)
    -- Constraint: ticket-scoped events MUST have ticket_id
    CHECK (scope IN ('system','auth','config') OR ticket_id IS NOT NULL OR scope = 'ai_decision')
);
COMMENT ON TABLE audit_events IS 'Append-only operational audit log. Hash-chained. UPDATE/DELETE blocked by trigger.';

-- Prevent mutation of audit_events
CREATE OR REPLACE FUNCTION block_audit_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_audit_no_update BEFORE UPDATE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION block_audit_mutation();
CREATE TRIGGER trg_audit_no_delete BEFORE DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION block_audit_mutation();

-- ----- M8: LangGraph agent runs + mock transactions (Master Plan §5) --------
-- agent_runs: one row per agent loop execution. Latest succeeded row per
-- ticket is what drafting (M9) consumes. trace JSONB carries the step-
-- by-step LLM + tool-call audit.

CREATE TABLE agent_runs (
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
    'LangGraph agent execution log (Master Plan §5). One row per run; latest succeeded '
    'row per ticket is what drafting consumes. trace JSONB renders the reasoning path.';

-- Mock transactions: demo-only backing store for the `check_transaction(rrn)`
-- tool. Prod replaces this with Finacle / NPCI lookup.
CREATE TABLE mock_transactions (
    rrn                 VARCHAR(40) PRIMARY KEY,
    customer_id         UUID REFERENCES customers(id) ON DELETE SET NULL,
    txn_type            VARCHAR(20) NOT NULL
                        CHECK (txn_type IN ('upi','imps','neft','rtgs','card_pos','card_ecom','atm_withdrawal')),
    amount_paise        BIGINT NOT NULL CHECK (amount_paise > 0),
    currency            CHAR(3) NOT NULL DEFAULT 'INR',
    status              VARCHAR(30) NOT NULL
                        CHECK (status IN (
                            'success','failed_at_beneficiary','failed_at_remitter',
                            'failed_timeout','reversed','pending'
                        )),
    failure_reason      TEXT,
    beneficiary_vpa     VARCHAR(120),
    -- beneficiary_account encrypted at rest (PII: where the money went).
    -- _enc = pgp_sym_encrypt(plaintext, app.enc_key); _bidx = hmac(...) blind
    -- index so the root-cause cluster query can GROUP failed credits by mule
    -- account without decrypting. beneficiary_ifsc stays plaintext — it's a
    -- public bank-branch routing code, not personal data.
    beneficiary_account_enc  BYTEA,
    beneficiary_account_bidx BYTEA,
    beneficiary_ifsc    VARCHAR(11),
    initiated_at        TIMESTAMPTZ NOT NULL,
    settled_at          TIMESTAMPTZ,
    reversed_at         TIMESTAMPTZ
);
COMMENT ON TABLE mock_transactions IS
    'Demo-only stand-in for Finacle / NPCI transaction lookup, queried by the '
    'check_transaction agent tool. Prod swaps for a real RPC.';

-- Slice 3 (design §4): per-conversation OTP/knowledge challenge state.
CREATE TABLE auth_challenges (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id        UUID REFERENCES tickets(id) ON DELETE CASCADE,    -- nullable: request flow has no ticket
    conversation_id  UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    channel          VARCHAR(40) NOT NULL,
    otp_hash         TEXT NOT NULL,                         -- hash, never the plaintext code
    candidate_cifs   JSONB NOT NULL DEFAULT '[]'::jsonb,    -- CIFs behind the handle (≥1)
    stage            VARCHAR(20) NOT NULL DEFAULT 'otp'
                     CHECK (stage IN ('otp','knowledge','done')),
    -- Why the challenge was issued: 'balance' disclosure (Slice 3) or ticketless
    -- 'status' check. handleAuthReply branches on this after a correct OTP.
    purpose          VARCHAR(40) NOT NULL DEFAULT 'balance'
                     CHECK (purpose IN ('balance','status')),
    attempts         INTEGER NOT NULL DEFAULT 0,
    status           VARCHAR(20) NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending','verified','failed','expired')),
    verified_cif     VARCHAR(32),
    -- verified_account encrypted at rest (PII: the verified account number).
    -- pgp_sym_encrypt(plaintext, app.enc_key); write-only, never searched.
    verified_account_enc BYTEA,
    expires_at       TIMESTAMPTZ NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE auth_challenges IS
    'Slice 3 (design §5): OTP/knowledge challenge per conversation. otp_hash is a hash. One live (pending) row per conversation.';
CREATE UNIQUE INDEX uq_auth_challenge_live ON auth_challenges(conversation_id) WHERE status = 'pending';

-- Slice 3 (design §4): demo-only account/balance backing store. Populated via
-- the admin "Demo customers" screen; prod swaps for the Finacle RPC.
CREATE TABLE mock_accounts (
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
    'Demo-only account/balance store (Slice 3). A CIF may have several rows (multi-account). Prod swaps for the Finacle RPC.';
CREATE INDEX idx_mock_accounts_cif ON mock_accounts(cif);

-- ----- M6: DPDP redaction forensic log (Ops Spec §11.3) ---------------------
-- One row per (customer, table, column-batch) wiped by the redaction job.
-- audit_event_id points at the hash-chained tombstone written in the same tx;
-- if the chain is later verified, the redaction is provably non-repudiable.

CREATE TABLE redaction_log (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id     UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    table_name      VARCHAR(80) NOT NULL,
    column_name     VARCHAR(512),                             -- NULL when whole rows are deleted; MinIO keys can run up to ~100 chars
    redaction_kind  VARCHAR(40) NOT NULL
                    CHECK (redaction_kind IN ('field_wipe','row_delete','tombstone','object_deleted','object_delete_failed','object_delete_skipped')),
    rows_affected   INTEGER NOT NULL DEFAULT 0 CHECK (rows_affected >= 0),
    audit_event_id  UUID REFERENCES audit_events(id) ON DELETE RESTRICT,
    performed_by    UUID REFERENCES users(id) ON DELETE SET NULL,   -- NULL = system / scheduled
    performed_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE redaction_log IS
    'Forensic log of DPDP redactions (Ops Spec §11.3). One row per (customer, table, column-batch). '
    'audit_event_id links to the hash-chained tombstone proving the redaction.';

-- Resolution playbooks: the data-driven SOP per complaint category (Ops Spec §5
-- A/B/C + §12 case flows). `steps` is an ordered JSONB array; each step is
-- {key,label,role,signal,detail}. `signal` is how a step auto-completes from
-- ticket state (e.g. ops_completed, reply_sent, four_eyes_clear, status_resolved,
-- annexure, card_block, otp_verified, io_review) or 'manual' for an explicit
-- check-off. This is the "next-best actions" surface — what the agent does to
-- RESOLVE, not just reply. Bank-configurable, not hardcoded.
CREATE TABLE resolution_playbooks (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    category         VARCHAR(40) UNIQUE NOT NULL,   -- matches complaint_categories.code
    resolution_class VARCHAR(4) NOT NULL CHECK (resolution_class IN ('A','B','C')),
    title            VARCHAR(120) NOT NULL,
    steps            JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE resolution_playbooks IS
    'Data-driven resolution SOP per category. steps = ordered [{key,label,role,signal,detail}]; '
    'signal drives auto-completion from ticket state. Surfaced as the ticket/incident next-steps checklist.';

-- Per-ticket completion of a playbook step that has no auto-signal (signal=manual).
-- Auto-signalled steps derive their done-state from ticket facts and are NOT
-- written here. PK (ticket_id, step_key) makes a check-off idempotent.
CREATE TABLE ticket_playbook_progress (
    ticket_id    UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    step_key     VARCHAR(60) NOT NULL,
    completed_by UUID REFERENCES users(id) ON DELETE SET NULL,
    completed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    note         TEXT,
    PRIMARY KEY (ticket_id, step_key)
);
COMMENT ON TABLE ticket_playbook_progress IS
    'Manual check-offs of playbook steps (signal=manual). Auto-signalled steps are derived, not stored.';

-- =============================================================================
-- INDEXES (Day 1, per master plan §10.4)
-- =============================================================================

CREATE INDEX idx_tickets_customer       ON tickets(customer_id);
CREATE INDEX idx_tickets_status         ON tickets(status);
CREATE INDEX idx_tickets_sla_deadline   ON tickets(sla_deadline)
                                        WHERE status NOT IN ('closed','resolved','withdrawn','rejected');
CREATE INDEX idx_tickets_sla_paused     ON tickets(sla_paused_at) WHERE sla_paused_at IS NOT NULL;
CREATE INDEX idx_tickets_geo            ON tickets(geo_state, geo_city);
CREATE INDEX idx_tickets_assigned       ON tickets(assigned_to) WHERE assigned_to IS NOT NULL;
CREATE INDEX idx_tickets_incident       ON tickets(incident_id) WHERE incident_id IS NOT NULL;
CREATE INDEX idx_tickets_rbi_flag       ON tickets(rbi_reportable) WHERE rbi_reportable = TRUE;
CREATE INDEX idx_tickets_opened_at      ON tickets(opened_at DESC);
CREATE INDEX idx_tickets_category_prod  ON tickets(category, product) WHERE deleted_at IS NULL;
CREATE INDEX idx_tickets_category_id    ON tickets(category_id) WHERE category_id IS NOT NULL;
CREATE INDEX idx_tickets_parent         ON tickets(parent_ticket_id) WHERE parent_ticket_id IS NOT NULL;
CREATE INDEX idx_tickets_related        ON tickets(related_ticket_id) WHERE related_ticket_id IS NOT NULL;
CREATE INDEX idx_tickets_open_thread    ON tickets(external_thread_id)
                                        WHERE external_thread_id IS NOT NULL
                                          AND status NOT IN ('closed','resolved','merged');

CREATE INDEX idx_channel_touches_tkt    ON channel_touches(ticket_id, received_at);
CREATE INDEX idx_channel_touches_extid  ON channel_touches(external_message_id) WHERE external_message_id IS NOT NULL;
CREATE INDEX idx_channel_touches_thread ON channel_touches(channel, external_thread_id)
                                        WHERE external_thread_id IS NOT NULL;

CREATE INDEX idx_identities_customer    ON identities(customer_id);
-- (dropped idx_identities_phone_trgm: trigram fuzzy match cannot work on
-- encrypted value_enc, and no code ever used it. Lookups are exact-match on
-- the value_bidx blind index.)

CREATE INDEX idx_agent_runs_ticket_at   ON agent_runs(ticket_id, started_at DESC);
CREATE INDEX idx_agent_runs_status      ON agent_runs(status, started_at DESC)
                                        WHERE status IN ('pending','running');

CREATE INDEX idx_mock_transactions_customer ON mock_transactions(customer_id, initiated_at DESC)
                                        WHERE customer_id IS NOT NULL;

CREATE INDEX idx_customers_cif          ON customers(cif) WHERE cif IS NOT NULL;
CREATE INDEX idx_customers_stub         ON customers(is_stub) WHERE is_stub = TRUE;
CREATE INDEX idx_customers_erasure_pending ON customers(erasure_requested_at)
                                        WHERE erasure_requested_at IS NOT NULL AND erasure_completed_at IS NULL;

CREATE INDEX idx_redaction_log_customer ON redaction_log(customer_id, performed_at DESC);
CREATE INDEX idx_redaction_log_audit    ON redaction_log(audit_event_id)
                                        WHERE audit_event_id IS NOT NULL;

CREATE INDEX idx_audit_ticket_at        ON audit_events(ticket_id, at DESC);
CREATE INDEX idx_audit_scope_at         ON audit_events(scope, at DESC);
CREATE INDEX idx_audit_actor            ON audit_events(actor_type, actor_id, at DESC);

CREATE INDEX idx_auth_events_user_at    ON auth_events(user_id, at DESC);
CREATE INDEX idx_auth_events_type_at    ON auth_events(auth_event_type, at DESC);
CREATE INDEX idx_auth_events_ip_at      ON auth_events(ip, at DESC);

CREATE INDEX idx_draft_replies_ticket   ON draft_replies(ticket_id, created_at DESC);
CREATE INDEX idx_outbound_msg_ticket    ON outbound_messages(ticket_id);
CREATE INDEX idx_outbound_msg_status    ON outbound_messages(status) WHERE status IN ('queued','failed');

CREATE INDEX idx_llm_call_log_ticket    ON llm_call_log(ticket_id, at DESC) WHERE ticket_id IS NOT NULL;
CREATE INDEX idx_llm_call_log_at        ON llm_call_log(at DESC);

CREATE INDEX idx_ticket_assign_open     ON ticket_assignments(ticket_id) WHERE released_at IS NULL;
CREATE INDEX idx_ticket_assign_user     ON ticket_assignments(user_id) WHERE released_at IS NULL;

CREATE INDEX idx_escalations_ticket     ON escalations(ticket_id, at DESC);
CREATE INDEX idx_sla_events_ticket      ON sla_events(ticket_id, at DESC);
CREATE INDEX idx_sla_events_breach      ON sla_events(event_type, at DESC)
                                        WHERE event_type IN ('breach_warning','breached');

CREATE INDEX idx_incidents_open         ON incidents(status, detected_at DESC) WHERE status NOT IN ('resolved','false_positive');
CREATE INDEX idx_incidents_geo          ON incidents(geo_state, geo_city);

CREATE INDEX idx_rbi_chunks_circular    ON rbi_circular_chunks(circular_id, chunk_index);
CREATE INDEX idx_sop_chunks_sop         ON internal_sop_chunks(sop_id, chunk_index);

CREATE INDEX idx_citations_draft        ON citations(draft_id);

CREATE INDEX idx_annexure_ticket        ON annexure_a_reports(ticket_id, generated_at DESC);

-- =============================================================================
-- SEED DATA (default roles + queues)
-- =============================================================================

INSERT INTO roles (id, name, description, permissions) VALUES
    (gen_random_uuid(), 'agent',      'Front-line agent: views assigned tickets, sends replies', '["ticket:read:assigned","draft:edit","reply:send"]'::jsonb),
    (gen_random_uuid(), 'supervisor', 'Supervisor: views team queue, escalates, overrides AI',  '["ticket:read:all","ticket:assign","ai:override","escalate"]'::jsonb),
    (gen_random_uuid(), 'compliance', 'Compliance: views RBI-reportable, generates Annexure-A', '["ticket:read:rbi_reportable","annexure:generate","audit:read"]'::jsonb),
    (gen_random_uuid(), 'admin',      'Administrator: config + user management',                '["*"]'::jsonb),
    (gen_random_uuid(), 'ops',        'Operations: views incidents + dashboards',               '["incident:read","incident:resolve","dashboard:read"]'::jsonb);

INSERT INTO agent_queues (name, description, category, product, skill_required) VALUES
    ('upi-disputes-l1',   'L1 UPI dispute handlers',          'upi_dispute',     'upi',          1),
    ('upi-disputes-l2',   'L2 UPI dispute handlers',          'upi_dispute',     'upi',          3),
    ('atm-disputes',      'ATM dispute handlers',             'atm_dispute',     'atm',          2),
    ('card-disputes',     'Debit/credit card disputes',       'card_dispute',    'debit_card',   2),
    ('fraud-team',        'Suspected fraud — high priority',  'fraud_suspected', NULL,           4),
    ('kyc-team',          'KYC and onboarding issues',        'kyc_issue',       NULL,           1),
    ('loans',             'Loan grievances',                  'loan_grievance',  'personal_loan',2),
    ('general-l1',        'General queries L1',               'general_query',   NULL,           1);

-- =============================================================================
-- USEFUL VIEWS (read-only conveniences for the dashboard)
-- =============================================================================

CREATE OR REPLACE VIEW v_open_tickets AS
SELECT t.*,
       c.name AS customer_name,
       c.preferred_language AS customer_preferred_language,
       u.display_name AS assignee_name,
       q.name AS queue_name
FROM tickets t
JOIN customers c ON c.id = t.customer_id
LEFT JOIN users u ON u.id = t.assigned_to
LEFT JOIN agent_queues q ON q.id = t.assigned_queue_id
WHERE t.deleted_at IS NULL
  AND t.status NOT IN ('closed','resolved','withdrawn','rejected');

COMMENT ON VIEW v_open_tickets IS 'Convenience view for the agent dashboard queue. Joins customer + assignee + queue.';

CREATE OR REPLACE VIEW v_sla_at_risk AS
SELECT id, ticket_no, customer_id, severity, category, product,
       sla_deadline, assigned_to,
       EXTRACT(EPOCH FROM (sla_deadline - NOW())) / 60 AS minutes_to_breach
FROM tickets
WHERE deleted_at IS NULL
  AND status NOT IN ('closed','resolved','withdrawn','rejected')
  AND sla_deadline IS NOT NULL
  AND sla_deadline <= NOW() + INTERVAL '4 hours'
ORDER BY sla_deadline ASC;

COMMENT ON VIEW v_sla_at_risk IS 'Tickets within 4 hours of SLA breach. Powers the supervisor escalation widget.';

-- =============================================================================
-- END
-- =============================================================================
