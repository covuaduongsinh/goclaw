-- Persistent tool approval requests (GĐ4b). A run that reaches a tool the agent's approval level
-- does not allow suspends here instead of failing; an approver (tenant admin or an agent approver)
-- decides later and the run is continued, surviving gateway restarts.
--
-- The raw tool arguments are NOT stored: payload_redacted is for display only (credential
-- redacted) and args_hash (sha256 of the canonical arguments) is what binds an approval to one
-- exact call. After approval the agent repeats the call; the gate consumes the matching grant.

CREATE TABLE approval_requests (
    id               UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    tenant_id        UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    agent_id         UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    session_key      TEXT NOT NULL DEFAULT '',
    run_id           VARCHAR(100) NOT NULL DEFAULT '',
    channel          VARCHAR(100) NOT NULL DEFAULT '',
    chat_id          TEXT NOT NULL DEFAULT '',
    peer_kind        VARCHAR(20) NOT NULL DEFAULT '',
    tool_name        VARCHAR(200) NOT NULL,
    effect_class     VARCHAR(20) NOT NULL,
    args_hash        VARCHAR(64) NOT NULL,
    payload_redacted JSONB NOT NULL DEFAULT '{}',
    requested_by     VARCHAR(255) NOT NULL DEFAULT '',
    level            VARCHAR(10) NOT NULL DEFAULT 'full',   -- effective approval level of the run (kept on resume)
    unattended       BOOLEAN NOT NULL DEFAULT FALSE,        -- cron/heartbeat/webhook run
    status           VARCHAR(20) NOT NULL DEFAULT 'pending', -- pending | approved | denied | expired
    decided_by       VARCHAR(255) NOT NULL DEFAULT '',
    decided_at       TIMESTAMPTZ,
    consumed_at      TIMESTAMPTZ,
    expires_at       TIMESTAMPTZ NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_approval_tenant_status ON approval_requests(tenant_id, status, expires_at);
CREATE INDEX idx_approval_grant_lookup ON approval_requests(tenant_id, agent_id, session_key, tool_name, args_hash);
