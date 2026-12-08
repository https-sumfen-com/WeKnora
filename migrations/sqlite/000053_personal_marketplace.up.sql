CREATE TABLE IF NOT EXISTS personal_marketplace_installs (
    id TEXT PRIMARY KEY, owner_user_id TEXT NOT NULL, kind TEXT NOT NULL CHECK (kind IN ('skill', 'mcp')),
    marketplace_id TEXT NOT NULL, tenant_id INTEGER NOT NULL, name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '', content_hash TEXT NOT NULL DEFAULT '',
    instructions TEXT NOT NULL DEFAULT '', mcp_service_id TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_personal_marketplace_owner
    ON personal_marketplace_installs(owner_user_id, kind, marketplace_id);
ALTER TABLE mcp_services ADD COLUMN owner_user_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_mcp_services_personal_owner ON mcp_services(owner_user_id);
