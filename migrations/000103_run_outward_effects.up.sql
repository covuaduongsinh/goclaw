-- Durable ledger of outward actions a logical run already performed (GĐ4c). A logical id names
-- one run that could otherwise be replayed after a restart or stale-lease reclaim (webhook call,
-- heartbeat slot, ...). Written BEFORE the outward tool executes; checked before a run starts.
CREATE TABLE run_outward_effects (
    id         UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    tenant_id  UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    logical_id VARCHAR(255) NOT NULL,
    tool_name  VARCHAR(200) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_run_effects_logical ON run_outward_effects(tenant_id, logical_id);
CREATE INDEX idx_run_effects_created ON run_outward_effects(created_at);
