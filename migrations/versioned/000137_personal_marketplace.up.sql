SET lock_timeout = '3s';
SET statement_timeout = '15s';
CREATE TABLE IF NOT EXISTS personal_marketplace_installs (
    id VARCHAR(36) PRIMARY KEY,
    owner_user_id VARCHAR(36) NOT NULL,
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('skill', 'mcp')),
    marketplace_id VARCHAR(128) NOT NULL,
    tenant_id BIGINT NOT NULL,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    version TEXT NOT NULL DEFAULT '',
    content_hash VARCHAR(64) NOT NULL DEFAULT '',
    instructions TEXT NOT NULL DEFAULT '',
    mcp_service_id VARCHAR(36) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_personal_marketplace_owner
    ON personal_marketplace_installs(owner_user_id, kind, marketplace_id);
ALTER TABLE mcp_services ADD COLUMN IF NOT EXISTS owner_user_id VARCHAR(36) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_mcp_services_personal_owner ON mcp_services(owner_user_id);
RESET lock_timeout;
RESET statement_timeout;
