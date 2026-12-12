-- GĐ5: Durable cron occurrences, run duration limits, daily AI caps, exponential backoff, and pre-checks.
ALTER TABLE cron_jobs
    ADD COLUMN IF NOT EXISTS max_run_duration_seconds INT NOT NULL DEFAULT 10800,
    ADD COLUMN IF NOT EXISTS max_daily_runs INT NOT NULL DEFAULT 24,
    ADD COLUMN IF NOT EXISTS consecutive_errors INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS precheck_config JSONB,
    ADD COLUMN IF NOT EXISTS precheck_cursor TEXT;

CREATE TABLE IF NOT EXISTS cron_occurrences (
    id            UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    tenant_id     UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    job_id        UUID NOT NULL REFERENCES cron_jobs(id) ON DELETE CASCADE,
    scheduled_for TIMESTAMPTZ NOT NULL,
    status        VARCHAR(24) NOT NULL,
    missed_count  INT NOT NULL DEFAULT 0,
    reason        TEXT NOT NULL DEFAULT '',
    started_at    TIMESTAMPTZ,
    finished_at   TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (job_id, scheduled_for)
);

CREATE INDEX IF NOT EXISTS idx_cron_occ_tenant_job ON cron_occurrences(tenant_id, job_id, scheduled_for DESC);
