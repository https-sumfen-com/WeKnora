-- Run ONLY against the isolated SDK scratch database, never production.
\set ON_ERROR_STOP on
DO $$ BEGIN
    IF current_database() <> 'weknora_personal_bundle_test' THEN
        RAISE EXCEPTION 'Refusing to run fixtures outside the scratch database';
    END IF;
END $$;
CREATE TABLE mcp_services (id VARCHAR(36) PRIMARY KEY);
\ir ../../migrations/versioned/000137_personal_marketplace.up.sql
INSERT INTO personal_marketplace_installs(id,owner_user_id,kind,marketplace_id,tenant_id,name,instructions)
VALUES ('legacy','owner-a','skill','legacy-demo',7,'legacy-demo','known-good');
\ir ../../migrations/versioned/000138_personal_skill_bundles.up.sql
DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM personal_marketplace_installs WHERE id='legacy'
        AND instructions='known-good' AND NOT skill_bundle
        AND active_version_id='' AND pending_version_id='') THEN
        RAISE EXCEPTION 'Legacy instruction grant was changed';
    END IF;
END $$;
INSERT INTO personal_skill_versions(id,owner_user_id,install_id,name,content_hash,source_kind,source_object_json,manifest_json,status)
VALUES ('v1','owner-a','legacy','legacy-demo',repeat('a',64),'zip','{}','{}','queued');
DO $$ BEGIN
    BEGIN
        INSERT INTO personal_skill_build_tasks(id,owner_user_id,install_id,version_id,status,deadline_at)
        VALUES ('bad-owner','owner-b','legacy','v1','queued',NOW()+INTERVAL '15 minutes');
        RAISE EXCEPTION 'Cross-account version reference was accepted';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO personal_marketplace_installs(id,owner_user_id,kind,marketplace_id,tenant_id,name)
        VALUES ('collision','owner-a','skill','other',7,'legacy-demo');
        RAISE EXCEPTION 'Conflicting canonical skill name was accepted';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO personal_skill_versions(id,owner_user_id,install_id,name,content_hash,source_kind,source_object_json,manifest_json,status)
        VALUES ('upload','owner-a','legacy','legacy-demo',repeat('a',64),'upload','{}','{}','queued');
        RAISE EXCEPTION 'Unsupported personal upload source was accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
END $$;
SELECT 'personal_bundle_postgres_migration_passed' AS result;
