-- Flagstone schema. Idempotent migrations (CREATE TABLE IF NOT EXISTS).
CREATE TABLE IF NOT EXISTS settings (
    key text PRIMARY KEY,
    value text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS audit_log (
    id bigserial PRIMARY KEY,
    ts timestamptz NOT NULL DEFAULT now(),
    actor text NOT NULL,
    action text NOT NULL,
    challenge_id bigint,
    target text NOT NULL DEFAULT '',
    detail text NOT NULL DEFAULT '{}',
    prev_hash text NOT NULL DEFAULT '',
    hash text NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_log_challenge ON audit_log(challenge_id, id DESC);

CREATE TABLE IF NOT EXISTS provider_usage (
    id bigserial PRIMARY KEY,
    ts timestamptz NOT NULL DEFAULT now(),
    provider text NOT NULL,
    model text NOT NULL,
    total_tokens int NOT NULL DEFAULT 0,
    ok boolean NOT NULL DEFAULT true,
    error text NOT NULL DEFAULT ''
);

-- User-managed model connections. API keys are stored server-side and never
-- returned by the API; only a short hint is shown.
CREATE TABLE IF NOT EXISTS llm_profiles (
    id bigserial PRIMARY KEY,
    name text NOT NULL,
    format text NOT NULL DEFAULT 'openai',
    base_url text NOT NULL DEFAULT '',
    model text NOT NULL,
    api_key text NOT NULL DEFAULT '',
    api_key_hint text NOT NULL DEFAULT '',
    max_tokens int NOT NULL DEFAULT 0,
    is_active boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_llm_profile_active ON llm_profiles(is_active) WHERE is_active;

-- CTF challenges: description plus optional expected flag/pattern. The expected
-- flag is never exposed in API responses and is not included in model prompts;
-- it is only used for server-side verification on submit.
CREATE TABLE IF NOT EXISTS challenges (
    id bigserial PRIMARY KEY,
    title text NOT NULL,
    category text NOT NULL DEFAULT 'misc',
    difficulty text NOT NULL DEFAULT 'easy',
    description text NOT NULL DEFAULT '',
    expected_flag text NOT NULL DEFAULT '',
    flag_regex text NOT NULL DEFAULT '',
    files jsonb NOT NULL DEFAULT '[]'::jsonb,
    status text NOT NULL DEFAULT 'open',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Autonomous solver runs: a bounded model loop executes real confined tools
-- inside the challenge workspace and persists every step.
CREATE TABLE IF NOT EXISTS solver_runs (
    id bigserial PRIMARY KEY,
    challenge_id bigint NOT NULL REFERENCES challenges(id) ON DELETE CASCADE,
    challenge_title text NOT NULL DEFAULT '',
    challenge_category text NOT NULL DEFAULT '',
    instructions text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'queued',
    max_steps int NOT NULL DEFAULT 6,
    steps_used int NOT NULL DEFAULT 0,
    model text NOT NULL DEFAULT '',
    profile_name text NOT NULL DEFAULT '',
    total_tokens int NOT NULL DEFAULT 0,
    flag_candidate text NOT NULL DEFAULT '',
    flag_verified boolean NOT NULL DEFAULT false,
    writeup_path text NOT NULL DEFAULT '',
    summary text NOT NULL DEFAULT '',
    error text NOT NULL DEFAULT '',
    approval_id bigint,
    pending_action text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_solver_run_active ON solver_runs(challenge_id) WHERE status IN ('queued','running','awaiting_approval');
CREATE INDEX IF NOT EXISTS idx_solver_runs_challenge ON solver_runs(challenge_id, id DESC);

CREATE TABLE IF NOT EXISTS solver_steps (
    id bigserial PRIMARY KEY,
    run_id bigint NOT NULL REFERENCES solver_runs(id) ON DELETE CASCADE,
    step_number int NOT NULL,
    kind text NOT NULL DEFAULT 'tool',
    thought text NOT NULL DEFAULT '',
    action text NOT NULL DEFAULT '',
    input text NOT NULL DEFAULT '',
    output text NOT NULL DEFAULT '',
    duration_ms int NOT NULL DEFAULT 0,
    tokens int NOT NULL DEFAULT 0,
    error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_solver_steps_run ON solver_steps(run_id, step_number);

-- Human approval gate for potentially sensitive solver actions (approved HTTP
-- probes). Nothing leaves the workspace until a human approves the exact URL.
CREATE TABLE IF NOT EXISTS approvals (
    id bigserial PRIMARY KEY,
    challenge_id bigint NOT NULL REFERENCES challenges(id) ON DELETE CASCADE,
    run_id bigint NOT NULL REFERENCES solver_runs(id) ON DELETE CASCADE,
    action text NOT NULL,
    payload text NOT NULL DEFAULT '{}',
    status text NOT NULL DEFAULT 'pending',
    note text NOT NULL DEFAULT '',
    requested_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz
);
CREATE INDEX IF NOT EXISTS idx_approvals_status ON approvals(status, id);

-- CTF platform connections. Credentials and session cookies are stored encrypted
-- and are never returned by the API. The session lets Flagstone use the user's
-- own authenticated login to list/import challenges and browse platform pages.
CREATE TABLE IF NOT EXISTS platforms (
    id bigserial PRIMARY KEY,
    name text NOT NULL,
    kind text NOT NULL DEFAULT 'ctfd',
    base_url text NOT NULL,
    username text NOT NULL DEFAULT '',
    auth_mode text NOT NULL DEFAULT 'password',
    credential text NOT NULL DEFAULT '',
    session text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'disconnected',
    status_error text NOT NULL DEFAULT '',
    auto_solve boolean NOT NULL DEFAULT false,
    auto_submit boolean NOT NULL DEFAULT false,
    flag_regex text NOT NULL DEFAULT '',
    config jsonb NOT NULL DEFAULT '{}'::jsonb,
    last_sync_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS platform_challenges (
    id bigserial PRIMARY KEY,
    platform_id bigint NOT NULL REFERENCES platforms(id) ON DELETE CASCADE,
    remote_id text NOT NULL,
    title text NOT NULL DEFAULT '',
    category text NOT NULL DEFAULT 'misc',
    difficulty text NOT NULL DEFAULT 'easy',
    description text NOT NULL DEFAULT '',
    value int NOT NULL DEFAULT 0,
    remote_url text NOT NULL DEFAULT '',
    connection_info text NOT NULL DEFAULT '',
    files jsonb NOT NULL DEFAULT '[]'::jsonb,
    solved boolean NOT NULL DEFAULT false,
    imported_challenge_id bigint REFERENCES challenges(id) ON DELETE SET NULL,
    raw jsonb NOT NULL DEFAULT '{}'::jsonb,
    fetched_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (platform_id, remote_id)
);
CREATE INDEX IF NOT EXISTS idx_platform_challenges_platform ON platform_challenges(platform_id, category, value DESC);

-- Challenges can be imported from a connected platform. The platform link is
-- used to verify submitted flags against the remote platform when auto_submit
-- is enabled on the platform connection.
ALTER TABLE challenges ADD COLUMN IF NOT EXISTS platform_id bigint;
ALTER TABLE challenges ADD COLUMN IF NOT EXISTS platform_name text NOT NULL DEFAULT '';
ALTER TABLE challenges ADD COLUMN IF NOT EXISTS remote_id text NOT NULL DEFAULT '';
ALTER TABLE challenges ADD COLUMN IF NOT EXISTS source_url text NOT NULL DEFAULT '';
ALTER TABLE challenges ADD COLUMN IF NOT EXISTS connection_info text NOT NULL DEFAULT '';
ALTER TABLE challenges ADD COLUMN IF NOT EXISTS service jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE solver_runs ADD COLUMN IF NOT EXISTS approved_scope jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE platforms ADD COLUMN IF NOT EXISTS config jsonb NOT NULL DEFAULT '{}'::jsonb;

-- Autonomous platform campaigns: run the solver across unsolved challenges
-- until each remote challenge is solved or attempts are exhausted.
CREATE TABLE IF NOT EXISTS platform_campaigns (
    id bigserial PRIMARY KEY,
    platform_id bigint NOT NULL REFERENCES platforms(id) ON DELETE CASCADE,
    status text NOT NULL DEFAULT 'queued',
    max_steps int NOT NULL DEFAULT 12,
    max_attempts int NOT NULL DEFAULT 2,
    max_tokens int NOT NULL DEFAULT 0,
    max_duration_minutes int NOT NULL DEFAULT 0,
    total_tokens int NOT NULL DEFAULT 0,
    total int NOT NULL DEFAULT 0,
    solved int NOT NULL DEFAULT 0,
    failed int NOT NULL DEFAULT 0,
    skipped int NOT NULL DEFAULT 0,
    current_remote_id text NOT NULL DEFAULT '',
    current_title text NOT NULL DEFAULT '',
    current_challenge_id bigint,
    current_run_id bigint,
    error text NOT NULL DEFAULT '',
    summary text NOT NULL DEFAULT '',
    started_at timestamptz,
    finished_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_platform_campaigns_platform ON platform_campaigns(platform_id, id DESC);
-- Campaign-level budget and wall-clock limits (idempotent for existing databases).
ALTER TABLE platform_campaigns ADD COLUMN IF NOT EXISTS max_tokens int NOT NULL DEFAULT 0;
ALTER TABLE platform_campaigns ADD COLUMN IF NOT EXISTS max_duration_minutes int NOT NULL DEFAULT 0;
ALTER TABLE platform_campaigns ADD COLUMN IF NOT EXISTS total_tokens int NOT NULL DEFAULT 0;

-- Auto-generated and hand-edited vulnerability/finding reports with PoC and
-- reproduction details. One finding per solver run by default.
CREATE TABLE IF NOT EXISTS findings (
    id bigserial PRIMARY KEY,
    title text NOT NULL,
    challenge_id bigint REFERENCES challenges(id) ON DELETE SET NULL,
    run_id bigint REFERENCES solver_runs(id) ON DELETE SET NULL,
    platform_id bigint REFERENCES platforms(id) ON DELETE SET NULL,
    category text NOT NULL DEFAULT 'misc',
    severity text NOT NULL DEFAULT 'medium',
    status text NOT NULL DEFAULT 'draft',
    summary text NOT NULL DEFAULT '',
    vulnerability text NOT NULL DEFAULT '',
    impact text NOT NULL DEFAULT '',
    reproduction text NOT NULL DEFAULT '',
    remediation text NOT NULL DEFAULT '',
    evidence text NOT NULL DEFAULT '',
    poc_path text NOT NULL DEFAULT '',
    poc_content text NOT NULL DEFAULT '',
    flag_candidate text NOT NULL DEFAULT '',
    writeup_path text NOT NULL DEFAULT '',
    auto_generated boolean NOT NULL DEFAULT true,
    proof_level text NOT NULL DEFAULT 'claimed',
    report text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_findings_run ON findings(run_id) WHERE run_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_findings_status ON findings(status, severity, id DESC);
-- Evidence grade for a finding: verified (server/platform accepted), observed
-- (recorded tool/network evidence exists), or claimed (assertion only).
ALTER TABLE findings ADD COLUMN IF NOT EXISTS proof_level text NOT NULL DEFAULT 'claimed';
-- Full Klen-style detailed Markdown report written from recorded evidence.
ALTER TABLE findings ADD COLUMN IF NOT EXISTS report text NOT NULL DEFAULT '';
