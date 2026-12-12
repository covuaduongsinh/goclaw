-- GĐ6: Composio tenant settings (encrypted API key) and per-user / shared connected accounts.
CREATE TABLE IF NOT EXISTS composio_settings (
    tenant_id         UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    api_key_encrypted TEXT NOT NULL DEFAULT '',
    enabled           BOOLEAN NOT NULL DEFAULT FALSE,
    enabled_toolkits  JSONB NOT NULL DEFAULT '[]'::jsonb,
    auth_configs      JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS composio_accounts (
    id                   UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    tenant_id            UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id              VARCHAR(255) NOT NULL,
    toolkit              VARCHAR(100) NOT NULL,
    composio_account_ref VARCHAR(255) NOT NULL DEFAULT '',
    status               VARCHAR(32) NOT NULL DEFAULT 'pending',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, user_id, toolkit)
);

CREATE INDEX IF NOT EXISTS idx_composio_accounts_tenant_user ON composio_accounts(tenant_id, user_id);
