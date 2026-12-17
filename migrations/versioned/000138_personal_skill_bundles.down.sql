-- Never discard users' installed bundles, build history or pinned versions.
-- Disable new installs and use a permission-compatible application version.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM personal_skill_versions)
       OR EXISTS (SELECT 1 FROM personal_skill_build_tasks)
       OR EXISTS (SELECT 1 FROM personal_skill_session_versions)
       OR EXISTS (SELECT 1 FROM personal_marketplace_installs WHERE skill_bundle OR active_version_id <> '' OR pending_version_id <> '') THEN
        RAISE EXCEPTION 'Personal skill data exists; destructive downgrade refused';
    END IF;
END $$;
DROP TABLE personal_skill_session_versions;
DROP TABLE personal_skill_build_tasks;
DROP TABLE personal_skill_build_leases;
DROP TABLE personal_skill_versions;
DROP INDEX idx_personal_skill_owner_name;
ALTER TABLE personal_marketplace_installs DROP COLUMN pending_version_id;
ALTER TABLE personal_marketplace_installs DROP COLUMN active_version_id;
ALTER TABLE personal_marketplace_installs DROP COLUMN skill_bundle;
