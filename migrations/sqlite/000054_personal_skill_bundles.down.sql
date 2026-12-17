-- CHECK aborts before any DROP when personal data would be lost. Run only
-- through the transactional migration runner, never as automatic rollback.
CREATE TEMP TABLE personal_skill_downgrade_guard (empty_database INTEGER CHECK (empty_database = 1));
INSERT INTO personal_skill_downgrade_guard
SELECT CASE WHEN EXISTS (SELECT 1 FROM personal_skill_versions)
    OR EXISTS (SELECT 1 FROM personal_skill_build_tasks)
    OR EXISTS (SELECT 1 FROM personal_skill_session_versions)
    OR EXISTS (SELECT 1 FROM personal_marketplace_installs WHERE skill_bundle OR active_version_id <> '' OR pending_version_id <> '')
    THEN 0 ELSE 1 END;
DROP TABLE personal_skill_downgrade_guard;
DROP TABLE personal_skill_session_versions;
DROP TABLE personal_skill_build_tasks;
DROP TABLE personal_skill_build_leases;
DROP TABLE personal_skill_versions;
DROP INDEX idx_personal_skill_owner_name;
ALTER TABLE personal_marketplace_installs DROP COLUMN pending_version_id;
ALTER TABLE personal_marketplace_installs DROP COLUMN active_version_id;
ALTER TABLE personal_marketplace_installs DROP COLUMN skill_bundle;
