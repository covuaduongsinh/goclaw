-- GĐ7: Multi-bot group chat rooms, member role descriptions, and decision coordination ledger.
CREATE TABLE IF NOT EXISTS chat_rooms (
    id             UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    tenant_id      UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    platform       VARCHAR(64) NOT NULL,
    chat_id        VARCHAR(255) NOT NULL,
    topic_id       VARCHAR(64) NOT NULL DEFAULT '',
    mode           VARCHAR(20) NOT NULL DEFAULT 'fixed',
    fallback_agent VARCHAR(255) NOT NULL DEFAULT '',
    max_responders INT NOT NULL DEFAULT 1,
    silent_if_none BOOLEAN NOT NULL DEFAULT FALSE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, platform, chat_id, topic_id)
);

CREATE TABLE IF NOT EXISTS chat_room_members (
    id                  UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    room_id             UUID NOT NULL REFERENCES chat_rooms(id) ON DELETE CASCADE,
    channel_instance_id VARCHAR(255) NOT NULL,
    agent_id            VARCHAR(255) NOT NULL,
    role_description    TEXT NOT NULL DEFAULT '',
    bot_username        VARCHAR(255) NOT NULL DEFAULT '',
    UNIQUE (room_id, channel_instance_id)
);

CREATE TABLE IF NOT EXISTS room_decisions (
    id             UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    tenant_id      UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    platform       VARCHAR(64) NOT NULL,
    chat_id        VARCHAR(255) NOT NULL,
    message_key    VARCHAR(255) NOT NULL,
    message_hash   VARCHAR(64) NOT NULL DEFAULT '',
    decided_agents JSONB NOT NULL DEFAULT '[]'::jsonb,
    probs          JSONB NOT NULL DEFAULT '{}'::jsonb,
    latency_ms     INT NOT NULL DEFAULT 0,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, platform, chat_id, message_key)
);

CREATE INDEX IF NOT EXISTS idx_room_decisions_created ON room_decisions(tenant_id, created_at DESC);
