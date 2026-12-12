-- Append-only journal of agent memory document changes, so an admin can see who/what changed
-- MEMORY.md (or memory/*.md, USER.md) and undo it.
--
-- before_content / after_content hold credential-redacted text (the writer redacts before
-- journaling). Agents have no tool that reads or writes this table: the journal is deliberately
-- out of the bot's reach.
--
-- tenant_id is NOT NULL and every query filters on it (tenant isolation). Retention is enforced
-- by a periodic DELETE ... WHERE created_at < cutoff (memory.revision_retention_days).

CREATE TABLE memory_revisions (
    id             UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    tenant_id      UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    agent_id       UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    user_id        VARCHAR(255),
    path           TEXT NOT NULL,
    op             VARCHAR(16) NOT NULL,          -- create | update | delete | archive | undo
    before_hash    VARCHAR(64) NOT NULL DEFAULT '',
    after_hash     VARCHAR(64) NOT NULL DEFAULT '',
    before_content TEXT,
    after_content  TEXT,
    actor          VARCHAR(20) NOT NULL DEFAULT 'system', -- agent | user | system | consolidation
    actor_ref      VARCHAR(255) NOT NULL DEFAULT '',
    run_id         VARCHAR(100) NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_memrev_tenant_agent_path ON memory_revisions(tenant_id, agent_id, path, created_at DESC);
CREATE INDEX idx_memrev_tenant_created ON memory_revisions(tenant_id, created_at);
