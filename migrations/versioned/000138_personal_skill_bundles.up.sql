SET lock_timeout = '3s';
SET statement_timeout = '15s';

ALTER TABLE personal_marketplace_installs ADD COLUMN IF NOT EXISTS skill_bundle BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE personal_marketplace_installs ADD COLUMN IF NOT EXISTS active_version_id VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE personal_marketplace_installs ADD COLUMN IF NOT EXISTS pending_version_id VARCHAR(36) NOT NULL DEFAULT '';
-- Preflight must reject existing duplicate canonical names before applying.
CREATE UNIQUE INDEX IF NOT EXISTS idx_personal_skill_owner_name ON personal_marketplace_installs(owner_user_id, name) WHERE kind = 'skill' AND name <> '';

CREATE TABLE IF NOT EXISTS personal_skill_versions (
    id VARCHAR(36) PRIMARY KEY, owner_user_id VARCHAR(36) NOT NULL, install_id VARCHAR(36) NOT NULL,
    name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', instructions TEXT NOT NULL DEFAULT '',
    version TEXT NOT NULL DEFAULT '', content_hash VARCHAR(64) NOT NULL,
    source_kind VARCHAR(8) NOT NULL CHECK (source_kind IN ('dir', 'zip')),
    source_object_json TEXT NOT NULL, manifest_json TEXT NOT NULL,
    dependency_lock_json TEXT NOT NULL DEFAULT '', prepared_object_json TEXT NOT NULL DEFAULT '',
    base_image TEXT NOT NULL DEFAULT '', build_backend_json TEXT NOT NULL DEFAULT '', platform_abi TEXT NOT NULL DEFAULT '', prepared_bytes BIGINT NOT NULL DEFAULT 0 CHECK (prepared_bytes >= 0),
    status VARCHAR(16) NOT NULL CHECK (status IN ('queued','validating','resolving','building','verifying','ready','failed','cancelled')),
    error_code VARCHAR(64) NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (owner_user_id, id)
);
CREATE INDEX IF NOT EXISTS idx_personal_skill_versions_owner ON personal_skill_versions(owner_user_id, install_id);
-- This migration has not shipped; keep repeated development-fixture upgrades
-- compatible with the earlier draft of this table too.
ALTER TABLE personal_skill_versions ADD COLUMN IF NOT EXISTS build_backend_json TEXT NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS personal_skill_build_tasks (
    id VARCHAR(36) PRIMARY KEY, owner_user_id VARCHAR(36) NOT NULL, install_id VARCHAR(36) NOT NULL,
    version_id VARCHAR(36) NOT NULL UNIQUE,
    status VARCHAR(16) NOT NULL CHECK (status IN ('queued','validating','resolving','building','verifying','ready','failed','cancelled')),
    generation BIGINT NOT NULL DEFAULT 1 CHECK (generation > 0), attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE, lease_token VARCHAR(36) NOT NULL DEFAULT '',
    lease_until TIMESTAMPTZ, deadline_at TIMESTAMPTZ NOT NULL, enqueued_at TIMESTAMPTZ,
    error_code VARCHAR(64) NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (owner_user_id, version_id) REFERENCES personal_skill_versions(owner_user_id, id)
);
CREATE INDEX IF NOT EXISTS idx_personal_skill_build_dispatch ON personal_skill_build_tasks(status, enqueued_at);
CREATE INDEX IF NOT EXISTS idx_personal_skill_build_owner ON personal_skill_build_tasks(owner_user_id, install_id);
CREATE TABLE IF NOT EXISTS personal_skill_session_versions (
    owner_user_id VARCHAR(36) NOT NULL, session_id VARCHAR(36) NOT NULL, install_id VARCHAR(36) NOT NULL,
    version_id VARCHAR(36) NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (owner_user_id, session_id, install_id),
    FOREIGN KEY (owner_user_id, version_id) REFERENCES personal_skill_versions(owner_user_id, id)
);
CREATE INDEX IF NOT EXISTS idx_personal_skill_session_version ON personal_skill_session_versions(version_id);
CREATE TABLE IF NOT EXISTS personal_skill_build_leases (
    id VARCHAR(16) PRIMARY KEY, task_id VARCHAR(36) NOT NULL DEFAULT '', token VARCHAR(36) NOT NULL DEFAULT '', until TIMESTAMPTZ
);
INSERT INTO personal_skill_build_leases(id) VALUES ('build') ON CONFLICT (id) DO NOTHING;

RESET lock_timeout;
RESET statement_timeout;
