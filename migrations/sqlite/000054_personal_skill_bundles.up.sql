ALTER TABLE personal_marketplace_installs ADD COLUMN skill_bundle BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE personal_marketplace_installs ADD COLUMN active_version_id TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_marketplace_installs ADD COLUMN pending_version_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_personal_skill_owner_name ON personal_marketplace_installs(owner_user_id, name) WHERE kind = 'skill' AND name <> '';

CREATE TABLE personal_skill_versions (
    id TEXT PRIMARY KEY, owner_user_id TEXT NOT NULL, install_id TEXT NOT NULL,
    name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', instructions TEXT NOT NULL DEFAULT '',
    version TEXT NOT NULL DEFAULT '', content_hash TEXT NOT NULL,
    source_kind TEXT NOT NULL CHECK (source_kind IN ('dir', 'zip')),
    source_object_json TEXT NOT NULL, manifest_json TEXT NOT NULL,
    dependency_lock_json TEXT NOT NULL DEFAULT '', prepared_object_json TEXT NOT NULL DEFAULT '',
    base_image TEXT NOT NULL DEFAULT '', build_backend_json TEXT NOT NULL DEFAULT '', platform_abi TEXT NOT NULL DEFAULT '', prepared_bytes INTEGER NOT NULL DEFAULT 0 CHECK (prepared_bytes >= 0),
    status TEXT NOT NULL CHECK (status IN ('queued','validating','resolving','building','verifying','ready','failed','cancelled')),
    error_code TEXT NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (owner_user_id, id)
);
CREATE INDEX idx_personal_skill_versions_owner ON personal_skill_versions(owner_user_id, install_id);
CREATE TABLE personal_skill_build_tasks (
    id TEXT PRIMARY KEY, owner_user_id TEXT NOT NULL, install_id TEXT NOT NULL,
    version_id TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL CHECK (status IN ('queued','validating','resolving','building','verifying','ready','failed','cancelled')),
    generation INTEGER NOT NULL DEFAULT 1 CHECK (generation > 0), attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE, lease_token TEXT NOT NULL DEFAULT '',
    lease_until DATETIME, deadline_at DATETIME NOT NULL, enqueued_at DATETIME,
    error_code TEXT NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (owner_user_id, version_id) REFERENCES personal_skill_versions(owner_user_id, id)
);
CREATE INDEX idx_personal_skill_build_dispatch ON personal_skill_build_tasks(status, enqueued_at);
CREATE INDEX idx_personal_skill_build_owner ON personal_skill_build_tasks(owner_user_id, install_id);
CREATE TABLE personal_skill_session_versions (
    owner_user_id TEXT NOT NULL, session_id TEXT NOT NULL, install_id TEXT NOT NULL,
    version_id TEXT NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (owner_user_id, session_id, install_id),
    FOREIGN KEY (owner_user_id, version_id) REFERENCES personal_skill_versions(owner_user_id, id)
);
CREATE INDEX idx_personal_skill_session_version ON personal_skill_session_versions(version_id);
CREATE TABLE personal_skill_build_leases (
    id TEXT PRIMARY KEY, task_id TEXT NOT NULL DEFAULT '', token TEXT NOT NULL DEFAULT '', until DATETIME
);
INSERT INTO personal_skill_build_leases(id) VALUES ('build');
